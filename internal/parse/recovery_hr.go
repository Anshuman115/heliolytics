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

// walkRecoveryHR visits each 0x46 block: a u32 workout track id, a u32 bpm
// count and that many bpm bytes.
func walkRecoveryHR(raw []byte, visit func(track time.Time, bpm []byte)) error {
	pos := 0
	for pos < len(raw) {
		if len(raw)-pos < recoveryHRHeaderSize {
			return newError(ErrCodeInvalidFraming, health.TypeRecoveryHR, pos,
				"incomplete %d-byte block header", recoveryHRHeaderSize)
		}
		count := int(binary.LittleEndian.Uint32(raw[pos+4:]))
		available := len(raw) - pos - recoveryHRHeaderSize
		if count > available {
			return newError(ErrCodeCountOverflow, health.TypeRecoveryHR, pos,
				"declared %d bpm bytes exceed %d payload bytes", count, available)
		}
		data := pos + recoveryHRHeaderSize
		visit(epochUTC(int64(binary.LittleEndian.Uint32(raw[pos:]))), raw[data:data+count])
		pos = data + count
	}
	return nil
}

// RecoveryHR returns the bpm bytes of the last block of the workout that began
// at start. Broken bytes give none, as their upload rejected them.
func RecoveryHR(raw []byte, start time.Time) ([]byte, bool) {
	var found []byte
	ok := false
	if err := walkRecoveryHR(raw, func(track time.Time, bpm []byte) {
		if track.Equal(start) {
			found, ok = bpm, true
		}
	}); err != nil {
		return nil, false
	}
	return found, ok
}

// parseRecoveryHR checks and counts 0x46 blocks. The bytes stay raw only.
func parseRecoveryHR(raw []byte, window Window) (TypeResult, error) {
	set := newObservationSet[recoveryHRBlock](0)
	if err := walkRecoveryHR(raw, func(at time.Time, _ []byte) {
		flagged := !window.contains(at)
		set.put(at, flagged, recoveryHRBlock{at: at, outOfRange: flagged})
	}); err != nil {
		return TypeResult{}, err
	}
	_, result := set.finish(0,
		func(b recoveryHRBlock) time.Time { return b.at },
		func(b recoveryHRBlock) bool { return b.outOfRange })
	return result, nil
}
