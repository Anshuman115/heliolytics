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
	byTime := make(map[int64]health.HeartRateSample)
	dropped := 0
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
			if !window.contains(at) || bpm < health.MinBPM || bpm > health.MaxBPM {
				dropped++
				continue
			}
			byTime[at.Unix()] = health.HeartRateSample{At: at, Source: health.TypeContinuousHR, BPM: int(bpm)}
		}
		pos += continuousHRHeaderSize + count
	}
	out := sortedValues(byTime, func(a, b health.HeartRateSample) bool { return a.At.Before(b.At) })
	through := latest(out, func(r health.HeartRateSample) time.Time { return r.At })
	return out, newResult(len(raw), 0, len(out), dropped, through), nil
}
