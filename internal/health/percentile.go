package health

import (
	"math"
	"slices"
)

// BandMinNights is the fewest nights a percentile band is reported from.
const BandMinNights = 14

// PercentileBand returns the 25th and 75th percentiles of values. It uses linear
// interpolation at p*(n-1) over the sorted values. It returns nil edges with
// fewer than BandMinNights values. The input is not changed.
func PercentileBand(values []float64) (*float64, *float64) {
	return PercentileBandMin(values, BandMinNights)
}

// PercentileBandMin is PercentileBand with a caller-supplied minimum count.
func PercentileBandMin(values []float64, minimum int) (*float64, *float64) {
	if len(values) < minimum {
		return nil, nil
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	low := percentileOfSorted(sorted, 0.25)
	high := percentileOfSorted(sorted, 0.75)
	return &low, &high
}

func percentileOfSorted(sorted []float64, p float64) float64 {
	pos := p * float64(len(sorted)-1)
	lower := int(math.Floor(pos))
	upper := int(math.Ceil(pos))
	if lower == upper {
		return sorted[lower]
	}
	part := pos - float64(lower)
	return sorted[lower]*(1-part) + sorted[upper]*part
}
