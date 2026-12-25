package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const breathingRecordSize = 2896

func parseBreathing(raw []byte, catalog Catalog, window Window) ([]health.SleepOxygenNight, TypeResult, error) {
	set := newObservationSet[health.SleepOxygenNight](0)
	offset := 0
	for _, page := range pages(raw, findEntry(catalog, health.TypeBreathing)) {
		if remainder := len(page) % breathingRecordSize; remainder != 0 {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeBreathing,
				offset+len(page)-remainder, "incomplete %d-byte record", breathingRecordSize)
		}
		for record := page; len(record) != 0; record = record[breathingRecordSize:] {
			belong := epochUTC(int64(binary.LittleEndian.Uint32(record[0:])))
			flagged := !window.contains(belong)
			set.put(belong, flagged, health.SleepOxygenNight{
				BelongTime: belong,
				EventCount: record[15],
				OutOfRange: flagged,
			})
		}
		offset += len(page)
	}
	at := func(row health.SleepOxygenNight) time.Time { return row.BelongTime }
	nights, result := set.finish(0, at, func(row health.SleepOxygenNight) bool { return row.OutOfRange })
	return nights, result, nil
}
