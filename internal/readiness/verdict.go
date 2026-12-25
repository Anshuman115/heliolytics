package readiness

const (
	VerdictPush  = "Push"
	VerdictTrain = "Train"
	VerdictEasy  = "Easy"
	VerdictRest  = "Rest"

	// VerdictPushFrom, VerdictTrainFrom and VerdictEasyFrom are the lowest
	// scores of the Push, Train and Easy verdicts.
	VerdictPushFrom  = 88
	VerdictTrainFrom = 75
	VerdictEasyFrom  = 60
)

// Verdict names the training verdict of a readiness score.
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
