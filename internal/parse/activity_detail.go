package parse

import (
	"encoding/binary"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	activityDetailStride       = 12
	activityDetailBlankVersion = 0xFF
)

func parseActivityDetail(raw []byte, catalog Catalog) ([]health.ActivityDetailMinute, TypeResult, error) {
	records, err := minuteRecords(health.TypeActivityDetail, raw,
		findEntry(catalog, health.TypeActivityDetail), activityDetailStride)
	if err != nil {
		return nil, TypeResult{}, err
	}
	minutes := newObservationSet[health.ActivityDetailMinute](len(records))
	blanks := newObservationSet[health.ActivityDetailMinute](0)
	for _, record := range records {
		b := raw[record.off : record.off+activityDetailStride]
		row := health.ActivityDetailMinute{
			At:           record.at,
			Version:      int(b[0]),
			DistanceType: int(b[1]),
			Floors:       int(b[2]),
			Run:          int(b[3]),
			FatBurn:      int(b[4]),
			Stand:        int(b[5]),
			Walk:         int(b[6]),
			Sit:          int(b[7]),
			Steps:        int(b[8]),
			Calories:     int(b[9]),
			DistanceCm:   int(binary.LittleEndian.Uint16(b[10:])),
			Blank:        b[0] == activityDetailBlankVersion,
			OutOfRange:   !keepsMinute(record.at),
		}
		if row.Blank {
			blanks.put(row.At, true, row)
		} else {
			minutes.put(row.At, row.OutOfRange, row)
		}
	}
	at := func(r health.ActivityDetailMinute) time.Time { return r.At }
	rows := append(minutes.sorted(at), blanks.sorted(at)...)
	slices.SortStableFunc(rows, func(a, b health.ActivityDetailMinute) int { return a.At.Compare(b.At) })
	flagged := func(r health.ActivityDetailMinute) bool { return r.Blank || r.OutOfRange }
	return rows, summarize(rows, 0, at, flagged), nil
}
