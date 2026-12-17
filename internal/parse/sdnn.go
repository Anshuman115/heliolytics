package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func parseSDNN(raw []byte, catalog Catalog, window Window) ([]health.SDNNSample, TypeResult, error) {
	const stride = 9
	set := newObservationSet[health.SDNNSample](0)
	offset := 0
	for _, page := range pages(raw, findEntry(catalog, health.TypeSDNN)) {
		if remainder := len(page) % stride; remainder != 0 {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeSDNN,
				offset+len(page)-remainder, "incomplete %d-byte record", stride)
		}
		for record := page; len(record) != 0; record = record[stride:] {
			at := epochUTC(int64(binary.LittleEndian.Uint32(record)))
			centi := int64(binary.LittleEndian.Uint32(record[5:]))
			flagged := !window.contains(at) || centi < health.MinSDNNCentiMS || centi > health.MaxSDNNCentiMS
			set.put(at, flagged, health.SDNNSample{
				At:             at,
				TZQuarterHours: int8(record[4]),
				SDNNCentiMS:    centi,
				OutOfRange:     flagged,
			})
		}
		offset += len(page)
	}
	at := func(row health.SDNNSample) time.Time { return row.At }
	rows, result := set.finish(0, at, func(row health.SDNNSample) bool { return row.OutOfRange })
	return rows, result, nil
}
