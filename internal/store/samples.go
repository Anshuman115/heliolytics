package store

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

type storedSample[V comparable] struct {
	value     V
	observed  time.Time
	sessionID string
}

// sampleTable describes one canonical keyed table. A newer observation tuple
// replaces the stored value; only a value change is reported as a mutation.
type sampleTable[T any, V comparable] struct {
	name      string
	normalize func(T) (T, error)
	key       func(T) sampleKey
	value     func(T) V
	touch     func(*mutationBuilder, T)
	stored    func(context.Context, *db.Queries, []T, string) (map[sampleKey]storedSample[V], error)
	upsert    func(context.Context, *db.Queries, []T, string, time.Time) error
}

func writeSamples[T any, V comparable](ctx context.Context, q *db.Queries, t sampleTable[T, V],
	rows []T, sessionID string, observedAt time.Time, b *mutationBuilder) error {
	normalized, err := normalizeSamples(t, rows)
	if err != nil {
		return err
	}
	for start := 0; start < len(normalized); start += sampleBatchSize {
		chunk := normalized[start:min(start+sampleBatchSize, len(normalized))]
		prev, err := t.stored(ctx, q, chunk, sessionID)
		if err != nil {
			return err
		}
		write := chunk[:0]
		for _, r := range chunk {
			k := t.key(r)
			old, exists := prev[k]
			if k.flagged {
				// A flagged row is kept once per session. A retry changes nothing and
				// it never touches a served day.
				if !exists {
					write = append(write, r)
				}
				continue
			}
			if exists && cmpTuple(observedAt, sessionID, old.observed, old.sessionID) < 0 {
				continue
			}
			if !exists || old.value != t.value(r) {
				t.touch(b, r)
			}
			write = append(write, r)
		}
		if len(write) == 0 {
			continue
		}
		if err := t.upsert(ctx, q, write, sessionID, observedAt); err != nil {
			return err
		}
	}
	return nil
}

// normalizeSamples validates and normalizes rows into a new slice, dropping
// repeats of one key. A repeat with another value is an error, reported only
// once every row has validated.
func normalizeSamples[T any, V comparable](t sampleTable[T, V], rows []T) ([]T, error) {
	seen := make(map[sampleKey]int, len(rows))
	out := make([]T, 0, len(rows))
	var conflict error
	for _, r := range rows {
		n, err := t.normalize(r)
		if err != nil {
			return nil, err
		}
		k := t.key(n)
		if i, ok := seen[k]; ok {
			if !k.flagged && conflict == nil && t.value(out[i]) != t.value(n) {
				conflict = invalidRow(t.name, "conflicting duplicate row for one key")
			}
			continue
		}
		seen[k] = len(out)
		out = append(out, n)
	}
	return out, conflict
}

func sampleInstant(at time.Time, table string) (time.Time, error) {
	if err := validateInstant(at, table, "sampled_at"); err != nil {
		return time.Time{}, err
	}
	return normInstant(at), nil
}

func instantKeys[T any](rows []T, at func(T) time.Time) []pgtype.Timestamptz {
	keys := make([]pgtype.Timestamptz, 0, len(rows))
	for _, r := range rows {
		keys = append(keys, tsAt(at(r)))
	}
	return keys
}

func storedBy[R any, V comparable](rows []R, key func(R) sampleKey,
	stored func(R) storedSample[V]) map[sampleKey]storedSample[V] {
	out := make(map[sampleKey]storedSample[V], len(rows))
	for _, r := range rows {
		out[key(r)] = stored(r)
	}
	return out
}

func touchPoint[T any](at func(T) time.Time) func(*mutationBuilder, T) {
	return func(b *mutationBuilder, r T) { b.addPoint(at(r)) }
}

func finiteIn(v, lo, hi float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= lo && v <= hi
}

// intSampleValue keeps the stored number together with its flag so a flag
// change is treated as a value change and reruns the rollup.
type intSampleValue struct {
	value      int
	outOfRange bool
}

type floatSampleValue struct {
	value      float64
	outOfRange bool
}

type heartRateValue struct {
	bpm int
	tz  int8
}

var heartRateTable = sampleTable[health.HeartRateSample, heartRateValue]{
	name: "heart_rate_samples",
	normalize: func(r health.HeartRateSample) (health.HeartRateSample, error) {
		const table = "heart_rate_samples"
		var minBPM, maxBPM int
		switch r.Source {
		case health.TypeActivity, health.TypeHRManual:
			minBPM, maxBPM = health.MinBPM, health.MaxBPM
		case health.TypeHRBlocks, health.TypeHRFlatOlder, health.TypeHRFlat:
			minBPM, maxBPM = health.MinPerSecondBPM, health.MaxPerSecondBPM
		default:
			return r, invalidRow(table, "source %q invalid", r.Source)
		}
		if !r.OutOfRange && (r.BPM < minBPM || r.BPM > maxBPM) {
			return r, invalidRow(table, "bpm out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, table)
		return r, err
	},
	key: func(r health.HeartRateSample) sampleKey { return keyOfFlag(r.At, r.Source, r.OutOfRange) },
	value: func(r health.HeartRateSample) heartRateValue {
		return heartRateValue{r.BPM, r.TZQuarterHours}
	},
	touch: func(b *mutationBuilder, r health.HeartRateSample) {
		// Only 0x01 HR feeds legacy rollups and auto-activity detection.
		if r.Source == health.TypeActivity {
			b.addPoint(r.At)
		}
	},
	stored: func(ctx context.Context, q *db.Queries, chunk []health.HeartRateSample, sessionID string) (map[sampleKey]storedSample[heartRateValue], error) {
		sources := make([]string, 0, len(chunk))
		for _, r := range chunk {
			sources = append(sources, r.Source)
		}
		rows, err := q.ListHeartRateSamplesByKeys(ctx, db.ListHeartRateSamplesByKeysParams{
			Keys:      instantKeys(chunk, func(r health.HeartRateSample) time.Time { return r.At }),
			Sources:   sources,
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListHeartRateSamplesByKeysRow) sampleKey {
				return keyOfFlag(r.SampledAt.Time, r.Source, r.OutOfRange)
			},
			func(r db.ListHeartRateSamplesByKeysRow) storedSample[heartRateValue] {
				return storedSample[heartRateValue]{
					heartRateValue{int(r.Bpm), int8(r.TzQuarterHours.Int16)}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.HeartRateSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertHeartRateSamplesParams{
			TzQuarterHours: make([]int16, 0, n),
			SampledAt:      make([]pgtype.Timestamptz, 0, n),
			Source:         make([]string, 0, n),
			Bpm:            make([]int16, 0, n),
			SessionID:      make([]string, 0, n),
			ObservedAt:     make([]pgtype.Timestamptz, 0, n),
			OutOfRange:     make([]bool, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Source = append(p.Source, r.Source)
			p.Bpm = append(p.Bpm, int16(r.BPM))
			p.TzQuarterHours = append(p.TzQuarterHours, int16(r.TZQuarterHours))
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertHeartRateSamples(ctx, p)
	},
}

var stepTable = sampleTable[health.StepSample, intSampleValue]{
	name: "step_samples",
	normalize: func(r health.StepSample) (health.StepSample, error) {
		if !r.OutOfRange && (r.Steps < 0 || r.Steps > health.MaxStepsPerMinute) {
			return r, invalidRow("step_samples", "steps out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "step_samples")
		return r, err
	},
	key: func(r health.StepSample) sampleKey { return keyOfFlag(r.At, "", r.OutOfRange) },
	value: func(r health.StepSample) intSampleValue {
		return intSampleValue{r.Steps, r.OutOfRange}
	},
	touch: touchPoint(func(r health.StepSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.StepSample, sessionID string) (map[sampleKey]storedSample[intSampleValue], error) {
		rows, err := q.ListStepSamplesByKeys(ctx, db.ListStepSamplesByKeysParams{Keys: instantKeys(chunk, func(r health.StepSample) time.Time { return r.At }), SessionID: sessionID})
		return storedBy(rows,
			func(r db.ListStepSamplesByKeysRow) sampleKey { return keyOfFlag(r.SampledAt.Time, "", r.OutOfRange) },
			func(r db.ListStepSamplesByKeysRow) storedSample[intSampleValue] {
				return storedSample[intSampleValue]{
					intSampleValue{int(r.Steps), r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.StepSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertStepSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Steps:      make([]int16, 0, n),
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Steps = append(p.Steps, int16(r.Steps))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertStepSamples(ctx, p)
	},
}

var temperatureTable = sampleTable[health.TemperatureSample, intSampleValue]{
	name: "temperature_samples",
	normalize: func(r health.TemperatureSample) (health.TemperatureSample, error) {
		if !r.OutOfRange && (r.CentiC < 0 || r.CentiC > health.MaxCentiC) {
			return r, invalidRow("temperature_samples", "celsius out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "temperature_samples")
		return r, err
	},
	key: func(r health.TemperatureSample) sampleKey { return keyOfFlag(r.At, "", r.OutOfRange) },
	value: func(r health.TemperatureSample) intSampleValue {
		return intSampleValue{r.CentiC, r.OutOfRange}
	},
	touch: touchPoint(func(r health.TemperatureSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.TemperatureSample, sessionID string) (map[sampleKey]storedSample[intSampleValue], error) {
		rows, err := q.ListTemperatureSamplesByKeys(ctx, db.ListTemperatureSamplesByKeysParams{Keys: instantKeys(chunk, func(r health.TemperatureSample) time.Time { return r.At }), SessionID: sessionID})
		return storedBy(rows,
			func(r db.ListTemperatureSamplesByKeysRow) sampleKey {
				return keyOfFlag(r.SampledAt.Time, "", r.OutOfRange)
			},
			func(r db.ListTemperatureSamplesByKeysRow) storedSample[intSampleValue] {
				return storedSample[intSampleValue]{
					intSampleValue{int(r.CentiC), r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.TemperatureSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertTemperatureSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Celsius:    make([]pgtype.Numeric, 0, n),
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			celsius, err := numericFromFloat(float64(r.CentiC) / 100)
			if err != nil {
				return invalidRow("temperature_samples", "celsius not representable")
			}
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Celsius = append(p.Celsius, celsius)
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertTemperatureSamples(ctx, p)
	},
}

var hrvTable = sampleTable[health.HRVSample, floatSampleValue]{
	name: "hrv_samples",
	normalize: func(r health.HRVSample) (health.HRVSample, error) {
		if !r.OutOfRange && (!finiteIn(r.RMSSDMS, 0, health.MaxRMSSDMS) || r.RMSSDMS == 0) {
			return r, invalidRow("hrv_samples", "rmssd_ms out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "hrv_samples")
		return r, err
	},
	key: func(r health.HRVSample) sampleKey { return keyOfFlag(r.At, "", r.OutOfRange) },
	value: func(r health.HRVSample) floatSampleValue {
		return floatSampleValue{r.RMSSDMS, r.OutOfRange}
	},
	touch: touchPoint(func(r health.HRVSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.HRVSample, sessionID string) (map[sampleKey]storedSample[floatSampleValue], error) {
		rows, err := q.ListHrvSamplesByKeys(ctx, db.ListHrvSamplesByKeysParams{Keys: instantKeys(chunk, func(r health.HRVSample) time.Time { return r.At }), SessionID: sessionID})
		return storedBy(rows,
			func(r db.ListHrvSamplesByKeysRow) sampleKey { return keyOfFlag(r.SampledAt.Time, "", r.OutOfRange) },
			func(r db.ListHrvSamplesByKeysRow) storedSample[floatSampleValue] {
				return storedSample[floatSampleValue]{
					floatSampleValue{r.Rmssd, r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.HRVSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertHrvSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Rmssd:      make([]float32, 0, n),
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Rmssd = append(p.Rmssd, float32(r.RMSSDMS))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertHrvSamples(ctx, p)
	},
}

type sdnnValue struct {
	centiMS    int64
	tz         int8
	outOfRange bool
}

var sdnnTable = sampleTable[health.SDNNSample, sdnnValue]{
	name: "sdnn_samples",
	normalize: func(r health.SDNNSample) (health.SDNNSample, error) {
		if r.SDNNCentiMS < 0 || r.SDNNCentiMS > 4294967295 {
			return r, invalidRow("sdnn_samples", "sdnn raw value out of range")
		}
		if !r.OutOfRange && (r.SDNNCentiMS < health.MinSDNNCentiMS || r.SDNNCentiMS > health.MaxSDNNCentiMS) {
			return r, invalidRow("sdnn_samples", "sdnn out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "sdnn_samples")
		return r, err
	},
	key: func(r health.SDNNSample) sampleKey { return keyOfFlag(r.At, "", r.OutOfRange) },
	value: func(r health.SDNNSample) sdnnValue {
		return sdnnValue{r.SDNNCentiMS, r.TZQuarterHours, r.OutOfRange}
	},
	touch: touchPoint(func(r health.SDNNSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.SDNNSample, sessionID string) (map[sampleKey]storedSample[sdnnValue], error) {
		rows, err := q.ListSdnnSamplesByKeys(ctx, db.ListSdnnSamplesByKeysParams{
			Keys:      instantKeys(chunk, func(r health.SDNNSample) time.Time { return r.At }),
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListSdnnSamplesByKeysRow) sampleKey { return keyOfFlag(r.SampledAt.Time, "", r.OutOfRange) },
			func(r db.ListSdnnSamplesByKeysRow) storedSample[sdnnValue] {
				return storedSample[sdnnValue]{
					sdnnValue{r.SdnnCentiMs, int8(r.TzQuarterHours), r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.SDNNSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertSdnnSamplesParams{
			SampledAt:      make([]pgtype.Timestamptz, 0, n),
			TzQuarterHours: make([]int16, 0, n),
			SdnnCentiMs:    make([]int64, 0, n),
			SessionID:      sessionID,
			ObservedAt:     tsAt(observedAt),
			OutOfRange:     make([]bool, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.TzQuarterHours = append(p.TzQuarterHours, int16(r.TZQuarterHours))
			p.SdnnCentiMs = append(p.SdnnCentiMs, r.SDNNCentiMS)
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertSdnnSamples(ctx, p)
	},
}

type workoutEffectInt struct {
	value   int64
	present bool
}

type workoutEffectFloat struct {
	bits    uint32
	present bool
}

type workoutEffectValue struct {
	maxHR, recoveryMin, optimalLoadMin, optimalLoadMax, lastValidVO2Max, endTime workoutEffectInt
	epoc, vo2Max, aerobicTE, anaerobicTE, weeklyLoad, monthlyLoad                workoutEffectFloat
	fields                                                                       string
	outOfRange                                                                   bool
}

func workoutEffectIntOf(v *int64) workoutEffectInt {
	if v == nil {
		return workoutEffectInt{}
	}
	return workoutEffectInt{value: *v, present: true}
}

func workoutEffectFloatOf(v *float64) workoutEffectFloat {
	if v == nil {
		return workoutEffectFloat{}
	}
	return workoutEffectFloat{bits: math.Float32bits(float32(*v)), present: true}
}

func workoutEffectIntFromDB(v pgtype.Int8) workoutEffectInt {
	if !v.Valid {
		return workoutEffectInt{}
	}
	return workoutEffectInt{value: v.Int64, present: true}
}

func workoutEffectFloatFromDB(v pgtype.Float4) workoutEffectFloat {
	if !v.Valid {
		return workoutEffectFloat{}
	}
	return workoutEffectFloat{bits: math.Float32bits(v.Float32), present: true}
}

func canonicalJSONObject(raw []byte) ([]byte, bool) {
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded == nil {
		return nil, false
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return nil, false
	}
	return encoded, true
}

var workoutEffectTable = sampleTable[health.WorkoutEffect, workoutEffectValue]{
	name: "workout_effects",
	normalize: func(r health.WorkoutEffect) (health.WorkoutEffect, error) {
		var err error
		r.EffectTime, err = sampleInstant(r.EffectTime, "workout_effects")
		if err != nil {
			return r, err
		}
		if len(r.Fields) == 0 {
			r.Fields = []byte("{}")
		}
		encoded, ok := canonicalJSONObject(r.Fields)
		if !ok {
			return r, invalidRow("workout_effects", "fields is not a JSON object")
		}
		r.Fields = encoded
		return r, nil
	},
	key: func(r health.WorkoutEffect) sampleKey {
		return keyOfFlag(r.EffectTime, "", r.OutOfRange)
	},
	value: func(r health.WorkoutEffect) workoutEffectValue {
		return workoutEffectValue{
			maxHR:           workoutEffectIntOf(r.MaxHR),
			recoveryMin:     workoutEffectIntOf(r.RecoveryMin),
			optimalLoadMin:  workoutEffectIntOf(r.OptimalLoadMin),
			optimalLoadMax:  workoutEffectIntOf(r.OptimalLoadMax),
			lastValidVO2Max: workoutEffectIntOf(r.LastValidVO2Max),
			endTime:         workoutEffectIntOf(r.EndTime),
			epoc:            workoutEffectFloatOf(r.EPOC),
			vo2Max:          workoutEffectFloatOf(r.VO2Max),
			aerobicTE:       workoutEffectFloatOf(r.AerobicTE),
			anaerobicTE:     workoutEffectFloatOf(r.AnaerobicTE),
			weeklyLoad:      workoutEffectFloatOf(r.WeeklyLoad),
			monthlyLoad:     workoutEffectFloatOf(r.MonthlyLoad),
			fields:          string(r.Fields),
			outOfRange:      r.OutOfRange,
		}
	},
	touch: func(*mutationBuilder, health.WorkoutEffect) {},
	stored: func(ctx context.Context, q *db.Queries, chunk []health.WorkoutEffect, sessionID string) (map[sampleKey]storedSample[workoutEffectValue], error) {
		rows, err := q.ListWorkoutEffectsByKeys(ctx, db.ListWorkoutEffectsByKeysParams{
			Keys:      instantKeys(chunk, func(r health.WorkoutEffect) time.Time { return r.EffectTime }),
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListWorkoutEffectsByKeysRow) sampleKey {
				return keyOfFlag(r.EffectTime.Time, "", r.OutOfRange)
			},
			func(r db.ListWorkoutEffectsByKeysRow) storedSample[workoutEffectValue] {
				fields, ok := canonicalJSONObject(r.Fields)
				if !ok {
					fields = r.Fields
				}
				return storedSample[workoutEffectValue]{
					value: workoutEffectValue{
						maxHR:           workoutEffectIntFromDB(r.MaxHr),
						recoveryMin:     workoutEffectIntFromDB(r.RecoveryMin),
						optimalLoadMin:  workoutEffectIntFromDB(r.OptimalLoadMin),
						optimalLoadMax:  workoutEffectIntFromDB(r.OptimalLoadMax),
						lastValidVO2Max: workoutEffectIntFromDB(r.LastValidVo2max),
						endTime:         workoutEffectIntFromDB(r.EndTime),
						epoc:            workoutEffectFloatFromDB(r.Epoc),
						vo2Max:          workoutEffectFloatFromDB(r.Vo2max),
						aerobicTE:       workoutEffectFloatFromDB(r.AerobicTe),
						anaerobicTE:     workoutEffectFloatFromDB(r.AnaerobicTe),
						weeklyLoad:      workoutEffectFloatFromDB(r.WeeklyLoad),
						monthlyLoad:     workoutEffectFloatFromDB(r.MonthlyLoad),
						fields:          string(fields),
						outOfRange:      r.OutOfRange,
					},
					observed:  r.ObservedAt.Time,
					sessionID: r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.WorkoutEffect, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertWorkoutEffectsParams{
			EffectTime:      make([]pgtype.Timestamptz, 0, n),
			MaxHr:           make([]pgtype.Numeric, 0, n),
			RecoveryMin:     make([]pgtype.Numeric, 0, n),
			OptimalLoadMin:  make([]pgtype.Numeric, 0, n),
			OptimalLoadMax:  make([]pgtype.Numeric, 0, n),
			LastValidVo2max: make([]pgtype.Numeric, 0, n),
			EndTime:         make([]pgtype.Numeric, 0, n),
			Epoc:            make([]pgtype.Numeric, 0, n),
			Vo2max:          make([]pgtype.Numeric, 0, n),
			AerobicTe:       make([]pgtype.Numeric, 0, n),
			AnaerobicTe:     make([]pgtype.Numeric, 0, n),
			WeeklyLoad:      make([]pgtype.Numeric, 0, n),
			MonthlyLoad:     make([]pgtype.Numeric, 0, n),
			Fields:          make([][]byte, 0, n),
			OutOfRange:      make([]bool, 0, n),
			SessionID:       sessionID,
			ObservedAt:      tsAt(observedAt),
		}
		for _, r := range rows {
			p.EffectTime = append(p.EffectTime, tsAt(r.EffectTime))
			p.MaxHr = append(p.MaxHr, numericInt64Ptr(r.MaxHR))
			p.RecoveryMin = append(p.RecoveryMin, numericInt64Ptr(r.RecoveryMin))
			p.OptimalLoadMin = append(p.OptimalLoadMin, numericInt64Ptr(r.OptimalLoadMin))
			p.OptimalLoadMax = append(p.OptimalLoadMax, numericInt64Ptr(r.OptimalLoadMax))
			p.LastValidVo2max = append(p.LastValidVo2max, numericInt64Ptr(r.LastValidVO2Max))
			p.EndTime = append(p.EndTime, numericInt64Ptr(r.EndTime))
			p.Epoc = append(p.Epoc, numericFloatPtr(r.EPOC))
			p.Vo2max = append(p.Vo2max, numericFloatPtr(r.VO2Max))
			p.AerobicTe = append(p.AerobicTe, numericFloatPtr(r.AerobicTE))
			p.AnaerobicTe = append(p.AnaerobicTe, numericFloatPtr(r.AnaerobicTE))
			p.WeeklyLoad = append(p.WeeklyLoad, numericFloatPtr(r.WeeklyLoad))
			p.MonthlyLoad = append(p.MonthlyLoad, numericFloatPtr(r.MonthlyLoad))
			p.Fields = append(p.Fields, r.Fields)
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertWorkoutEffects(ctx, p)
	},
}

type breathingNightValue struct {
	validTime   int64
	odiRefined  int64
	odiScore    int64
	odiDispCode int64
	version     int64
	eventCount  int64
	outOfRange  bool
}

var sleepOxygenNightTable = sampleTable[health.SleepOxygenNight, breathingNightValue]{
	name: "sleep_oxygen_nights",
	normalize: func(r health.SleepOxygenNight) (health.SleepOxygenNight, error) {
		var err error
		r.BelongTime, err = sampleInstant(r.BelongTime, "sleep_oxygen_nights")
		return r, err
	},
	key: func(r health.SleepOxygenNight) sampleKey {
		return keyOfFlag(r.BelongTime, "", r.OutOfRange)
	},
	value: func(r health.SleepOxygenNight) breathingNightValue {
		return breathingNightValue{
			int64(r.ValidTime), int64(r.ODIRefined), int64(r.ODIScore),
			int64(r.ODIDispCode), int64(r.Version), int64(r.EventCount), r.OutOfRange,
		}
	},
	touch: func(*mutationBuilder, health.SleepOxygenNight) {},
	stored: func(ctx context.Context, q *db.Queries, chunk []health.SleepOxygenNight, sessionID string) (map[sampleKey]storedSample[breathingNightValue], error) {
		rows, err := q.ListSleepOxygenNightsByKeys(ctx, db.ListSleepOxygenNightsByKeysParams{
			Keys:      instantKeys(chunk, func(r health.SleepOxygenNight) time.Time { return r.BelongTime }),
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListSleepOxygenNightsByKeysRow) sampleKey {
				return keyOfFlag(r.BelongTime.Time, "", r.OutOfRange)
			},
			func(r db.ListSleepOxygenNightsByKeysRow) storedSample[breathingNightValue] {
				return storedSample[breathingNightValue]{
					breathingNightValue{
						r.ValidTime, r.OdiRefined, int64(r.OdiScore), int64(r.OdiDispCode),
						int64(r.Version), int64(r.EventCount), r.OutOfRange,
					}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.SleepOxygenNight, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertSleepOxygenNightsParams{
			SessionID:   sessionID,
			ObservedAt:  tsAt(observedAt),
			BelongTime:  make([]pgtype.Timestamptz, 0, n),
			ValidTime:   make([]int64, 0, n),
			OdiRefined:  make([]int64, 0, n),
			OdiScore:    make([]int16, 0, n),
			OdiDispCode: make([]int16, 0, n),
			Version:     make([]int16, 0, n),
			EventCount:  make([]int16, 0, n),
			OutOfRange:  make([]bool, 0, n),
		}
		for _, r := range rows {
			p.BelongTime = append(p.BelongTime, tsAt(r.BelongTime))
			p.ValidTime = append(p.ValidTime, int64(r.ValidTime))
			p.OdiRefined = append(p.OdiRefined, int64(r.ODIRefined))
			p.OdiScore = append(p.OdiScore, int16(r.ODIScore))
			p.OdiDispCode = append(p.OdiDispCode, int16(r.ODIDispCode))
			p.Version = append(p.Version, int16(r.Version))
			p.EventCount = append(p.EventCount, int16(r.EventCount))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertSleepOxygenNights(ctx, p)
	},
}

type breathingEventValue struct {
	odTime     int64
	odValue    int64
	odDuration int64
	outOfRange bool
}

var sleepOxygenEventTable = sampleTable[health.SleepOxygenEvent, breathingEventValue]{
	name: "sleep_oxygen_events",
	normalize: func(r health.SleepOxygenEvent) (health.SleepOxygenEvent, error) {
		var err error
		r.BelongTime, err = sampleInstant(r.BelongTime, "sleep_oxygen_events")
		return r, err
	},
	key: func(r health.SleepOxygenEvent) sampleKey {
		return keyOfFlag(r.BelongTime, strconv.Itoa(int(r.Slot)), r.OutOfRange)
	},
	value: func(r health.SleepOxygenEvent) breathingEventValue {
		return breathingEventValue{int64(r.ODTime), int64(r.ODValue), int64(r.ODDuration), r.OutOfRange}
	},
	touch: func(*mutationBuilder, health.SleepOxygenEvent) {},
	stored: func(ctx context.Context, q *db.Queries, chunk []health.SleepOxygenEvent, sessionID string) (map[sampleKey]storedSample[breathingEventValue], error) {
		rows, err := q.ListSleepOxygenEventsByKeys(ctx, db.ListSleepOxygenEventsByKeysParams{
			Keys:      instantKeys(chunk, func(r health.SleepOxygenEvent) time.Time { return r.BelongTime }),
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListSleepOxygenEventsByKeysRow) sampleKey {
				return keyOfFlag(r.BelongTime.Time, strconv.Itoa(int(r.Slot)), r.OutOfRange)
			},
			func(r db.ListSleepOxygenEventsByKeysRow) storedSample[breathingEventValue] {
				return storedSample[breathingEventValue]{
					breathingEventValue{r.OdTime, r.OdValue, r.OdDuration, r.OutOfRange},
					r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.SleepOxygenEvent, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertSleepOxygenEventsParams{
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			BelongTime: make([]pgtype.Timestamptz, 0, n),
			Slot:       make([]int16, 0, n),
			OdTime:     make([]int64, 0, n),
			OdValue:    make([]int64, 0, n),
			OdDuration: make([]int64, 0, n),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.BelongTime = append(p.BelongTime, tsAt(r.BelongTime))
			p.Slot = append(p.Slot, int16(r.Slot))
			p.OdTime = append(p.OdTime, int64(r.ODTime))
			p.OdValue = append(p.OdValue, int64(r.ODValue))
			p.OdDuration = append(p.OdDuration, int64(r.ODDuration))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertSleepOxygenEvents(ctx, p)
	},
}

var stressTable = sampleTable[health.StressSample, intSampleValue]{
	name: "stress_samples",
	normalize: func(r health.StressSample) (health.StressSample, error) {
		if r.Source != health.TypeStress && r.Source != health.TypeStressSpot {
			return r, invalidRow("stress_samples", "source %q invalid", r.Source)
		}
		if !r.OutOfRange && (r.Stress < 0 || r.Stress > health.MaxStress) {
			return r, invalidRow("stress_samples", "stress out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "stress_samples")
		return r, err
	},
	key: func(r health.StressSample) sampleKey { return keyOfFlag(r.At, r.Source, r.OutOfRange) },
	value: func(r health.StressSample) intSampleValue {
		return intSampleValue{r.Stress, r.OutOfRange}
	},
	touch: func(b *mutationBuilder, r health.StressSample) {
		if r.Source == health.TypeStress {
			b.addPoint(r.At)
		}
	},
	stored: func(ctx context.Context, q *db.Queries, chunk []health.StressSample, sessionID string) (map[sampleKey]storedSample[intSampleValue], error) {
		rows, err := q.ListStressSamplesByKeys(ctx, db.ListStressSamplesByKeysParams{Keys: instantKeys(chunk, func(r health.StressSample) time.Time { return r.At }), SessionID: sessionID})
		return storedBy(rows,
			func(r db.ListStressSamplesByKeysRow) sampleKey {
				return keyOfFlag(r.SampledAt.Time, r.Source, r.OutOfRange)
			},
			func(r db.ListStressSamplesByKeysRow) storedSample[intSampleValue] {
				return storedSample[intSampleValue]{
					intSampleValue{int(r.Stress), r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.StressSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertStressSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Source:     make([]string, 0, n),
			Stress:     make([]int16, 0, n),
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Source = append(p.Source, r.Source)
			p.Stress = append(p.Stress, int16(r.Stress))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertStressSamples(ctx, p)
	},
}

var respTable = sampleTable[health.RespSample, floatSampleValue]{
	name: "resp_samples",
	normalize: func(r health.RespSample) (health.RespSample, error) {
		if !r.OutOfRange && !finiteIn(r.BRMin, health.MinBreathsPerMin, health.MaxBreathsPerMin) {
			return r, invalidRow("resp_samples", "br_min out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "resp_samples")
		return r, err
	},
	key: func(r health.RespSample) sampleKey { return keyOfFlag(r.At, "", r.OutOfRange) },
	value: func(r health.RespSample) floatSampleValue {
		return floatSampleValue{r.BRMin, r.OutOfRange}
	},
	touch: touchPoint(func(r health.RespSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.RespSample, sessionID string) (map[sampleKey]storedSample[floatSampleValue], error) {
		rows, err := q.ListRespSamplesByKeys(ctx, db.ListRespSamplesByKeysParams{Keys: instantKeys(chunk, func(r health.RespSample) time.Time { return r.At }), SessionID: sessionID})
		return storedBy(rows,
			func(r db.ListRespSamplesByKeysRow) sampleKey { return keyOfFlag(r.SampledAt.Time, "", r.OutOfRange) },
			func(r db.ListRespSamplesByKeysRow) storedSample[floatSampleValue] {
				return storedSample[floatSampleValue]{
					floatSampleValue{r.BrMin, r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.RespSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertRespSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			BrMin:      make([]float32, 0, n),
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.BrMin = append(p.BrMin, float32(r.BRMin))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertRespSamples(ctx, p)
	},
}

type spo2Value struct {
	pct        int
	mode       string
	outOfRange bool
}

var spo2Table = sampleTable[health.SpO2Sample, spo2Value]{
	name: "spo2_samples",
	normalize: func(r health.SpO2Sample) (health.SpO2Sample, error) {
		const table = "spo2_samples"
		if r.Source != health.TypeSpO2 {
			return r, invalidRow(table, "source %q invalid", r.Source)
		}
		if r.Mode != health.SpO2ModeAuto && r.Mode != health.SpO2ModeManual {
			return r, invalidRow(table, "mode %q invalid", r.Mode)
		}
		if !r.OutOfRange && (r.Pct < health.MinSpO2Pct || r.Pct > health.MaxSpO2Pct) {
			return r, invalidRow(table, "pct out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, table)
		return r, err
	},
	key: func(r health.SpO2Sample) sampleKey { return keyOfFlag(r.At, r.Source, r.OutOfRange) },
	value: func(r health.SpO2Sample) spo2Value {
		return spo2Value{r.Pct, r.Mode, r.OutOfRange}
	},
	touch: touchPoint(func(r health.SpO2Sample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.SpO2Sample, sessionID string) (map[sampleKey]storedSample[spo2Value], error) {
		sources := make([]string, 0, len(chunk))
		for _, r := range chunk {
			sources = append(sources, r.Source)
		}
		rows, err := q.ListSpo2SamplesByKeys(ctx, db.ListSpo2SamplesByKeysParams{
			Keys:      instantKeys(chunk, func(r health.SpO2Sample) time.Time { return r.At }),
			Sources:   sources,
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListSpo2SamplesByKeysRow) sampleKey {
				return keyOfFlag(r.SampledAt.Time, r.Source, r.OutOfRange)
			},
			func(r db.ListSpo2SamplesByKeysRow) storedSample[spo2Value] {
				return storedSample[spo2Value]{
					spo2Value{int(r.Pct), r.Mode, r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.SpO2Sample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertSpo2SamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Source:     make([]string, 0, n),
			Pct:        make([]int16, 0, n),
			Mode:       make([]string, 0, n),
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Source = append(p.Source, r.Source)
			p.Pct = append(p.Pct, int16(r.Pct))
			p.Mode = append(p.Mode, r.Mode)
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertSpo2Samples(ctx, p)
	},
}

type paiValue struct {
	score     int
	sampledAt int64
}

var paiTable = sampleTable[health.PAIScore, paiValue]{
	name: "pai_scores",
	normalize: func(r health.PAIScore) (health.PAIScore, error) {
		if r.Score < 0 || r.Score > health.MaxPAIScore {
			return r, invalidRow("pai_scores", "score out of range")
		}
		if len(r.Sources) == 0 {
			return r, invalidRow("pai_scores", "sources required")
		}
		var err error
		r.SampledAt, err = sampleInstant(r.SampledAt, "pai_scores")
		r.DayKey = health.DayOf(r.DayKey)
		return r, err
	},
	key:   func(r health.PAIScore) sampleKey { return keyOf(r.DayKey, "") },
	value: func(r health.PAIScore) paiValue { return paiValue{r.Score, r.SampledAt.UnixNano()} },
	touch: func(b *mutationBuilder, r health.PAIScore) { b.addDay(r.DayKey) },
	stored: func(ctx context.Context, q *db.Queries, chunk []health.PAIScore, _ string) (map[sampleKey]storedSample[paiValue], error) {
		days := make([]time.Time, 0, len(chunk))
		for _, r := range chunk {
			days = append(days, r.DayKey)
		}
		rows, err := q.ListPaiScoresByDays(ctx, pgDates(days))
		return storedBy(rows,
			func(r db.PaiScore) sampleKey { return keyOf(dateOf(r.DayKey), "") },
			func(r db.PaiScore) storedSample[paiValue] {
				return storedSample[paiValue]{paiValue{int(r.Score), r.SampledAt.Time.UnixNano()}, r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.PAIScore, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertPaiScoresParams{
			DayKey:     make([]pgtype.Date, 0, n),
			Score:      make([]int16, 0, n),
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			ObservedAt: tsAt(observedAt),
			SessionID:  sessionID,
			Sources:    make([]string, 0, n),
		}
		for _, r := range rows {
			p.DayKey = append(p.DayKey, pgDate(r.DayKey))
			p.Score = append(p.Score, int16(r.Score))
			p.SampledAt = append(p.SampledAt, tsAt(r.SampledAt))
			p.Sources = append(p.Sources, strings.Join(r.Sources, ","))
		}
		return q.UpsertPaiScores(ctx, p)
	},
}
