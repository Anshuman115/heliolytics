package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func parseDailyHR(code string, raw []byte, catalog Catalog, window Window, maxBPM int16) ([]health.DailyHRSample, TypeResult, error) {
	const stride = 6
	pageSlices, err := pages(code, raw, findEntry(catalog, code))
	if err != nil {
		return nil, TypeResult{}, err
	}
	set := newObservationSet[health.DailyHRSample](0)
	offset := 0
	for _, page := range pageSlices {
		if remainder := len(page) % stride; remainder != 0 {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, code, offset+len(page)-remainder, "incomplete %d-byte record", stride)
		}
		for record := page; len(record) != 0; record = record[stride:] {
			at := epochUTC(int64(binary.LittleEndian.Uint32(record)))
			bpm := int16(record[5])
			flagged := !window.contains(at) || bpm < health.MinDailyBPM || bpm > maxBPM
			set.put(at, flagged, health.DailyHRSample{At: at, TZQuarterHours: int16(int8(record[4])), BPM: bpm, OutOfRange: flagged})
		}
		offset += len(page)
	}
	at := func(row health.DailyHRSample) time.Time { return row.At }
	rows := set.sorted(at)
	return rows, summarize(rows, 0, at, func(row health.DailyHRSample) bool { return row.OutOfRange }), nil
}
