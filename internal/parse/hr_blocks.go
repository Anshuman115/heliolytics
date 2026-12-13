package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const hrBlockHeaderSize = 6

// parseHRBlocks decodes 0x57 per-second heart-rate blocks inside each catalog
// page: a u32 start timestamp, a u16 sample count, and count bpm bytes (one per
// second, no timezone). Trailing 0xFF slots inside each counted block are
// trimmed as padding; interior 0xFF bytes and out-of-range values remain
// flagged. Blocks must not span catalog pages.
func parseHRBlocks(raw []byte, catalog Catalog, window Window) ([]health.HeartRateSample, TypeResult, error) {
	pageSlices, err := pages(health.TypeHRBlocks, raw, findEntry(catalog, health.TypeHRBlocks))
	if err != nil {
		return nil, TypeResult{}, err
	}
	set := newObservationSet[health.HeartRateSample](0)
	dropped := 0
	pageOffset := 0
	for _, page := range pageSlices {
		pos := 0
		for pos < len(page) {
			if len(page)-pos < hrBlockHeaderSize {
				return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeHRBlocks, pageOffset+pos,
					"incomplete %d-byte block header", hrBlockHeaderSize)
			}
			start := int64(binary.LittleEndian.Uint32(page[pos:]))
			count := int(binary.LittleEndian.Uint16(page[pos+4:]))
			available := len(page) - pos - hrBlockHeaderSize
			if count > available {
				return nil, TypeResult{}, newError(ErrCodeCountOverflow, health.TypeHRBlocks, pageOffset+pos,
					"declared %d bpm bytes exceed %d page bytes", count, available)
			}
			samples := page[pos+hrBlockHeaderSize : pos+hrBlockHeaderSize+count]
			validLen := len(samples)
			for validLen > 0 && samples[validLen-1] == hrMissing {
				validLen--
			}
			dropped += len(samples) - validLen
			for i := 0; i < validLen; i++ {
				at := epochUTC(start + int64(i))
				bpm := int(samples[i])
				flagged := !window.contains(at) || bpm < health.MinPerSecondBPM || bpm > health.MaxPerSecondBPM
				set.put(at, flagged, health.HeartRateSample{
					At:         at,
					Source:     health.TypeHRBlocks,
					BPM:        bpm,
					OutOfRange: flagged,
				})
			}
			pos += hrBlockHeaderSize + count
		}
		pageOffset += len(page)
	}
	out := set.sorted(func(r health.HeartRateSample) time.Time { return r.At })
	return out, summarize(out, dropped,
		func(r health.HeartRateSample) time.Time { return r.At },
		func(r health.HeartRateSample) bool { return r.OutOfRange }), nil
}
