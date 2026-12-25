package parse

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// Window is the plausibility rule for one parse. Now is the server clock at
// the moment the upload is parsed.
type Window struct {
	Now time.Time
}

const (
	ErrCodeInvalidCatalog     = "invalid_catalog"
	ErrCodeMissingAnchor      = "missing_anchor"
	ErrCodeInvalidWindow      = "invalid_window"
	ErrCodeInvalidFraming     = "invalid_framing"
	ErrCodeUnsupportedVersion = "unsupported_version"
	ErrCodeCountOverflow      = "count_overflow"
	ErrCodeMalformedProtobuf  = "malformed_protobuf"
)

type ParseError struct {
	Code       string
	TypeCode   string
	ByteOffset int
	Reason     string
	entryIndex *int
}

func (e *ParseError) Error() string {
	reason := e.Reason
	if reason == "" {
		reason = "parse error"
	}
	if e.TypeCode != "" {
		return fmt.Sprintf("%s [%s] at byte %d: %s", e.Code, e.TypeCode, e.ByteOffset, reason)
	}
	return fmt.Sprintf("%s at byte %d: %s", e.Code, e.ByteOffset, reason)
}

func newError(code, typeCode string, offset int, format string, args ...any) *ParseError {
	return &ParseError{
		Code: code, TypeCode: typeCode, ByteOffset: offset,
		Reason: fmt.Sprintf(format, args...),
	}
}

// warningTypeRejected marks a type that failed structurally. Its Key and
// Reason name the type and the failure code.
const warningTypeRejected = "type_rejected"

// Warnings must not carry raw bytes or device identity.
type Warning struct {
	Code       string
	ByteOffset int
	Count      int
	Key        string
	Reason     string
	entryIndex *int
}

func (w Warning) String() string {
	if w.Code == warningTypeRejected {
		msg := fmt.Sprintf("%s key=%s reason=%s offset=%d", w.Code, w.Key, w.Reason, w.ByteOffset)
		if w.entryIndex != nil {
			msg += fmt.Sprintf(" entry_index=%d", *w.entryIndex)
		}
		return msg
	}
	return fmt.Sprintf("%s offset=%d count=%d", w.Code, w.ByteOffset, w.Count)
}

type TypeResult struct {
	Status string
	Rows   int
	// Rows counts eligible observations only. Flagged counts retained
	// observations that are ineligible (out of range or implausible time).
	// Dropped counts discarded records that were not retained.
	Dropped          int
	Flagged          int
	ProcessedThrough *time.Time
	Warnings         []Warning
}

type ParsedBatch struct {
	Observations        health.Observations
	WorkoutDetailPages  []WorkoutDetailPage
	BatteryReadings     []health.BatteryReading
	BatteryModules      []health.BatteryModuleInfo
	LiveActivity        []health.LiveActivitySnapshot
	StrapAuthInfo       []health.StrapAuthInfo
	StrapConnectionSize []health.StrapConnectionSize
	Types               map[string]TypeResult
}

func (w Window) validate() error {
	if w.Now.IsZero() {
		return newError(ErrCodeInvalidWindow, "", 0, "parse clock is required")
	}
	return nil
}

func (w Window) low() time.Time  { return keptFloor() }
func (w Window) high() time.Time { return w.Now.Add(futureGrace) }

func (w Window) contains(at time.Time) bool {
	return !at.Before(w.low()) && !at.After(w.high())
}

func (w Window) containsInterval(start, end time.Time) bool {
	return !start.Before(w.low()) && !end.After(w.high())
}

// keepsMinute drops minutes before the floor.
func keepsMinute(at time.Time) bool {
	return !at.Before(keptFloor())
}

type decoder struct {
	code   string
	decode func(raw []byte) error
}

// adapt wraps a typed parser: it stores the rows through set and the result
// under code.
func adapt[T any](out *ParsedBatch, code string, parse func([]byte) (T, TypeResult, error), set func(T)) decoder {
	return decoder{code, func(raw []byte) error {
		rows, result, err := parse(raw)
		if err != nil {
			return err
		}
		set(rows)
		out.Types[code] = result
		return nil
	}}
}

func assign[T any](dst *T) func(T) { return func(rows T) { *dst = rows } }

func appendTo[E any](dst *[]E) func([]E) {
	return func(rows []E) { *dst = append(*dst, rows...) }
}

func ParseBlobs(catalog Catalog, blobs map[string][]byte, window Window) (ParsedBatch, error) {
	if err := window.validate(); err != nil {
		return ParsedBatch{}, err
	}
	if err := catalog.validatePages(blobs); err != nil {
		return ParsedBatch{}, err
	}
	out := ParsedBatch{Types: make(map[string]TypeResult, len(blobs))}
	obs := &out.Observations
	var paiDevice, paiChannel []health.PAIRecord
	dailyHR := func(code string, maxBPM int16, dst *[]health.DailyHRSample) decoder {
		return adapt(&out, code, func(raw []byte) ([]health.DailyHRSample, TypeResult, error) {
			return parseDailyHR(code, raw, catalog, window, maxBPM)
		}, assign(dst))
	}
	hrFlat := func(source string) decoder {
		return adapt(&out, source, func(raw []byte) ([]health.HeartRateSample, TypeResult, error) {
			return parseHRFlat(source, raw, catalog, window)
		}, appendTo(&obs.HeartRate))
	}
	decoders := []decoder{
		{health.TypeActivity, func(raw []byte) error {
			minutes, hr, steps, result, err := parseActivity(raw, catalog, window)
			if err != nil {
				return err
			}
			obs.HeartRate = append(obs.HeartRate, hr...)
			obs.Steps = steps
			obs.ActivityMinutes = minutes
			out.Types[health.TypeActivity] = result
			return nil
		}},
		{health.TypeActivityDetail, func(raw []byte) error {
			minutes, result, err := parseActivityDetail(raw, catalog)
			if err != nil {
				return err
			}
			obs.ActivityDetail = minutes
			out.Types[health.TypeActivityDetail] = result
			return nil
		}},
		adapt(&out, health.TypeWorkout, func(raw []byte) ([]health.ActivityRow, TypeResult, error) {
			return parseWorkoutSummaries(raw, window, findEntry(catalog, health.TypeWorkout))
		}, assign(&obs.Workouts)),
		{health.TypeWorkoutDetail, func(raw []byte) error {
			samples, pages, result, err := parseWorkoutDetail(raw, catalog, window)
			if err != nil {
				return err
			}
			obs.WorkoutHRSamples = samples
			out.WorkoutDetailPages = pages
			out.Types[health.TypeWorkoutDetail] = result
			return nil
		}},
		adapt(&out, health.TypePAI, func(raw []byte) ([]health.PAIRecord, TypeResult, error) {
			return parsePAI(raw, window)
		}, assign(&paiDevice)),
		adapt(&out, health.TypePAIChannel, func(raw []byte) ([]health.PAIRecord, TypeResult, error) {
			return parsePAIChannel(raw, window)
		}, assign(&paiChannel)),
		adapt(&out, health.TypeStress, func(raw []byte) ([]health.StressSample, TypeResult, error) {
			return parseStress(raw, catalog, window)
		}, assign(&obs.Stress)),
		adapt(&out, health.TypeStressSpot, func(raw []byte) ([]health.StressSample, TypeResult, error) {
			return parseScalarRecords(stressSpotSpec, raw, window)
		}, appendTo(&obs.Stress)),
		adapt(&out, health.TypeSpO2, func(raw []byte) ([]health.SpO2Sample, TypeResult, error) {
			return parseSpO2(raw, catalog, window)
		}, assign(&obs.SpO2)),
		{health.TypeSpO2Sleep, func(raw []byte) error {
			result, err := parseSpO2Sleep(raw, catalog)
			if err != nil {
				return err
			}
			out.Types[health.TypeSpO2Sleep] = result
			return nil
		}},
		adapt(&out, health.TypeTemperature, func(raw []byte) ([]health.TemperatureSample, TypeResult, error) {
			return parseTemperature(raw, catalog, window)
		}, assign(&obs.Temperature)),
		adapt(&out, health.TypeRespiration, func(raw []byte) ([]health.RespSample, TypeResult, error) {
			return parseScalarRecords(respirationSpec, raw, window)
		}, assign(&obs.Resp)),
		adapt(&out, health.TypeRecoveryHR, func(raw []byte) ([]health.RecoveryHRBlock, TypeResult, error) {
			return parseRecoveryHR(raw, window)
		}, assign(&obs.RecoveryHR)),
		adapt(&out, health.TypeSleep, func(raw []byte) ([]health.SleepRow, TypeResult, error) {
			return parseSleep(raw, window)
		}, assign(&obs.Sleep)),
		{health.TypeProbe, func(raw []byte) error { return decodeProbe(&out, raw) }},
		adapt(&out, health.TypeHRV, func(raw []byte) ([]health.HRVSample, TypeResult, error) {
			return parseScalarRecords(hrvSpec, raw, window)
		}, assign(&obs.HRV)),
		adapt(&out, health.TypeSDNN, func(raw []byte) ([]health.SDNNSample, TypeResult, error) {
			return parseSDNN(raw, catalog, window)
		}, assign(&obs.SDNN)),
		adapt(&out, health.TypeWorkoutEffect, func(raw []byte) ([]health.WorkoutEffect, TypeResult, error) {
			return parseWorkoutEffects(raw, catalog, window)
		}, assign(&obs.WorkoutEffects)),
		adapt(&out, health.TypeStrapReadiness, func(raw []byte) ([]health.StrapReadiness, TypeResult, error) {
			return parseStrapReadiness(raw, catalog, window)
		}, assign(&obs.StrapReadiness)),
		{health.TypeBreathing, func(raw []byte) error {
			nights, events, result, err := parseBreathing(raw, catalog, window)
			if err != nil {
				return err
			}
			obs.SleepOxygenNights = nights
			obs.SleepOxygenEvents = events
			out.Types[health.TypeBreathing] = result
			return nil
		}},
		adapt(&out, health.TypeHRBlocks, func(raw []byte) ([]health.HeartRateSample, TypeResult, error) {
			return parseHRBlocks(raw, catalog, window)
		}, appendTo(&obs.HeartRate)),
		dailyHR(health.TypeDailyRestingHR, health.MaxDailyRestingBPM, &obs.DailyRestingHR),
		dailyHR(health.TypeDailyMaxHR, health.MaxDailyPeakBPM, &obs.DailyMaxHR),
		hrFlat(health.TypeHRManual),
		hrFlat(health.TypeHRFlatOlder),
		hrFlat(health.TypeHRFlat),
	}
	for _, decoder := range decoders {
		raw := blobs[decoder.code]
		if len(raw) == 0 {
			continue
		}
		err := decoder.decode(raw)
		if err == nil {
			continue
		}
		result, typeErr := typeFailure(decoder.code, err)
		if typeErr != nil {
			return ParsedBatch{}, typeErr
		}
		out.Types[decoder.code] = result
	}
	slices.SortStableFunc(obs.HeartRate, func(a, b health.HeartRateSample) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		if c := strings.Compare(a.Source, b.Source); c != 0 {
			return c
		}
		switch {
		case a.OutOfRange == b.OutOfRange:
			return 0
		case b.OutOfRange:
			return -1
		}
		return 1
	})
	obs.PAIRecords = mergePAIRecords(paiChannel, paiDevice)
	obs.PAI = paiScores(obs.PAIRecords)
	for code, result := range out.Types {
		result.Warnings = sortWarnings(result.Warnings)
		out.Types[code] = result
	}
	return out, nil
}

// decodeProbe parses the probe part and every decoder that reads its entries.
// Any entry failure rejects the whole probe type.
func decodeProbe(out *ParsedBatch, raw []byte) error {
	entries, result, err := parseProbe(raw)
	if err != nil {
		return err
	}
	readings, modules, err := parseBattery(entries)
	if err != nil {
		return err
	}
	authInfo, connectionSizes, deviceWarnings, err := parseDeviceInfo(entries)
	if err != nil {
		return err
	}
	result.Warnings = append(result.Warnings, deviceWarnings...)
	out.StrapAuthInfo, out.StrapConnectionSize = authInfo, connectionSizes
	for _, row := range readings {
		if row.OutOfRange {
			result.Flagged++
		}
	}
	snapshots, err := parseLiveActivity(entries)
	if err != nil {
		return err
	}
	for _, row := range snapshots {
		if row.PartialPair {
			result.Warnings = append(result.Warnings, Warning{
				Code: warningLiveActivityPartialPair, ByteOffset: entries[row.EntryIndex].offset,
				entryIndex: new(row.EntryIndex),
			})
		}
	}
	out.BatteryReadings, out.BatteryModules = readings, modules
	out.LiveActivity = snapshots
	out.Types[health.TypeProbe] = result
	return nil
}

// typeFailure turns a decoder error into that type's result: a structural
// failure rejects it, an unknown version leaves it raw. Any other error, such
// as an invalid catalog, fails the whole request.
func typeFailure(code string, err error) (TypeResult, error) {
	var parseErr *ParseError
	if !errors.As(err, &parseErr) {
		return TypeResult{}, err
	}
	switch parseErr.Code {
	case ErrCodeInvalidFraming, ErrCodeCountOverflow, ErrCodeMalformedProtobuf, ErrCodeMissingAnchor, ErrCodeMalformedProbe, errCodeBatteryEntryMalformed, errCodeLiveActivityMalformed, errCodeDeviceInfoMalformed:
		return TypeResult{
			Status: StatusRejected,
			Warnings: []Warning{{
				Code: warningTypeRejected, Key: code, Reason: parseErr.Code, ByteOffset: parseErr.ByteOffset,
				entryIndex: parseErr.entryIndex,
			}},
		}, nil
	case ErrCodeUnsupportedVersion:
		return TypeResult{
			Status:   StatusRawOnly,
			Warnings: []Warning{{Code: parseErr.Code, ByteOffset: parseErr.ByteOffset}},
		}, nil
	}
	return TypeResult{}, err
}

func sortWarnings(w []Warning) []Warning {
	if len(w) == 0 {
		return nil
	}
	slices.SortStableFunc(w, func(a, b Warning) int {
		if c := strings.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		return cmp.Compare(a.ByteOffset, b.ByteOffset)
	})
	return w
}
