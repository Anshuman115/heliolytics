package notes

import "fmt"

const longWalkSec = 30 * 60

type Round struct {
	Number, PeakBPM int
}

// Activity is one served activity of the day.
type Activity struct {
	ID          string
	DurationSec int
	Sets        int
	Rounds      []Round
	MindBody    bool
	// DetectedWalk is a walk the server found without a recording.
	DetectedWalk bool
	// RunSplitSec is the time of each full kilometre of a run.
	RunSplitSec    []int
	StartHR, EndHR *int
}

// line picks the workout's line in the order the app picks its summary page.
func (a Activity) line() string {
	switch {
	case a.Sets > 0:
		return plural(a.Sets, "set") + " done"
	case len(a.Rounds) > 0:
		hardest := a.Rounds[0]
		for _, round := range a.Rounds[1:] {
			if round.PeakBPM > hardest.PeakBPM ||
				round.PeakBPM == hardest.PeakBPM && round.Number < hardest.Number {
				hardest = round
			}
		}
		return fmt.Sprintf("round %d hurt", hardest.Number)
	case a.MindBody:
		return a.settledLine()
	case len(a.RunSplitSec) >= 2:
		half := len(a.RunSplitSec) / 2
		change := splitMean(a.RunSplitSec[len(a.RunSplitSec)-half:]) - splitMean(a.RunSplitSec[:half])
		return climb(change, 5, "negative split", "even pace", "fast start")
	case a.DetectedWalk:
		return pick(a.DurationSec >= longWalkSec, "the long way home", "a quick walk")
	}
	return ""
}

func (a Activity) settledLine() string {
	switch {
	case a.StartHR == nil || a.EndHR == nil:
		return ""
	case *a.EndHR <= *a.StartHR-10:
		return "settled well"
	case *a.EndHR < *a.StartHR:
		return "easing down"
	}
	return "still busy"
}

func splitMean(seconds []int) float64 {
	sum := 0
	for _, sec := range seconds {
		sum += sec
	}
	return float64(sum) / float64(len(seconds))
}
