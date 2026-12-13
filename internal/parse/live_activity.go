package parse

import (
	"encoding/binary"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	errCodeLiveActivityMalformed   = "live_activity_malformed"
	warningLiveActivityPartialPair = "live_activity_partial_pair"
	liveActivityFlagRunning        = 1 << 0
	liveActivityFlagWalking        = 1 << 1
	liveActivityFlagDistance       = 1 << 2
	liveActivityFlagCalories       = 1 << 3
	liveActivityFlagGait           = 1 << 4
)

// parseLiveActivity decodes live_activity probe entries: a reply (04, status
// then record) or a push (07, record). Totals count from local midnight, so
// each row is a snapshot of the day. Empty and unrecognized markers stay
// raw-only; a recognized marker too short for its known fields rejects the
// probe type atomically. Gait bytes are kept raw, never inferred.
func parseLiveActivity(entries []probeEntry) ([]health.LiveActivitySnapshot, error) {
	var out []health.LiveActivitySnapshot
	for i, entry := range entries {
		if entry.Kind != "live_activity" {
			continue
		}
		raw := entry.Bytes
		if len(raw) == 0 {
			continue
		}
		malformed := func() error {
			err := newError(errCodeLiveActivityMalformed, health.TypeProbe, entry.offset,
				"probe entry %d is a truncated live_activity reply", i)
			err.entryIndex = new(i)
			return err
		}
		row := health.LiveActivitySnapshot{EntryIndex: i, ReceivedAt: entry.ReceivedAt, Raw: raw}
		var record []byte
		switch raw[0] {
		case 4:
			if len(raw) < 2 {
				return nil, malformed()
			}
			row.Source = "reply"
			row.Status = new(int(raw[1]))
			record = raw[2:]
		case 7:
			row.Source = "push"
			record = raw[1:]
		default:
			continue
		}
		if len(record) < 1 {
			return nil, malformed()
		}
		row.Flags = int(record[0])
		rest := record[1:]
		take := func() ([]byte, bool) {
			if len(rest) < 4 {
				return nil, false
			}
			field := rest[:4]
			rest = rest[4:]
			return field, true
		}
		steps, ok := take()
		if !ok {
			return nil, malformed()
		}
		row.Steps = int64(binary.LittleEndian.Uint32(steps))
		if row.Flags&liveActivityFlagRunning != 0 {
			field, ok := take()
			if !ok {
				return nil, malformed()
			}
			row.Running = new(int64(binary.LittleEndian.Uint32(field)))
		}
		if row.Flags&liveActivityFlagWalking != 0 {
			field, ok := take()
			if !ok {
				return nil, malformed()
			}
			row.Walking = new(int64(binary.LittleEndian.Uint32(field)))
		}
		hasDistance := row.Flags&liveActivityFlagDistance != 0
		hasCalories := row.Flags&liveActivityFlagCalories != 0
		if hasDistance && hasCalories {
			distance, ok := take()
			if !ok {
				return nil, malformed()
			}
			calories, ok := take()
			if !ok {
				return nil, malformed()
			}
			row.DistanceM = new(int64(binary.LittleEndian.Uint32(distance)))
			row.CaloriesKcal = new(int64(binary.LittleEndian.Uint32(calories)))
		} else if hasDistance || hasCalories {
			row.PartialPair = true
		}
		if row.Flags&liveActivityFlagGait != 0 && !row.PartialPair && len(rest) > 0 {
			row.GaitRaw = rest
		}
		out = append(out, row)
	}
	return out, nil
}
