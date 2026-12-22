package health

import (
	"slices"
	"time"
)

// MergeIntervals returns the union of the intervals ordered by From. Empty and
// inverted intervals are dropped, and intervals that touch or overlap merge.
// The input is not changed.
func MergeIntervals(in []InstantInterval) []InstantInterval {
	sorted := slices.Clone(in)
	slices.SortFunc(sorted, func(a, b InstantInterval) int { return a.From.Compare(b.From) })
	out := make([]InstantInterval, 0, len(sorted))
	for _, s := range sorted {
		if !s.To.After(s.From) {
			continue
		}
		if n := len(out); n > 0 && !s.From.After(out[n-1].To) {
			if s.To.After(out[n-1].To) {
				out[n-1].To = s.To
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

type Pause struct {
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}

// PauseIntervals merges pauses, treating an open pause as running to endedAt.
func PauseIntervals(pauses []Pause, endedAt time.Time) []InstantInterval {
	raw := make([]InstantInterval, 0, len(pauses))
	for _, p := range pauses {
		end := endedAt
		if p.EndedAt != nil {
			end = *p.EndedAt
		}
		if end.After(p.StartedAt) {
			raw = append(raw, InstantInterval{From: p.StartedAt, To: end})
		}
	}
	return MergeIntervals(raw)
}

// PausedOverlap returns how much of [from, to] falls inside pauses.
func PausedOverlap(pauses []InstantInterval, from, to time.Time) time.Duration {
	var total time.Duration
	for _, p := range pauses {
		if !p.To.After(from) || !p.From.Before(to) {
			continue
		}
		start := Later(p.From, from)
		end := Earlier(p.To, to)
		if end.After(start) {
			total += end.Sub(start)
		}
	}
	return total
}

// ActiveDuration returns [from, to] minus paused time, never negative.
func ActiveDuration(pauses []InstantInterval, from, to time.Time) time.Duration {
	if !to.After(from) {
		return 0
	}
	active := to.Sub(from) - PausedOverlap(pauses, from, to)
	if active <= 0 {
		return 0
	}
	return active
}

func Later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func Earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
