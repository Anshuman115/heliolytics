package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const recoveryHRHeaderSize = 8

type recoveryHRBlock struct {
	at         time.Time
	outOfRange bool
}

// parseRecoveryHR checks and counts 0x46 blocks: a u32 workout track id, a u32
// bpm count and that many bpm bytes. The bytes stay raw only.
func parseRecoveryHR(raw []byte, window Window) (TypeResult, error) {
	set := newObservationSet[recoveryHRBlock](0)
	pos := 0
	for pos < len(raw) {
		if len(raw)-pos < recoveryHRHeaderSize {
			return TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeRecoveryHR, pos,
				"incomplete %d-byte block header", recoveryHRHeaderSize)
		}
		count := int(binary.LittleEndian.Uint32(raw[pos+4:]))
		available := len(raw) - pos - recoveryHRHeaderSize
		if count > available {
			return TypeResult{}, newError(ErrCodeCountOverflow, health.TypeRecoveryHR, pos,
				"declared %d bpm bytes exceed %d payload bytes", count, available)
		}
		at := epochUTC(int64(binary.LittleEndian.Uint32(raw[pos:])))
		flagged := !window.contains(at)
		set.put(at, flagged, recoveryHRBlock{at: at, outOfRange: flagged})
		pos += recoveryHRHeaderSize + count
	}
	_, result := set.finish(0,
		func(b recoveryHRBlock) time.Time { return b.at },
		func(b recoveryHRBlock) bool { return b.outOfRange })
	return result, nil
}
