package parse

import (
	"fmt"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type Window struct {
	StartedAt time.Time
	EndedAt   time.Time
}

const (
	statusAccepted = "accepted"
	StatusPartial  = "partial"
	StatusRawOnly  = "raw_only"
)

const (
	ErrCodeInvalidCatalog      = "invalid_catalog"
	ErrCodeMissingAnchor       = "missing_anchor"
	ErrCodeInvalidWindow       = "invalid_window"
	ErrCodeInvalidFraming      = "invalid_framing"
	ErrCodeUnsupportedVersion  = "unsupported_version"
	ErrCodeUnsupportedTimezone = "unsupported_timezone"
	ErrCodeCountOverflow       = "count_overflow"
	ErrCodeMalformedProtobuf   = "malformed_protobuf"
)

type ParseError struct {
	Code       string
	TypeCode   string
	ByteOffset int
	Reason     string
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

// Warnings must not carry raw bytes or device identity.
type Warning struct {
	Code       string
	ByteOffset int
	Count      int
}

func (w Warning) String() string {
	return fmt.Sprintf("%s offset=%d count=%d", w.Code, w.ByteOffset, w.Count)
}

type TypeResult struct {
	Status           string
	Rows             int
	Dropped          int
	TrailingBytes    int
	ProcessedThrough *time.Time
	Warnings         []Warning
}

type ParsedBatch struct {
	Observations health.Observations
	Types        map[string]TypeResult
}

func (w Window) validate() error {
	if w.StartedAt.IsZero() || w.EndedAt.IsZero() {
		return newError(ErrCodeInvalidWindow, "", 0, "session start and end are required")
	}
	if w.EndedAt.Before(w.StartedAt) {
		return newError(ErrCodeInvalidWindow, "", 0, "session end is before its start")
	}
	return nil
}

func (w Window) low() time.Time  { return w.StartedAt.Add(-measuredWindowSlack) }
func (w Window) high() time.Time { return w.EndedAt.Add(measuredWindowTail) }

func (w Window) contains(at time.Time) bool {
	return !at.Before(w.low()) && !at.After(w.high())
}

func (w Window) containsInterval(start, end time.Time) bool {
	return !start.Before(w.low()) && !end.After(w.high())
}

func ParseBlobs(catalog Catalog, blobs map[string][]byte, window Window) (ParsedBatch, error) {
	if err := window.validate(); err != nil {
		return ParsedBatch{}, err
	}
	if err := catalog.validatePages(blobs); err != nil {
		return ParsedBatch{}, err
	}
	out := ParsedBatch{Types: make(map[string]TypeResult, len(blobs))}

	if raw := blobs[health.TypeActivity]; len(raw) > 0 {
		hr, steps, result, err := parseActivity(raw, catalog, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.HeartRate = hr
		out.Observations.Steps = steps
		out.Types[health.TypeActivity] = result
	}
	if raw := blobs[health.TypeWorkout]; len(raw) > 0 {
		workouts, result, err := parseWorkoutSummaries(raw, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.Workouts = workouts
		out.Types[health.TypeWorkout] = result
	}
	if raw := blobs[health.TypeWorkoutDetail]; len(raw) > 0 {
		blocks, err := parseWorkoutDetailBlocks(raw)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Types[health.TypeWorkoutDetail] = attachWorkoutDetails(out.Observations.Workouts, blocks)
	}
	if raw := blobs[health.TypePAI]; len(raw) > 0 {
		pai, result, err := parsePAI(raw, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.PAI = pai
		out.Types[health.TypePAI] = result
	}
	if raw := blobs[health.TypeStress]; len(raw) > 0 {
		stress, result, err := parseStress(raw, catalog, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.Stress = stress
		out.Types[health.TypeStress] = result
	}
	if raw := blobs[health.TypeSpO2]; len(raw) > 0 {
		spo2, result, err := parseSpO2(raw, catalog, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.SpO2 = spo2
		out.Types[health.TypeSpO2] = result
	}
	if raw := blobs[health.TypeSpO2Sleep]; len(raw) > 0 {
		result, err := parseSpO2Sleep(raw, catalog)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Types[health.TypeSpO2Sleep] = result
	}
	if raw := blobs[health.TypeTemperature]; len(raw) > 0 {
		temperature, result, err := parseTemperature(raw, catalog, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.Temperature = temperature
		out.Types[health.TypeTemperature] = result
	}
	if raw := blobs[health.TypeRespiration]; len(raw) > 0 {
		respiration, result, err := parseScalarRecords(respirationSpec, raw, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.Resp = respiration
		out.Types[health.TypeRespiration] = result
	}
	if raw := blobs[health.TypeContinuousHR]; len(raw) > 0 {
		hr, result, err := parseContinuousHR(raw, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.HeartRate = mergeHeartRate(out.Observations.HeartRate, hr)
		out.Types[health.TypeContinuousHR] = result
	}
	if raw := blobs[health.TypeSleep]; len(raw) > 0 {
		sleep, result, err := parseSleep(raw, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.Sleep = sleep
		out.Types[health.TypeSleep] = result
	}
	if raw := blobs[health.TypeHRV]; len(raw) > 0 {
		hrv, result, err := parseScalarRecords(hrvSpec, raw, window)
		if err != nil {
			return ParsedBatch{}, err
		}
		out.Observations.HRV = hrv
		out.Types[health.TypeHRV] = result
	}
	for code, result := range out.Types {
		result.Warnings = sortWarnings(result.Warnings)
		out.Types[code] = result
	}
	return out, nil
}

func sortWarnings(w []Warning) []Warning {
	if len(w) == 0 {
		return nil
	}
	sort.SliceStable(w, func(i, j int) bool {
		if w[i].Code != w[j].Code {
			return w[i].Code < w[j].Code
		}
		return w[i].ByteOffset < w[j].ByteOffset
	})
	return w
}

func mergeHeartRate(existing, extra []health.HeartRateSample) []health.HeartRateSample {
	out := make([]health.HeartRateSample, 0, len(existing)+len(extra))
	out = append(out, existing...)
	out = append(out, extra...)
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.Before(out[j].At)
		}
		return out[i].Source < out[j].Source
	})
	return out
}
