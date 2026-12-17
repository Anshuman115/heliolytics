package parse

import (
	"encoding/binary"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	breathingRecordSize = 2896
	breathingHeaderSize = 16
	breathingSlotSize   = 12
	breathingSlots      = 240
)

type breathingEventKey struct {
	belong int64
	slot   uint8
}

func parseBreathing(raw []byte, catalog Catalog, window Window) ([]health.SleepOxygenNight, []health.SleepOxygenEvent, TypeResult, error) {
	set := newObservationSet[health.SleepOxygenNight](0)
	events := make(map[breathingEventKey]health.SleepOxygenEvent, breathingSlots)
	offset := 0
	for _, page := range pages(raw, findEntry(catalog, health.TypeBreathing)) {
		if remainder := len(page) % breathingRecordSize; remainder != 0 {
			return nil, nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeBreathing,
				offset+len(page)-remainder, "incomplete %d-byte record", breathingRecordSize)
		}
		for record := page; len(record) != 0; record = record[breathingRecordSize:] {
			belong := epochUTC(int64(binary.LittleEndian.Uint32(record[0:])))
			flagged := !window.contains(belong)
			set.put(belong, flagged, health.SleepOxygenNight{
				BelongTime:  belong,
				ValidTime:   binary.LittleEndian.Uint32(record[4:]),
				ODIRefined:  binary.LittleEndian.Uint32(record[8:]),
				ODIScore:    record[12],
				ODIDispCode: record[13],
				Version:     record[14],
				EventCount:  record[15],
				OutOfRange:  flagged,
			})
			for slot := range breathingSlots {
				at := breathingHeaderSize + slot*breathingSlotSize
				events[breathingEventKey{belong: belong.Unix(), slot: uint8(slot)}] = health.SleepOxygenEvent{
					BelongTime: belong,
					Slot:       uint8(slot),
					ODTime:     binary.LittleEndian.Uint32(record[at:]),
					ODValue:    int32(binary.LittleEndian.Uint32(record[at+4:])),
					ODDuration: int32(binary.LittleEndian.Uint32(record[at+8:])),
					OutOfRange: flagged,
				}
			}
		}
		offset += len(page)
	}
	at := func(row health.SleepOxygenNight) time.Time { return row.BelongTime }
	nights, result := set.finish(0, at, func(row health.SleepOxygenNight) bool { return row.OutOfRange })
	eventRows := make([]health.SleepOxygenEvent, 0, len(events))
	for _, event := range events {
		eventRows = append(eventRows, event)
	}
	slices.SortStableFunc(eventRows, func(a, b health.SleepOxygenEvent) int {
		if c := a.BelongTime.Compare(b.BelongTime); c != 0 {
			return c
		}
		return int(a.Slot) - int(b.Slot)
	})
	return nights, eventRows, result, nil
}
