package readiness

const (
	BandLow  = "low"
	BandFair = "fair"
	BandGood = "good"

	// GoodFrom and FairFrom are the lowest scores of the good and fair bands.
	GoodFrom = 67
	FairFrom = 34
)

// Band names the display band of a readiness score.
func Band(score int) string {
	switch {
	case score >= GoodFrom:
		return BandGood
	case score >= FairFrom:
		return BandFair
	}
	return BandLow
}
