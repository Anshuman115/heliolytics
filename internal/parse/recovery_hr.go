package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const recoveryHRHeaderSize = 8

// parseRecoveryHR decodes 0x46 blocks: a u32 workout track id, a u32 bpm count
// and that many bpm bytes. A block carries no per-sample time.
func parseRecoveryHR(raw []byte, window Window) ([]health.RecoveryHRBlock, TypeResult, error) {
	set := newObservationSet[health.RecoveryHRBlock](0)
	pos := 0
	for pos < len(raw) {
		if len(raw)-pos < recoveryHRHeaderSize {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeRecoveryHR, pos,
				"incomplete %d-byte block header", recoveryHRHeaderSize)
		}
		track := int64(binary.LittleEndian.Uint32(raw[pos:]))
		count := int(binary.LittleEndian.Uint32(raw[pos+4:]))
		available := len(raw) - pos - recoveryHRHeaderSize
		if count > available {
			return nil, TypeResult{}, newError(ErrCodeCountOverflow, health.TypeRecoveryHR, pos,
				"declared %d bpm bytes exceed %d payload bytes", count, available)
		}
		at := epochUTC(track)
		flagged := !window.contains(at)
		set.put(at, flagged, health.RecoveryHRBlock{
			TrackID: at, Count: count, BPM: raw[pos+recoveryHRHeaderSize : pos+recoveryHRHeaderSize+count],
			OutOfRange: flagged,
		})
		pos += recoveryHRHeaderSize + count
	}
	out := set.sorted(func(r health.RecoveryHRBlock) time.Time { return r.TrackID })
	return out, summarize(out, 0,
		func(r health.RecoveryHRBlock) time.Time { return r.TrackID },
		func(r health.RecoveryHRBlock) bool { return r.OutOfRange }), nil
}
