package readiness

const (
	VerdictPush  = "Push"
	VerdictTrain = "Train"
	VerdictEasy  = "Easy"
	VerdictRest  = "Rest"

	// VerdictPushFrom, VerdictTrainFrom and VerdictEasyFrom are the lowest
	// scores of the Push, Train and Easy verdicts.
	VerdictPushFrom  = 80
	VerdictTrainFrom = 67
	VerdictEasyFrom  = 34
)

// Verdict names the training verdict for a scored readiness score.
func Verdict(score int) string {
	switch {
	case score >= VerdictPushFrom:
		return VerdictPush
	case score >= VerdictTrainFrom:
		return VerdictTrain
	case score >= VerdictEasyFrom:
		return VerdictEasy
	}
	return VerdictRest
}
