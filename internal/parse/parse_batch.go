package parse

import (
	"errors"
	"fmt"
	"sort"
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
	Probe               []probeEntry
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

// keepsMinute is the per-minute rule. A blank minute and anything before the
// floor are dropped; a minute ahead of the parse clock is still kept. The
// types that carry no parser yet share this rule through it.
func keepsMinute(at time.Time, blank bool) bool {
	return !blank && !at.Before(keptFloor())
}

func ParseBlobs(catalog Catalog, blobs map[string][]byte, window Window) (ParsedBatch, error) {
	if err := window.validate(); err != nil {
		return ParsedBatch{}, err
	}
	if err := catalog.validatePages(blobs); err != nil {
		return ParsedBatch{}, err
	}
	out := ParsedBatch{Types: make(map[string]TypeResult, len(blobs))}
	var paiDevice, paiChannel []health.PAIRecord
	dailyHRDecoder := func(code string, maxBPM int16, dest *[]health.DailyHRSample) func([]byte) error {
		return func(raw []byte) error {
			rows, result, err := parseDailyHR(code, raw, catalog, window, maxBPM)
			if err != nil {
				return err
			}
			*dest = rows
			out.Types[code] = result
			return nil
		}
	}
	type decoder struct {
		code   string
		decode func(raw []byte) error
	}
	decoders := []decoder{
		{health.TypeActivity, func(raw []byte) error {
			minutes, hr, steps, result, err := parseActivity(raw, catalog, window)
			if err != nil {
				return err
			}
			out.Observations.HeartRate = append(out.Observations.HeartRate, hr...)
			out.Observations.Steps = steps
			out.Observations.ActivityMinutes = minutes
			out.Types[health.TypeActivity] = result
			return nil
		}},
		{health.TypeWorkout, func(raw []byte) error {
			workouts, result, err := parseWorkoutSummaries(raw, window)
			if err != nil {
				return err
			}
			out.Observations.Workouts = workouts
			out.Types[health.TypeWorkout] = result
			return nil
		}},
		{health.TypeWorkoutDetail, func(raw []byte) error {
			blocks, err := workoutDetailPages(raw, findEntry(catalog, health.TypeWorkoutDetail))
			if err != nil {
				return err
			}
			out.Types[health.TypeWorkoutDetail] = attachWorkoutDetails(out.Observations.Workouts, blocks)
			return nil
		}},
		{health.TypePAI, func(raw []byte) error {
			records, result, err := parsePAI(raw, window)
			if err != nil {
				return err
			}
			paiDevice = records
			out.Types[health.TypePAI] = result
			return nil
		}},
		{health.TypePAIChannel, func(raw []byte) error {
			records, result, err := parsePAIChannel(raw, window)
			if err != nil {
				return err
			}
			paiChannel = records
			out.Types[health.TypePAIChannel] = result
			return nil
		}},
		{health.TypeStress, func(raw []byte) error {
			stress, result, err := parseStress(raw, catalog, window)
			if err != nil {
				return err
			}
			out.Observations.Stress = stress
			out.Types[health.TypeStress] = result
			return nil
		}},
		{health.TypeStressSpot, func(raw []byte) error {
			stress, result, err := parseScalarRecords(stressSpotSpec, raw, window)
			if err != nil {
				return err
			}
			out.Observations.Stress = append(out.Observations.Stress, stress...)
			out.Types[health.TypeStressSpot] = result
			return nil
		}},
		{health.TypeSpO2, func(raw []byte) error {
			spo2, result, err := parseSpO2(raw, catalog, window)
			if err != nil {
				return err
			}
			out.Observations.SpO2 = spo2
			out.Types[health.TypeSpO2] = result
			return nil
		}},
		{health.TypeSpO2Sleep, func(raw []byte) error {
			result, err := parseSpO2Sleep(raw, catalog)
			if err != nil {
				return err
			}
			out.Types[health.TypeSpO2Sleep] = result
			return nil
		}},
		{health.TypeTemperature, func(raw []byte) error {
			temperature, result, err := parseTemperature(raw, catalog, window)
			if err != nil {
				return err
			}
			out.Observations.Temperature = temperature
			out.Types[health.TypeTemperature] = result
			return nil
		}},
		{health.TypeRespiration, func(raw []byte) error {
			respiration, result, err := parseScalarRecords(respirationSpec, raw, window)
			if err != nil {
				return err
			}
			out.Observations.Resp = respiration
			out.Types[health.TypeRespiration] = result
			return nil
		}},
		{health.TypeRecoveryHR, func(raw []byte) error {
			blocks, result, err := parseRecoveryHR(raw, window)
			if err != nil {
				return err
			}
			out.Observations.RecoveryHR = blocks
			out.Types[health.TypeRecoveryHR] = result
			return nil
		}},
		{health.TypeSleep, func(raw []byte) error {
			sleep, result, err := parseSleep(raw, window)
			if err != nil {
				return err
			}
			out.Observations.Sleep = sleep
			out.Types[health.TypeSleep] = result
			return nil
		}},
		{health.TypeProbe, func(raw []byte) error {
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
			out.Probe = entries
			out.Types[health.TypeProbe] = result
			return nil
		}},
		{health.TypeHRV, func(raw []byte) error {
			hrv, result, err := parseScalarRecords(hrvSpec, raw, window)
			if err != nil {
				return err
			}
			out.Observations.HRV = hrv
			out.Types[health.TypeHRV] = result
			return nil
		}},
		{health.TypeHRBlocks, func(raw []byte) error {
			hr, result, err := parseHRBlocks(raw, catalog, window)
			if err != nil {
				return err
			}
			out.Observations.HeartRate = append(out.Observations.HeartRate, hr...)
			out.Types[health.TypeHRBlocks] = result
			return nil
		}},
		{health.TypeDailyRestingHR, dailyHRDecoder(health.TypeDailyRestingHR, health.MaxDailyRestingBPM, &out.Observations.DailyRestingHR)},
		{health.TypeDailyMaxHR, dailyHRDecoder(health.TypeDailyMaxHR, health.MaxDailyPeakBPM, &out.Observations.DailyMaxHR)},
	}
	for _, source := range [...]string{health.TypeHRManual, health.TypeHRFlatOlder, health.TypeHRFlat} {
		decoders = append(decoders, decoder{source, func(raw []byte) error {
			hr, result, err := parseHRFlat(source, raw, catalog, window)
			if err != nil {
				return err
			}
			out.Observations.HeartRate = append(out.Observations.HeartRate, hr...)
			out.Types[source] = result
			return nil
		}})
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
	if len(out.Observations.HeartRate) > 1 {
		sort.SliceStable(out.Observations.HeartRate, func(i, j int) bool {
			a, b := out.Observations.HeartRate[i], out.Observations.HeartRate[j]
			if !a.At.Equal(b.At) {
				return a.At.Before(b.At)
			}
			if a.Source != b.Source {
				return a.Source < b.Source
			}
			return !a.OutOfRange && b.OutOfRange
		})
	}
	out.Observations.PAIRecords = mergePAIRecords(paiChannel, paiDevice)
	out.Observations.PAI = paiScores(out.Observations.PAIRecords)
	for code, result := range out.Types {
		result.Warnings = sortWarnings(result.Warnings)
		out.Types[code] = result
	}
	return out, nil
}

// typeFailure turns a decoder error into the result of that one type. A
// structural failure rejects the type and leaves no rows for it. A version the
// parser does not know is a sound but unsupported layout, so the type stays raw.
// Any other error, such as an invalid catalog, fails the whole request and is
// returned.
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
	sort.SliceStable(w, func(i, j int) bool {
		if w[i].Code != w[j].Code {
			return w[i].Code < w[j].Code
		}
		return w[i].ByteOffset < w[j].ByteOffset
	})
	return w
}
