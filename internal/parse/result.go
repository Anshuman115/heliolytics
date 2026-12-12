package parse

import (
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
