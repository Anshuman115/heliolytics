package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const continuousHRHeaderSize = 8

// parseContinuousHR decodes 0x46 counted frames: a u32 UTC epoch, a u32 sample
// count and that many one-second BPM bytes. A BPM byte run that happens to look
// like an epoch is still a sample, never a new header.
func parseContinuousHR(raw []byte, window Window) ([]health.HeartRateSample, TypeResult, error) {
	set := newObservationSet[health.HeartRateSample](0)
	pos := 0
	for pos < len(raw) {
		if len(raw)-pos < continuousHRHeaderSize {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeContinuousHR, pos,
				"incomplete %d-byte frame header", continuousHRHeaderSize)
		}
		epoch := int64(binary.LittleEndian.Uint32(raw[pos:]))
		count := int(binary.LittleEndian.Uint32(raw[pos+4:]))
		available := len(raw) - pos - continuousHRHeaderSize
		if count > available {
			return nil, TypeResult{}, newError(ErrCodeCountOverflow, health.TypeContinuousHR, pos,
				"declared %d samples exceed %d payload bytes", count, available)
		}
		start := epochUTC(epoch)
		for i := range count {
			at := start.Add(time.Duration(i) * time.Second)
			bpm := raw[pos+continuousHRHeaderSize+i]
			flagged := !window.contains(at) || bpm < health.MinBPM || bpm > health.MaxBPM
			set.put(at, flagged, health.HeartRateSample{
				At: at, Source: health.TypeContinuousHR, BPM: int(bpm), OutOfRange: flagged,
			})
		}
		pos += continuousHRHeaderSize + count
	}
	out := set.sorted(func(r health.HeartRateSample) time.Time { return r.At })
	return out, summarize(out, 0,
		func(r health.HeartRateSample) time.Time { return r.At },
		func(r health.HeartRateSample) bool { return r.OutOfRange }), nil
}
