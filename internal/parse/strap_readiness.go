package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	strapReadinessReply  = 0x09
	strapReadinessHeader = 3
	strapReadinessStride = 44
	strapReadinessOK     = 0
	strapScoreUnset      = 0xFF

	minStrapSleepHRVMs = 1
	maxStrapSleepHRVMs = 254
	maxStrapScore      = 100

	warningCountMismatch = "count_mismatch"
)

// parseStrapReadiness decodes one "09 status count" reply per catalog page,
// then 44-byte records when the status is 0. Within one IST day the greater
// strap update time wins, then the later record.
func parseStrapReadiness(raw []byte, catalog Catalog, window Window) ([]health.StrapReadiness, TypeResult, error) {
	set := newObservationSet[health.StrapReadiness](0)
	var warnings []Warning
	offset := 0
	for _, page := range pages(raw, findEntry(catalog, health.TypeStrapReadiness)) {
		if len(page) < strapReadinessHeader || page[0] != strapReadinessReply {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypeStrapReadiness, offset,
				"strap readiness reply does not start with a 09 status count header")
		}
		if page[1] == strapReadinessOK {
			records := page[strapReadinessHeader:]
			complete, err := frameSegment(health.TypeStrapReadiness, "reply", offset+len(page),
				len(records), strapReadinessStride)
			if err != nil {
				return nil, TypeResult{}, err
			}
			if complete != int(page[2]) {
				warnings = append(warnings, Warning{Code: warningCountMismatch, ByteOffset: offset, Count: 1})
			}
			for ; len(records) != 0; records = records[strapReadinessStride:] {
				putStrapReadiness(set, decodeStrapReadiness(records[:strapReadinessStride], window))
			}
		}
		offset += len(page)
	}
	rows, result := set.finish(0,
		func(row health.StrapReadiness) time.Time { return row.ScoredAt },
		func(row health.StrapReadiness) bool { return row.OutOfRange })
	result.Warnings = warnings
	return rows, result, nil
}

func putStrapReadiness(set observationSet[health.StrapReadiness], row health.StrapReadiness) {
	day := health.DayOf(row.ScoredAt)
	held := set.eligible
	if row.OutOfRange {
		held = set.flagged
	}
	if previous, ok := held[day.Unix()]; ok && previous.StrapUpdatedAt > row.StrapUpdatedAt {
		return
	}
	set.put(day, row.OutOfRange, row)
}

func decodeStrapReadiness(record []byte, window Window) health.StrapReadiness {
	row := health.StrapReadiness{
		ScoredAt:       epochUTC(int64(binary.LittleEndian.Uint32(record))),
		StrapUpdatedAt: binary.LittleEndian.Uint32(record[4:]),
		TZQuarterHours: int8(record[8]),
		Status:         record[9],
		SleepHRVMs:     record[10],
		SleepRHRBpm:    record[11],
		InsightID:      record[12],
		AlgorithmMajor: record[13],
		AlgorithmMinor: record[14],
		Score:          record[15],
		Physical:       strapSubScore(record[16]),
		Mental:         strapSubScore(record[17]),
		HRVScore:       strapSubScore(record[18]),
		SkinTempScore:  strapSubScore(record[19]),
		RestingHRScore: strapSubScore(record[20]),
		BreathingScore: strapSubScore(record[21]),
		Tail:           [22]byte(record[22:]),
	}
	row.OutOfRange = !window.contains(row.ScoredAt) ||
		row.SleepHRVMs < minStrapSleepHRVMs || row.SleepHRVMs > maxStrapSleepHRVMs ||
		row.SleepRHRBpm < health.MinBPM || row.SleepRHRBpm > health.MaxPerSecondBPM ||
		row.Score > maxStrapScore
	return row
}

func strapSubScore(value byte) *uint8 {
	if value == strapScoreUnset {
		return nil
	}
	return &value
}
