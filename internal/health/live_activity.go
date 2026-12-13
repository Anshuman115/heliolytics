package health

import "time"

// LiveActivitySnapshot is one live_activity probe entry: a running total of
// today's activity. Optional values are null when their flag bit is clear.
type LiveActivitySnapshot struct {
	EntryIndex   int
	ReceivedAt   time.Time
	Source       string
	Status       *int
	Flags        int
	Steps        int64
	Running      *int64
	Walking      *int64
	DistanceM    *int64
	CaloriesKcal *int64
	GaitRaw      []byte
	Raw          []byte
	// PartialPair marks a record with exactly one of the distance and
	// calories flag bits, whose later offsets are not established.
	PartialPair bool
}
