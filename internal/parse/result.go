package parse

import (
	"slices"
	"sort"
	"time"
)

const (
	statusAccepted = "accepted"
	StatusPartial  = "partial"
	StatusRejected = "rejected"
	StatusRawOnly  = "raw_only"
)

func newResult(rows, dropped int, through *time.Time) TypeResult {
	return TypeResult{
		Status:           statusAccepted,
		Rows:             rows,
		Dropped:          dropped,
		ProcessedThrough: through,
	}
}

// observationSet keeps eligible and flagged observations under separate
// time keys, so a flagged row never replaces an eligible one at the same
// instant. Within each key the later record wins.
type observationSet[T any] struct {
	eligible map[int64]T
	flagged  map[int64]T
}

func newObservationSet[T any](capacity int) observationSet[T] {
	return observationSet[T]{eligible: make(map[int64]T, capacity), flagged: map[int64]T{}}
}

func (s observationSet[T]) put(at time.Time, outOfRange bool, row T) {
	if outOfRange {
		s.flagged[at.Unix()] = row
		return
	}
	s.eligible[at.Unix()] = row
}

// sorted returns every retained row by time, eligible before flagged at a tie.
func (s observationSet[T]) sorted(at func(T) time.Time) []T {
	out := make([]T, 0, len(s.eligible)+len(s.flagged))
	for _, row := range s.eligible {
		out = append(out, row)
	}
	for _, row := range s.flagged {
		out = append(out, row)
	}
	slices.SortStableFunc(out, func(a, b T) int { return at(a).Compare(at(b)) })
	return out
}

// finish sorts the set and summarizes it in one step.
func (s observationSet[T]) finish(dropped int, at func(T) time.Time, outOfRange func(T) bool) ([]T, TypeResult) {
	rows := s.sorted(at)
	return rows, summarize(rows, dropped, at, outOfRange)
}

// tally counts eligible and flagged rows and the latest eligible time. A
// flagged row never advances ProcessedThrough.
func tally[T any](rows []T, at func(T) time.Time, outOfRange func(T) bool) (eligible, flagged int, through *time.Time) {
	for _, row := range rows {
		if outOfRange(row) {
			flagged++
			continue
		}
		eligible++
		through = maxTime(through, at(row))
	}
	return eligible, flagged, through
}

func summarize[T any](rows []T, dropped int, at func(T) time.Time, outOfRange func(T) bool) TypeResult {
	eligible, flagged, through := tally(rows, at, outOfRange)
	result := newResult(eligible, dropped, through)
	result.Flagged = flagged
	return result
}

func sortedValues[K comparable, V any](values map[K]V, less func(a, b V) bool) []V {
	out := make([]V, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	sort.Slice(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

func latest[V any](rows []V, at func(V) time.Time) *time.Time {
	var through *time.Time
	for _, row := range rows {
		through = maxTime(through, at(row))
	}
	return through
}

func maxTime(current *time.Time, candidate time.Time) *time.Time {
	if current == nil || candidate.After(*current) {
		value := candidate
		return &value
	}
	return current
}
