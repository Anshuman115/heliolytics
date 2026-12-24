package parse

import (
	"bytes"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const warningWorkoutStatOutOfRange = "workout_stat_out_of_range"

var workoutVersionMarker = []byte{0x0a, 0x03, 0x32, 0x2e}

// parseWorkoutSummaries splits 0x05 payloads on the version marker. Only a
// confirmed summary creates a workout; detail blocks never do.
func parseWorkoutSummaries(raw []byte, window Window, entry *catalogEntry) ([]health.ActivityRow, TypeResult, error) {
	starts := markerOffsets(raw, workoutVersionMarker)
	if len(starts) == 0 {
		return nil, TypeResult{}, newError(ErrCodeUnsupportedVersion, health.TypeWorkout, 0,
			"payload carries no supported workout version marker")
	}
	if starts[0] != 0 && !bytes.Equal(raw[:starts[0]], []byte{0, 0x80}) {
		return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeWorkout, 0, "invalid workout prefix")
	}
	byStart := make(map[int64]health.ActivityRow, len(starts))
	droppedRecords, droppedStats := 0, 0
	firstStatsOffset := -1
	for i, start := range starts {
		end := len(raw)
		if i+1 < len(starts) {
			end = starts[i+1]
			if bytes.HasSuffix(raw[start:end], []byte{0, 0x80}) {
				end -= 2
			}
		}
		summary, statsDropped, err := decodeWorkoutSummary(raw[start:end], start)
		if err != nil {
			return nil, TypeResult{}, err
		}
		if statsDropped > 0 {
			droppedStats += statsDropped
			if firstStatsOffset < 0 {
				firstStatsOffset = start
			}
		}
		if summary == nil {
			droppedRecords++
			continue
		}
		started, ok := summary.startTime(entry, start)
		if !ok {
			droppedRecords++
			continue
		}
		row, ok := summary.row(window, started)
		if !ok {
			droppedRecords++
			continue
		}
		byStart[row.StartedAt.UnixNano()] = row
	}
	out := sortedValues(byStart, func(a, b health.ActivityRow) bool { return a.StartedAt.Before(b.StartedAt) })
	through := latest(out, func(r health.ActivityRow) time.Time { return r.EndedAt })
	result := newResult(len(out), droppedRecords+droppedStats, through)
	if droppedStats > 0 {
		result.Warnings = append(result.Warnings, Warning{
			Code: warningWorkoutStatOutOfRange, ByteOffset: firstStatsOffset, Count: droppedStats,
		})
	}
	return out, result, nil
}

func markerOffsets(raw, marker []byte) []int {
	var out []int
	for offset := 0; offset+len(marker) <= len(raw); {
		found := bytes.Index(raw[offset:], marker)
		if found < 0 {
			break
		}
		out = append(out, offset+found)
		offset += found + 1
	}
	return out
}

func (s *workoutSummary) startTime(entry *catalogEntry, offset int) (time.Time, bool) {
	if s.startedAt != nil {
		return epochUTC(*s.startedAt), true
	}
	return workoutAnchorTime(entry, offset)
}

func workoutAnchorTime(entry *catalogEntry, offset int) (time.Time, bool) {
	if entry == nil {
		return time.Time{}, false
	}
	if len(entry.RoundSegments) == 0 {
		return roundStartTime(entry.RoundStart)
	}
	var segment *roundSegment
	for i := range entry.RoundSegments {
		if entry.RoundSegments[i].ByteOffset <= offset {
			segment = &entry.RoundSegments[i]
		}
	}
	if segment == nil {
		return time.Time{}, false
	}
	if segment.HeaderTime != "" {
		at, err := time.Parse(time.RFC3339, segment.HeaderTime)
		if err != nil {
			return time.Time{}, false
		}
		return at.UTC(), true
	}
	raw := segment.RoundStart
	if raw == "" {
		raw = entry.RoundStart
	}
	return roundStartTime(raw)
}

func roundStartTime(raw string) (time.Time, bool) {
	sec, fraction, ok := parseRoundStart(raw)
	if !ok {
		return time.Time{}, false
	}
	if !fraction {
		return epochUTC(sec), true
	}
	at, err := time.ParseInLocation("2006-01-02T15:04:05.999999999", raw, health.IST)
	if err != nil {
		return time.Time{}, false
	}
	return at.UTC(), true
}

func (s *workoutSummary) row(window Window, started time.Time) (health.ActivityRow, bool) {
	if !anchorPlausible(started.Unix()) || s.durationSec <= 0 || s.durationSec > maxAnchorSec {
		return health.ActivityRow{}, false
	}
	start := started.UTC()
	stopped := start.Add(time.Duration(s.durationSec) * time.Second)
	// durationSec is active time; the total includes pauses.
	if total := s.totalDurationS; total != nil && int64(*total) > s.durationSec {
		if wall := start.Add(time.Duration(*total) * time.Second); wall.Unix() <= maxAnchorSec &&
			window.containsInterval(start, wall) {
			stopped = wall
		}
	}
	if stopped.Unix() > maxAnchorSec || !window.containsInterval(start, stopped) {
		return health.ActivityRow{}, false
	}
	return health.ActivityRow{
		StartedAt: start, EndedAt: stopped,
		SportType: s.sportType, SportName: health.SportName(s.sportType),
		Calories: s.calories, AvgHR: s.avgHR, MaxHR: s.maxHR, MinHR: s.minHR,
		Steps:             s.steps,
		TrackID:           s.trackID,
		SportSubtype:      s.sportSubtype,
		ExerciseDurationS: s.exerciseDurationS,
		TotalDurationS:    s.totalDurationS,
		AerobicTE:         s.aerobicTE,
		AnaerobicTE:       s.anaerobicTE,
		TrainingLoad:      s.trainingLoad,
		VO2MaxRaw:         s.vo2MaxRaw,
	}, true
}
