package health

// RegularityState is one IST minute's state for the sleep regularity index.
type RegularityState uint8

const (
	RegularityUnknown RegularityState = iota
	RegularityAsleep
	RegularityAwake
)

const (
	RegularityMinNights   = 5
	RegularityRegularFrom = 70
	RegularityFairFrom    = 50

	RegularityRegular   = "regular"
	RegularityFair      = "fair"
	RegularityIrregular = "irregular"
)

// CircularMedianMinute returns the IST minute of day (0 to 1439) that minimises
// the summed circular distance to minutes. Ties pick the earliest minute.
func CircularMedianMinute(minutes []int) (int, bool) {
	if len(minutes) == 0 {
		return 0, false
	}
	best, bestSum := 0, -1
	for candidate := range MinutesPerDay {
		sum := 0
		for _, minute := range minutes {
			sum += circularMinuteDistance(candidate, minute)
		}
		if bestSum < 0 || sum < bestSum {
			best, bestSum = candidate, sum
		}
	}
	return best, true
}

func circularMinuteDistance(a, b int) int {
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	if diff > MinutesPerDay/2 {
		diff = MinutesPerDay - diff
	}
	return diff
}

// RegularityPairScore compares two days at the same IST minute. Unknown
// minutes are skipped, and no compared minute returns nil.
func RegularityPairScore(previous, current []RegularityState) *int {
	matches, compared := regularityPairCounts(previous, current)
	return regularityScore(matches, compared)
}

// RegularityIndex pools consecutive-day comparisons over ordered days.
func RegularityIndex(days [][]RegularityState) *int {
	matches, compared := 0, 0
	for i := 1; i < len(days); i++ {
		m, c := regularityPairCounts(days[i-1], days[i])
		matches += m
		compared += c
	}
	return regularityScore(matches, compared)
}

func regularityPairCounts(previous, current []RegularityState) (int, int) {
	matches, compared := 0, 0
	n := min(len(previous), len(current))
	for i := range n {
		prev, curr := previous[i], current[i]
		if prev == RegularityUnknown || curr == RegularityUnknown {
			continue
		}
		compared++
		if prev == curr {
			matches++
		}
	}
	return matches, compared
}

// regularityScore is round half up of max(0, 200*matches/compared - 100).
func regularityScore(matches, compared int) *int {
	if compared == 0 {
		return nil
	}
	raw := 200*matches - 100*compared
	if raw <= 0 {
		zero := 0
		return &zero
	}
	score := (raw + compared/2) / compared
	if score > 100 {
		score = 100
	}
	return &score
}

// RegularityBand maps an index to the app's band name.
func RegularityBand(index int) string {
	switch {
	case index >= RegularityRegularFrom:
		return RegularityRegular
	case index >= RegularityFairFrom:
		return RegularityFair
	default:
		return RegularityIrregular
	}
}
