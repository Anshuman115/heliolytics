package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func parseHRFlat(source string, raw []byte, catalog Catalog, window Window) ([]health.HeartRateSample, TypeResult, error) {
	entry := findEntry(catalog, source)
	pageSlices, err := pages(source, raw, entry)
	if err != nil {
		return nil, TypeResult{}, err
	}
	stride := 5
	minBPM, maxBPM := health.MinPerSecondBPM, health.MaxPerSecondBPM
	if source == health.TypeHRManual {
		stride = 6
		minBPM, maxBPM = health.MinBPM, health.MaxBPM
	}

	set := newObservationSet[health.HeartRateSample](len(raw) / stride)
	offset := 0
	for _, page := range pageSlices {
		if tail := len(page) % stride; tail != 0 {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, source, offset+len(page)-tail,
				"incomplete %d-byte heart rate record", stride)
		}
		for pos := 0; pos < len(page); pos += stride {
			at := epochUTC(int64(binary.LittleEndian.Uint32(page[pos:])))
			bpm := int(page[pos+stride-1])
			flagged := !window.contains(at) || bpm < minBPM || bpm > maxBPM
			row := health.HeartRateSample{At: at, Source: source, BPM: bpm, OutOfRange: flagged}
			if source == health.TypeHRManual {
				row.TZQuarterHours = int8(page[pos+4])
			}
			set.put(at, flagged, row)
		}
		offset += len(page)
	}
	out := set.sorted(func(r health.HeartRateSample) time.Time { return r.At })
	return out, summarize(out, 0,
		func(r health.HeartRateSample) time.Time { return r.At },
		func(r health.HeartRateSample) bool { return r.OutOfRange }), nil
}
