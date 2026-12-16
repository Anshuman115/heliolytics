// Package wear derives one IST day of wear segments from usable activity
// minutes: merged runs of one state, worn minutes and the partial flag.
package wear

import (
	"fmt"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// ThresholdMin is the ten-hour worn floor the frames use.
const ThresholdMin = 600

// State is the wear state of one minute.
type State string

const (
	StateWorn     State = "worn"
	StateCharging State = "charging"
	StateOff      State = "off"
)

// Segment is one run of a single state, as IST times of day with end
// exclusive and clipped to the day. A run ending at midnight ends at 24:00.
type Segment struct {
	Start string
	End   string
	State State
}

// Day is the derived wear screen of one IST day.
type Day struct {
	DayKey       string
	WornMin      *int
	Partial      bool
	ThresholdMin int
	Segments     []Segment
}

// MinuteState classifies one usable minute. Charging is the observed 0x76
// byte; every other off-wrist minute is off, and the rest are worn.
func MinuteState(m health.WearMinute) State {
	switch {
	case m.Raw == 0x76:
		return StateCharging
	case m.OffWrist:
		return StateOff
	default:
		return StateWorn
	}
}

// Compute derives the day from usable minutes. Minutes outside the requested
// IST day are ignored, a gap between minutes ends a run, and adjacent minutes
// of one state merge.
func Compute(day time.Time, minutes []health.WearMinute) Day {
	type run struct {
		start, end int
		state      State
	}
	var runs []run
	end := day.AddDate(0, 0, 1)
	worn := 0
	for _, minute := range minutes {
		at := minute.At.In(health.IST)
		if at.Before(day) || !at.Before(end) {
			continue
		}
		state := MinuteState(minute)
		if state == StateWorn {
			worn++
		}
		pos := int(at.Sub(day) / time.Minute)
		if n := len(runs); n > 0 && runs[n-1].state == state && runs[n-1].end == pos {
			runs[n-1].end = pos + 1
			continue
		}
		runs = append(runs, run{start: pos, end: pos + 1, state: state})
	}
	out := Day{
		DayKey:       day.Format(health.DateLayout),
		ThresholdMin: ThresholdMin,
		Segments:     make([]Segment, 0, len(runs)),
	}
	for _, r := range runs {
		out.Segments = append(out.Segments, Segment{Start: clock(r.start), End: clock(r.end), State: r.state})
	}
	if len(runs) > 0 {
		out.WornMin = &worn
	}
	out.Partial = out.WornMin == nil || *out.WornMin < ThresholdMin
	return out
}

// clock formats a minute position from IST midnight as HH:MM, from 00:00 to
// the exclusive day end 24:00.
func clock(minute int) string {
	return fmt.Sprintf("%02d:%02d", minute/60, minute%60)
}
