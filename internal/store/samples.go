package store

import (
	"context"
	"math"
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
	stored    func(context.Context, *db.Queries, []T) (map[sampleKey]storedSample[V], error)
	upsert    func(context.Context, *db.Queries, []T, string, time.Time) error
}

func writeSamples[T any, V comparable](ctx context.Context, q *db.Queries, t sampleTable[T, V],
	rows []T, sessionID string, observedAt time.Time, b *mutationBuilder) error {
	normalized := make([]T, 0, len(rows))
	for _, r := range rows {
		n, err := t.normalize(r)
		if err != nil {
			return err
		}
		normalized = append(normalized, n)
	}
	normalized, err := dedupeSamples(t.name, normalized, t.key, t.value)
	if err != nil {
		return err
	}
	for start := 0; start < len(normalized); start += sampleBatchSize {
		chunk := normalized[start:min(start+sampleBatchSize, len(normalized))]
		prev, err := t.stored(ctx, q, chunk)
		if err != nil {
			return err
		}
		write := chunk[:0]
		for _, r := range chunk {
			old, exists := prev[t.key(r)]
			if exists && !tupleGE(observedAt, sessionID, old.observed, old.sessionID) {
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

func dedupeSamples[T any, V comparable](table string, rows []T, key func(T) sampleKey,
	value func(T) V) ([]T, error) {
	seen := make(map[sampleKey]int, len(rows))
	out := make([]T, 0, len(rows))
	for _, r := range rows {
		k := key(r)
		if i, ok := seen[k]; ok {
			if value(out[i]) != value(r) {
				return nil, invalidRow(table, "conflicting duplicate row for one key")
			}
			continue
		}
		seen[k] = len(out)
		out = append(out, r)
	}
	return out, nil
}

func sampleInstant(at time.Time, table string) (time.Time, error) {
	if err := validateInstant(at, table); err != nil {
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

var heartRateTable = sampleTable[health.HeartRateSample, int]{
	name: "heart_rate_samples",
	normalize: func(r health.HeartRateSample) (health.HeartRateSample, error) {
		const table = "heart_rate_samples"
		if r.Source != health.TypeActivity && r.Source != health.TypeContinuousHR {
			return r, invalidRow(table, "source %q invalid", r.Source)
		}
		if r.BPM < health.MinBPM || r.BPM > health.MaxBPM {
			return r, invalidRow(table, "bpm out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, table)
		return r, err
	},
	key:   func(r health.HeartRateSample) sampleKey { return keyOf(r.At, r.Source) },
	value: func(r health.HeartRateSample) int { return r.BPM },
	touch: touchPoint(func(r health.HeartRateSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.HeartRateSample) (map[sampleKey]storedSample[int], error) {
		sources := make([]string, 0, len(chunk))
		for _, r := range chunk {
			sources = append(sources, r.Source)
		}
		rows, err := q.ListHeartRateSamplesByKeys(ctx, db.ListHeartRateSamplesByKeysParams{
			Keys:    instantKeys(chunk, func(r health.HeartRateSample) time.Time { return r.At }),
			Sources: sources,
		})
		return storedBy(rows,
			func(r db.ListHeartRateSamplesByKeysRow) sampleKey { return keyOf(r.SampledAt.Time, r.Source) },
			func(r db.ListHeartRateSamplesByKeysRow) storedSample[int] {
				return storedSample[int]{int(r.Bpm), r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.HeartRateSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertHeartRateSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Source:     make([]string, 0, n),
			Bpm:        make([]int16, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Source = append(p.Source, r.Source)
			p.Bpm = append(p.Bpm, int16(r.BPM))
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
		}
		return q.UpsertHeartRateSamples(ctx, p)
	},
}

var stepTable = sampleTable[health.StepSample, int]{
	name: "step_samples",
	normalize: func(r health.StepSample) (health.StepSample, error) {
		if r.Steps < 0 || r.Steps > health.MaxStepsPerMinute {
			return r, invalidRow("step_samples", "steps out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "step_samples")
		return r, err
	},
	key:   func(r health.StepSample) sampleKey { return keyOf(r.At, "") },
	value: func(r health.StepSample) int { return r.Steps },
	touch: touchPoint(func(r health.StepSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.StepSample) (map[sampleKey]storedSample[int], error) {
		rows, err := q.ListStepSamplesByKeys(ctx, instantKeys(chunk, func(r health.StepSample) time.Time { return r.At }))
		return storedBy(rows,
			func(r db.ListStepSamplesByKeysRow) sampleKey { return keyOf(r.SampledAt.Time, "") },
			func(r db.ListStepSamplesByKeysRow) storedSample[int] {
				return storedSample[int]{int(r.Steps), r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.StepSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertStepSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Steps:      make([]int16, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Steps = append(p.Steps, int16(r.Steps))
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
		}
		return q.UpsertStepSamples(ctx, p)
	},
}

var temperatureTable = sampleTable[health.TemperatureSample, int]{
	name: "temperature_samples",
	normalize: func(r health.TemperatureSample) (health.TemperatureSample, error) {
		if r.CentiC < 0 || r.CentiC > health.MaxCentiC {
			return r, invalidRow("temperature_samples", "celsius out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "temperature_samples")
		return r, err
	},
	key:   func(r health.TemperatureSample) sampleKey { return keyOf(r.At, "") },
	value: func(r health.TemperatureSample) int { return r.CentiC },
	touch: touchPoint(func(r health.TemperatureSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.TemperatureSample) (map[sampleKey]storedSample[int], error) {
		rows, err := q.ListTemperatureSamplesByKeys(ctx, instantKeys(chunk, func(r health.TemperatureSample) time.Time { return r.At }))
		return storedBy(rows,
			func(r db.ListTemperatureSamplesByKeysRow) sampleKey { return keyOf(r.SampledAt.Time, "") },
			func(r db.ListTemperatureSamplesByKeysRow) storedSample[int] {
				return storedSample[int]{int(r.CentiC), r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.TemperatureSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertTemperatureSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Celsius:    make([]pgtype.Numeric, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
		}
		for _, r := range rows {
			celsius, err := numericFromFloat(float64(r.CentiC) / 100)
			if err != nil {
				return invalidRow("temperature_samples", "celsius not representable")
			}
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Celsius = append(p.Celsius, celsius)
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
		}
		return q.UpsertTemperatureSamples(ctx, p)
	},
}

var hrvTable = sampleTable[health.HRVSample, float64]{
	name: "hrv_samples",
	normalize: func(r health.HRVSample) (health.HRVSample, error) {
		if !finiteIn(r.RMSSDMS, 0, health.MaxRMSSDMS) || r.RMSSDMS == 0 {
			return r, invalidRow("hrv_samples", "rmssd_ms out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "hrv_samples")
		return r, err
	},
	key:   func(r health.HRVSample) sampleKey { return keyOf(r.At, "") },
	value: func(r health.HRVSample) float64 { return r.RMSSDMS },
	touch: touchPoint(func(r health.HRVSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.HRVSample) (map[sampleKey]storedSample[float64], error) {
		rows, err := q.ListHrvSamplesByKeys(ctx, instantKeys(chunk, func(r health.HRVSample) time.Time { return r.At }))
		return storedBy(rows,
			func(r db.ListHrvSamplesByKeysRow) sampleKey { return keyOf(r.SampledAt.Time, "") },
			func(r db.ListHrvSamplesByKeysRow) storedSample[float64] {
				return storedSample[float64]{r.Rmssd, r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.HRVSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertHrvSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Rmssd:      make([]float32, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Rmssd = append(p.Rmssd, float32(r.RMSSDMS))
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
		}
		return q.UpsertHrvSamples(ctx, p)
	},
}

var stressTable = sampleTable[health.StressSample, int]{
	name: "stress_samples",
	normalize: func(r health.StressSample) (health.StressSample, error) {
		if r.Stress < 0 || r.Stress > health.MaxStress {
			return r, invalidRow("stress_samples", "stress out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "stress_samples")
		return r, err
	},
	key:   func(r health.StressSample) sampleKey { return keyOf(r.At, "") },
	value: func(r health.StressSample) int { return r.Stress },
	touch: touchPoint(func(r health.StressSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.StressSample) (map[sampleKey]storedSample[int], error) {
		rows, err := q.ListStressSamplesByKeys(ctx, instantKeys(chunk, func(r health.StressSample) time.Time { return r.At }))
		return storedBy(rows,
			func(r db.ListStressSamplesByKeysRow) sampleKey { return keyOf(r.SampledAt.Time, "") },
			func(r db.ListStressSamplesByKeysRow) storedSample[int] {
				return storedSample[int]{int(r.Stress), r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.StressSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertStressSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Stress:     make([]int16, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Stress = append(p.Stress, int16(r.Stress))
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
		}
		return q.UpsertStressSamples(ctx, p)
	},
}

var respTable = sampleTable[health.RespSample, float64]{
	name: "resp_samples",
	normalize: func(r health.RespSample) (health.RespSample, error) {
		if !finiteIn(r.BRMin, health.MinBreathsPerMin, health.MaxBreathsPerMin) {
			return r, invalidRow("resp_samples", "br_min out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, "resp_samples")
		return r, err
	},
	key:   func(r health.RespSample) sampleKey { return keyOf(r.At, "") },
	value: func(r health.RespSample) float64 { return r.BRMin },
	touch: touchPoint(func(r health.RespSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.RespSample) (map[sampleKey]storedSample[float64], error) {
		rows, err := q.ListRespSamplesByKeys(ctx, instantKeys(chunk, func(r health.RespSample) time.Time { return r.At }))
		return storedBy(rows,
			func(r db.ListRespSamplesByKeysRow) sampleKey { return keyOf(r.SampledAt.Time, "") },
			func(r db.ListRespSamplesByKeysRow) storedSample[float64] {
				return storedSample[float64]{r.BrMin, r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.RespSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertRespSamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			BrMin:      make([]float32, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.BrMin = append(p.BrMin, float32(r.BRMin))
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
		}
		return q.UpsertRespSamples(ctx, p)
	},
}

type spo2Value struct {
	pct  int
	mode string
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
		if r.Pct < health.MinSpO2Pct || r.Pct > health.MaxSpO2Pct {
			return r, invalidRow(table, "pct out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, table)
		return r, err
	},
	key:   func(r health.SpO2Sample) sampleKey { return keyOf(r.At, r.Source) },
	value: func(r health.SpO2Sample) spo2Value { return spo2Value{r.Pct, r.Mode} },
	touch: touchPoint(func(r health.SpO2Sample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.SpO2Sample) (map[sampleKey]storedSample[spo2Value], error) {
		sources := make([]string, 0, len(chunk))
		for _, r := range chunk {
			sources = append(sources, r.Source)
		}
		rows, err := q.ListSpo2SamplesByKeys(ctx, db.ListSpo2SamplesByKeysParams{
			Keys:    instantKeys(chunk, func(r health.SpO2Sample) time.Time { return r.At }),
			Sources: sources,
		})
		return storedBy(rows,
			func(r db.ListSpo2SamplesByKeysRow) sampleKey { return keyOf(r.SampledAt.Time, r.Source) },
			func(r db.ListSpo2SamplesByKeysRow) storedSample[spo2Value] {
				return storedSample[spo2Value]{spo2Value{int(r.Pct), r.Mode}, r.ObservedAt.Time, r.SessionID}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.SpO2Sample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertSpo2SamplesParams{
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Source:     make([]string, 0, n),
			Pct:        make([]int16, 0, n),
			Mode:       make([]string, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
		}
		for _, r := range rows {
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Source = append(p.Source, r.Source)
			p.Pct = append(p.Pct, int16(r.Pct))
			p.Mode = append(p.Mode, r.Mode)
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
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
		var err error
		r.SampledAt, err = sampleInstant(r.SampledAt, "pai_scores")
		r.DayKey = health.DayOf(r.DayKey)
		return r, err
	},
	key:   func(r health.PAIScore) sampleKey { return keyOf(r.DayKey, "") },
	value: func(r health.PAIScore) paiValue { return paiValue{r.Score, r.SampledAt.UnixNano()} },
	touch: func(b *mutationBuilder, r health.PAIScore) { b.addDay(r.DayKey) },
	stored: func(ctx context.Context, q *db.Queries, chunk []health.PAIScore) (map[sampleKey]storedSample[paiValue], error) {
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
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
			SessionID:  make([]string, 0, n),
		}
		for _, r := range rows {
			p.DayKey = append(p.DayKey, pgDate(r.DayKey))
			p.Score = append(p.Score, int16(r.Score))
			p.SampledAt = append(p.SampledAt, tsAt(r.SampledAt))
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
			p.SessionID = append(p.SessionID, sessionID)
		}
		return q.UpsertPaiScores(ctx, p)
	},
}
