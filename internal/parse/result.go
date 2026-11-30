package parse

import (
	"sort"
	"time"
)

func newResult(rawLen, trailing, rows, dropped int, through *time.Time) TypeResult {
	result := TypeResult{
		Status:           statusAccepted,
		Rows:             rows,
		Dropped:          dropped,
		TrailingBytes:    trailing,
		ProcessedThrough: through,
	}
	if trailing > 0 {
		result.Status = StatusPartial
		result.Warnings = []Warning{{Code: "trailing_fragment", ByteOffset: rawLen - trailing, Count: trailing}}
	}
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
