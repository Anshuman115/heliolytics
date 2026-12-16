package health

import "slices"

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
