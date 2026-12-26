package parse

import (
	"encoding/binary"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	sleepRecordSize     = 594
	sleepFlagsOff       = 8
	sleepHeaderStartOff = 0x0a
	sleepHeaderEndOff   = 0x0c
	sleepScoreOff       = 0x16
	sleepMainCountOff   = 0x54
	sleepMainStageOff   = 0x56
	sleepMainStageMax   = 51
	sleepTotalsOff      = 0x24a
	sleepMaxSpan        = 20 * time.Hour
)

func parseSleep(raw []byte, window Window) ([]health.SleepRow, TypeResult, error) {
	offsets, err := fixedRecords(health.TypeSleep, raw, sleepRecordSize)
	if err != nil {
		return nil, TypeResult{}, err
	}
	groups := make(map[int64][]health.SleepRow)
	var days []int64
	dropped := 0
	for _, off := range offsets {
		rows, recordDropped := parseSleepRecord(raw[off:off+sleepRecordSize], window)
		dropped += recordDropped
		if len(rows) == 0 {
			continue
		}
		key := health.DayOf(rows[0].DayKey).UnixNano()
		if prev, ok := groups[key]; ok {
			dropped += len(prev)
		} else {
			days = append(days, key)
		}
		groups[key] = rows
	}
	var out []health.SleepRow
	for _, key := range days {
		out = append(out, groups[key]...)
	}
	slices.SortStableFunc(out, func(a, b health.SleepRow) int {
		if c := a.StartedAt.Compare(b.StartedAt); c != 0 {
			return c
		}
		if a.IsNap != b.IsNap {
			if a.IsNap {
				return 1
			}
			return -1
		}
		return a.EndedAt.Compare(b.EndedAt)
	})
	return out, newResult(len(out), dropped), nil
}

func parseSleepRecord(record []byte, window Window) ([]health.SleepRow, int) {
	belong := int64(binary.LittleEndian.Uint32(record[4:]))
	if !anchorPlausible(belong) {
		return nil, 1
	}
	dayKey := health.DayOf(epochUTC(belong).Add(2 * time.Hour))
	base := dayKey.Unix() - 86400
	var out []health.SleepRow
	dropped := 0
	if record[sleepFlagsOff] == 1 && record[sleepFlagsOff+1] == 1 {
		if row, ok := mainSleepRow(record, base, dayKey, window); ok {
			out = append(out, row)
		} else {
			dropped++
		}
	}
	naps, napDropped := napSleepRows(record, base, dayKey, window)
	dropped += napDropped
	var stageless []health.SleepRow
	for _, nap := range naps {
		if nap.StagesUnmeasured() {
			stageless = append(stageless, nap)
		} else {
			out = append(out, nap)
		}
	}
	// Overlapping rows fail the whole upload, so a nap with no stages gives way.
	for _, nap := range stageless {
		if slices.ContainsFunc(out, func(row health.SleepRow) bool {
			return nap.StartedAt.Before(row.EndedAt) && row.StartedAt.Before(nap.EndedAt)
		}) {
			dropped++
			continue
		}
		out = append(out, nap)
	}
	return out, dropped
}

func mainSleepRow(record []byte, base int64, dayKey time.Time, window Window) (health.SleepRow, bool) {
	startMinute := int(binary.LittleEndian.Uint16(record[sleepHeaderStartOff:]))
	endMinute := int(binary.LittleEndian.Uint16(record[sleepHeaderEndOff:]))
	if endMinute <= startMinute {
		return health.SleepRow{}, false
	}
	count := int(record[sleepMainCountOff])
	remin := int(binary.LittleEndian.Uint16(record[sleepTotalsOff:]))
	light := int(binary.LittleEndian.Uint16(record[sleepTotalsOff+2:]))
	deep := int(binary.LittleEndian.Uint16(record[sleepTotalsOff+4:]))
	wake := int(binary.LittleEndian.Uint16(record[sleepTotalsOff+6:]))
	if count == 0 && remin == 0 && light == 0 && deep == 0 && wake == 0 {
		return health.SleepRow{}, false
	}
	start := epochUTC(base + int64(startMinute)*60)
	end := epochUTC(base + int64(endMinute)*60)
	if end.Sub(start) > sleepMaxSpan || !window.containsInterval(start, end) {
		return health.SleepRow{}, false
	}
	stages, omitted := mainStages(record, base, count, start, end)
	return health.SleepRow{
		StartedAt: start, EndedAt: end, DayKey: dayKey,
		Score:     sleepScore(record),
		TotalMins: remin + light + deep,
		DeepMins:  deep, RemMins: remin, LightMins: light, WakeMins: wake,
		Stages:          stages,
		StagesTruncated: sleepTruncated(count, stages, start, end, remin, light, deep, wake, omitted),
	}, true
}

func mainStages(record []byte, base int64, count int, sessionStart, sessionEnd time.Time) ([]health.SleepStagePoint, bool) {
	limit := count
	if limit > sleepMainStageMax {
		limit = sleepMainStageMax
	}
	omitted := count > sleepMainStageMax
	var stages []health.SleepStagePoint
	var lastEnd time.Time
	for i := range limit {
		off := sleepMainStageOff + 5*i
		start := int(binary.LittleEndian.Uint16(record[off:]))
		end := int(binary.LittleEndian.Uint16(record[off+2:]))
		stageType := int(record[off+4])
		if start == 0 && end == 0 {
			break
		}
		if !knownSleepStage(stageType) || end < start {
			omitted = true
			continue
		}
		stageStart := epochUTC(base + int64(start)*60)
		stageEnd := epochUTC(base + int64(end+1)*60)
		if stageStart.Before(sessionStart) || stageEnd.After(sessionEnd) ||
			(!lastEnd.IsZero() && stageStart.Before(lastEnd)) {
			omitted = true
			continue
		}
		stages = append(stages, health.SleepStagePoint{Start: stageStart, End: stageEnd, Type: stageType})
		lastEnd = stageEnd
	}
	if len(stages) != count {
		omitted = true
	}
	return stages, omitted
}

func sleepTruncated(count int, stages []health.SleepStagePoint, start, end time.Time, remin, light, deep, wake int, omitted bool) bool {
	if count >= sleepMainStageMax-1 || omitted {
		return true
	}
	if len(stages) == 0 {
		return false
	}
	if !stages[0].Start.Equal(start) || !stages[len(stages)-1].End.Equal(end) {
		return true
	}
	return stageMinutes(stages, 4) != light || stageMinutes(stages, 5) != deep ||
		stageMinutes(stages, 8) != remin || stageMinutes(stages, 7) != wake
}

func sleepScore(record []byte) *int {
	value := int(record[sleepScoreOff])
	if value == 0 || value > health.MaxSleepScore {
		return nil
	}
	return &value
}
