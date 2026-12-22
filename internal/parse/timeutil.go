package parse

import "time"

const (
	// keptFromSec is 2024-01-01T00:00:00Z, the earliest record time kept.
	keptFromSec = int64(1704067200)
	// futureGrace is how far past the parse clock a record may sit.
	futureGrace = 120 * time.Second

	minAnchorSec = int64(1577836800) // 2020-01-01T00:00:00Z
	maxAnchorSec = int64(4102444800) // 2100-01-01T00:00:00Z
)

func epochUTC(sec int64) time.Time {
	return time.Unix(sec, 0).UTC()
}

func anchorPlausible(sec int64) bool {
	return sec >= minAnchorSec && sec <= maxAnchorSec
}

// keptFloor is the earliest record time any type keeps.
func keptFloor() time.Time {
	return epochUTC(keptFromSec)
}
