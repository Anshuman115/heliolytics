package parse

import (
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	sleepFixtureWrite    = int64(1782144544) // 2026-06-22T16:09:04Z
	sleepFixtureMidnight = int64(1782066600) // 2026-06-22T00:00:00 IST
	sleepFixtureBase     = sleepFixtureMidnight - 86400
)

func sleepWindow() Window {
	return Window{Now: time.Date(2026, 6, 22, 17, 8, 11, 0, time.UTC)}
}

func sleepRecord(write, midnight int64, startMinute, endMinute int) []byte {
	record := make([]byte, sleepRecordSize)
	binary.LittleEndian.PutUint32(record[0:], uint32(write))
	binary.LittleEndian.PutUint32(record[4:], uint32(midnight))
	record[sleepFlagsOff], record[sleepFlagsOff+1] = 1, 1
	binary.LittleEndian.PutUint16(record[sleepHeaderStartOff:], uint16(startMinute))
	binary.LittleEndian.PutUint16(record[sleepHeaderEndOff:], uint16(endMinute))
	return record
}

func putSleepStage(record []byte, index, start, end, stageType int) {
	offset := sleepMainStageOff + 5*index
	binary.LittleEndian.PutUint16(record[offset:], uint16(start))
	binary.LittleEndian.PutUint16(record[offset+2:], uint16(end))
	record[offset+4] = byte(stageType)
}

func putSleepTotals(record []byte, remin, light, deep, wake int) {
	binary.LittleEndian.PutUint16(record[sleepTotalsOff:], uint16(remin))
	binary.LittleEndian.PutUint16(record[sleepTotalsOff+2:], uint16(light))
	binary.LittleEndian.PutUint16(record[sleepTotalsOff+4:], uint16(deep))
	binary.LittleEndian.PutUint16(record[sleepTotalsOff+6:], uint16(wake))
}

func putNap(record []byte, index, start, end, minutes int) {
	offset := sleepNapTableOff + 6*index
	binary.LittleEndian.PutUint16(record[offset:], uint16(start))
	binary.LittleEndian.PutUint16(record[offset+2:], uint16(end))
	binary.LittleEndian.PutUint16(record[offset+4:], uint16(minutes))
}

func putNapStage(record []byte, index, start, end, stageType int) {
	offset := sleepNapStageOff + 5*index
	binary.LittleEndian.PutUint16(record[offset:], uint16(start))
	binary.LittleEndian.PutUint16(record[offset+2:], uint16(end))
	record[offset+4] = byte(stageType)
}

func parseOneSleep(t *testing.T, record []byte) ([]health.SleepRow, TypeResult) {
	t.Helper()
	rows, result, err := parseSleep(record, sleepWindow())
	if err != nil {
		t.Fatalf("parse sleep: %v", err)
	}
	return rows, result
}

func TestSleepDayKeyComesFromMidnightField(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1520, 1530)
	record[sleepMainCountOff] = 1
	putSleepStage(record, 0, 1520, 1529, 4)
	putSleepTotals(record, 0, 10, 0, 0)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 {
		t.Fatalf("sleep rows = %d, want 1", len(rows))
	}
	want := time.Date(2026, 6, 21, 19, 50, 0, 0, time.UTC)
	if !rows[0].DayKey.Equal(health.Day(2026, time.June, 22)) || !rows[0].StartedAt.Equal(want) {
		t.Fatalf("row = day=%s start=%s, want day=2026-06-22 start=%s",
			rows[0].DayKey.Format(health.DateLayout), formatFixtureTime(rows[0].StartedAt), formatFixtureTime(want))
	}

	changed := sleepRecord(sleepFixtureWrite+3*86400, sleepFixtureMidnight, 1520, 1530)
	changed[sleepMainCountOff] = 1
	putSleepStage(changed, 0, 1520, 1529, 4)
	putSleepTotals(changed, 0, 10, 0, 0)
	again, _ := parseOneSleep(t, changed)
	if len(again) != 1 || !again[0].DayKey.Equal(rows[0].DayKey) ||
		!again[0].StartedAt.Equal(rows[0].StartedAt) || !again[0].EndedAt.Equal(rows[0].EndedAt) {
		t.Fatalf("changing the write epoch changed the row identity: before=%+v after=%+v", rows[0], again)
	}
}

func TestSleepStagesAreHalfOpen(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1672, 1673)
	record[sleepMainCountOff] = 1
	putSleepStage(record, 0, 1672, 1672, 7)
	putSleepTotals(record, 0, 0, 0, 1)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 || len(rows[0].Stages) != 1 {
		t.Fatalf("rows = %+v, want one row with one stage", rows)
	}
	stage := rows[0].Stages[0]
	if width := stage.End.Sub(stage.Start); width != time.Minute {
		t.Fatalf("single minute wake width = %v, want 1m", width)
	}
	wantStart := time.Date(2026, 6, 21, 22, 22, 0, 0, time.UTC)
	if !stage.Start.Equal(wantStart) || !stage.End.Equal(wantStart.Add(time.Minute)) {
		t.Fatalf("stage = %s..%s, want %s..%s",
			formatFixtureTime(stage.Start), formatFixtureTime(stage.End),
			formatFixtureTime(wantStart), formatFixtureTime(wantStart.Add(time.Minute)))
	}
}

func TestSleepMainWindowComesFromHeader(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1520, 1830)
	record[sleepMainCountOff] = 1
	putSleepStage(record, 0, 1520, 1536, 4)
	putSleepTotals(record, 0, 17, 0, 0)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 {
		t.Fatalf("sleep rows = %d, want 1", len(rows))
	}
	wantEnd := time.Date(2026, 6, 22, 1, 0, 0, 0, time.UTC)
	if !rows[0].EndedAt.Equal(wantEnd) {
		t.Fatalf("main end = %s, want the exclusive header end %s",
			formatFixtureTime(rows[0].EndedAt), formatFixtureTime(wantEnd))
	}
	if !rows[0].StagesTruncated {
		t.Fatal("a timeline shorter than the header must be flagged as truncated")
	}
}

func TestSleepPhantomMainRecordKeepsIndependentNap(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 0, 0)
	putNap(record, 0, 2646, 2719, 74)
	putNapStage(record, 0, 2646, 2658, 4)
	putNapStage(record, 1, 2659, 2668, 5)
	putNapStage(record, 2, 2669, 2705, 4)
	putNapStage(record, 3, 2706, 2710, 8)
	putNapStage(record, 4, 2711, 2719, 4)

	rows, result := parseOneSleep(t, record)
	if len(rows) != 1 || !rows[0].IsNap {
		t.Fatalf("rows = %+v, want only the nap", rows)
	}
	if result.Dropped != 1 {
		t.Errorf("dropped = %d, want the phantom main record", result.Dropped)
	}
	if rows[0].TotalMins != 74 || rows[0].LightMins != 59 || rows[0].DeepMins != 10 || rows[0].RemMins != 5 {
		t.Errorf("nap totals = %+v, want 74/59/10/5", rows[0])
	}
}

func TestNapTimelineStopsBeforeDeviceTotals(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 0, 0)
	record[sleepFlagsOff+1] = 0
	putNap(record, 0, 2646, 2719, 74)
	putNapStage(record, 0, 2646, 2658, 4)
	putNapStage(record, 1, 2659, 2668, 5)
	putNapStage(record, 2, 2669, 2705, 4)
	putNapStage(record, 3, 2706, 2710, 8)
	putNapStage(record, 4, 2711, 2719, 4)
	putSleepTotals(record, 84, 164, 59, 3)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 || !rows[0].IsNap {
		t.Fatalf("rows = %+v, want only the nap", rows)
	}
	if len(rows[0].Stages) != 5 || rows[0].StagesTruncated {
		t.Fatalf("nap stages = %d truncated = %t, want five complete stages",
			len(rows[0].Stages), rows[0].StagesTruncated)
	}
}

func TestSleepStageCapNeverReadsNapSlots(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1520, 1830)
	record[sleepMainCountOff] = 0xFF
	for i := range sleepMainStageMax {
		putSleepStage(record, i, 1520+i, 1520+i, 4)
	}
	putNapStage(record, 0, 2600, 2610, 5)
	putSleepTotals(record, 0, 51, 0, 0)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 {
		t.Fatalf("sleep rows = %d, want the main row only", len(rows))
	}
	if len(rows[0].Stages) != sleepMainStageMax {
		t.Fatalf("main stages = %d, want the %d slot cap", len(rows[0].Stages), sleepMainStageMax)
	}
	for _, stage := range rows[0].Stages {
		if stage.Type == 5 {
			t.Fatal("the main timeline read a nap slot")
		}
	}
	if !rows[0].StagesTruncated {
		t.Fatal("a stage count above the cap must be flagged as truncated")
	}
}

func TestSleepTruncatedTimelineKeepsDeviceTotals(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1520, 1540)
	record[sleepMainCountOff] = 2
	putSleepStage(record, 0, 1520, 1529, 4)
	putSleepStage(record, 1, 1530, 1539, 5)
	putSleepTotals(record, 0, 100, 0, 0)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 {
		t.Fatalf("sleep rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.LightMins != 100 || row.TotalMins != 100 {
		t.Fatalf("totals = light %d total %d, want the device summary 100/100", row.LightMins, row.TotalMins)
	}
	if !row.StagesTruncated {
		t.Fatal("disagreeing stage and device totals must be flagged")
	}
}

func TestNapInclusiveEndBecomesExclusive(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 0, 0)
	record[sleepFlagsOff+1] = 0
	putNap(record, 0, 2646, 2719, 74)
	putNapStage(record, 0, 2646, 2658, 4)
	putNapStage(record, 1, 2659, 2668, 5)
	putNapStage(record, 2, 2669, 2705, 4)
	putNapStage(record, 3, 2706, 2710, 8)
	putNapStage(record, 4, 2711, 2719, 4)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 {
		t.Fatalf("sleep rows = %d, want 1 nap", len(rows))
	}
	wantStart := time.Date(2026, 6, 22, 14, 36, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 6, 22, 15, 50, 0, 0, time.UTC)
	if !rows[0].StartedAt.Equal(wantStart) || !rows[0].EndedAt.Equal(wantEnd) {
		t.Fatalf("nap window = %s..%s, want %s..%s",
			formatFixtureTime(rows[0].StartedAt), formatFixtureTime(rows[0].EndedAt),
			formatFixtureTime(wantStart), formatFixtureTime(wantEnd))
	}
}

func TestSleepWriteDayRegression(t *testing.T) {
	midnight := time.Date(2026, 9, 24, 18, 30, 0, 0, time.UTC) // September 25 IST midnight
	write := time.Date(2026, 9, 25, 21, 39, 0, 0, time.UTC)    // September 26 03:09 IST
	window := Window{Now: time.Date(2026, 9, 25, 0, 33, 0, 0, time.UTC)}
	// Header minutes count from 24 hours before the midnight field, so a 01:29
	// IST start is 1440+89.
	record := sleepRecord(write.Unix(), midnight.Unix(), 1440+89, 1440+361)
	record[sleepMainCountOff] = 1
	putSleepStage(record, 0, 1440+89, 1440+360, 4)
	putSleepTotals(record, 0, 0, 272, 0)

	rows, _, err := parseSleep(record, window)
	if err != nil {
		t.Fatalf("parse sleep: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("sleep rows = %d, want 1", len(rows))
	}
	if got := rows[0].DayKey; !got.Equal(health.Day(2026, time.September, 25)) {
		t.Fatalf("day key = %s, want 2026-09-25", got.Format(health.DateLayout))
	}
	wantStart := time.Date(2026, 9, 24, 19, 59, 0, 0, time.UTC)
	if !rows[0].StartedAt.Equal(wantStart) {
		t.Fatalf("start = %s, want %s", formatFixtureTime(rows[0].StartedAt), formatFixtureTime(wantStart))
	}
}

func TestSleepRecordWithoutMidnightIsDropped(t *testing.T) {
	record := sleepRecord(sleepFixtureWrite, 0, 1520, 1530)
	record[sleepMainCountOff] = 1
	putSleepStage(record, 0, 1520, 1529, 4)
	putSleepTotals(record, 0, 10, 0, 0)

	rows, result := parseOneSleep(t, record)
	if len(rows) != 0 || result.Dropped != 1 {
		t.Fatalf("rows=%d dropped=%d, want the record dropped", len(rows), result.Dropped)
	}
}
func TestSleepDayAndMinuteFieldsUseBelongTimePlusTwoHours(t *testing.T) {
	cases := []struct {
		name    string
		belong  time.Time
		wantDay time.Time
	}{
		{"late evening belongs to next day", time.Date(2026, 6, 20, 23, 0, 0, 0, health.IST), health.Day(2026, time.June, 21)},
		{"evening belongs to same day", time.Date(2026, 6, 21, 20, 0, 0, 0, health.IST), health.Day(2026, time.June, 21)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := sleepRecord(sleepFixtureWrite, tc.belong.Unix(), 1440, 1500)
			record[sleepMainCountOff] = 1
			putSleepStage(record, 0, 1440, 1499, 4)
			putSleepTotals(record, 0, 60, 0, 0)

			rows, _ := parseOneSleep(t, record)
			if len(rows) != 1 {
				t.Fatalf("sleep rows = %d, want 1", len(rows))
			}
			row := rows[0]
			if !row.DayKey.Equal(tc.wantDay) || !row.StartedAt.Equal(tc.wantDay) ||
				!row.EndedAt.Equal(tc.wantDay.Add(time.Hour)) {
				t.Fatalf("row = day=%s start=%s end=%s, want day=%s start=%s end=%s",
					row.DayKey.Format(health.DateLayout), formatFixtureTime(row.StartedAt), formatFixtureTime(row.EndedAt),
					tc.wantDay.Format(health.DateLayout), formatFixtureTime(tc.wantDay),
					formatFixtureTime(tc.wantDay.Add(time.Hour)))
			}
		})
	}
}

func TestSleepNapMinuteFieldsUseSleepDayMidnight(t *testing.T) {
	belong := time.Date(2026, 6, 20, 23, 0, 0, 0, health.IST)
	record := sleepRecord(sleepFixtureWrite, belong.Unix(), 0, 0)
	record[sleepFlagsOff+1] = 0
	putNap(record, 0, 1440, 1499, 60)
	putNapStage(record, 0, 1440, 1499, 4)

	rows, _ := parseOneSleep(t, record)
	if len(rows) != 1 || !rows[0].IsNap {
		t.Fatalf("rows = %+v, want one nap", rows)
	}
	day := health.Day(2026, time.June, 21)
	if !rows[0].DayKey.Equal(day) || !rows[0].StartedAt.Equal(day) ||
		!rows[0].EndedAt.Equal(day.Add(time.Hour)) {
		t.Fatalf("nap = day=%s start=%s end=%s, want day=2026-06-21 start=%s end=%s",
			rows[0].DayKey.Format(health.DateLayout), formatFixtureTime(rows[0].StartedAt),
			formatFixtureTime(rows[0].EndedAt), formatFixtureTime(day),
			formatFixtureTime(day.Add(time.Hour)))
	}
}

func TestSleepIntervalTwentyHourBoundary(t *testing.T) {
	const (
		dayStart    = 1440
		twentyHours = 20 * 60
	)
	cases := []struct {
		name     string
		nap      bool
		start    int
		end      int
		wantRows int
	}{
		{"main exactly 20 hours served", false, dayStart, dayStart + twentyHours, 1},
		{"main 20 hours 1 minute not served", false, dayStart, dayStart + twentyHours + 1, 0},
		{"main zero interval not served", false, 1500, 1500, 0},
		{"main negative interval not served", false, 1500, 1499, 0},
		{"nap exactly 20 hours served", true, dayStart, dayStart + twentyHours - 1, 1},
		{"nap 20 hours 1 minute not served", true, dayStart, dayStart + twentyHours, 0},
		{"nap zero interval not served", true, 1500, 1499, 0},
		{"nap negative interval not served", true, 1500, 1498, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 0, 0)
			if tc.nap {
				record[sleepFlagsOff+1] = 0
				putNap(record, 0, tc.start, tc.end, tc.end-tc.start+1)
				putNapStage(record, 0, tc.start, tc.end, 4)
			} else {
				record[sleepMainCountOff] = 1
				putSleepStage(record, 0, tc.start, tc.end-1, 4)
				putSleepTotals(record, 0, twentyHours, 0, 0)
				binary.LittleEndian.PutUint16(record[sleepHeaderStartOff:], uint16(tc.start))
				binary.LittleEndian.PutUint16(record[sleepHeaderEndOff:], uint16(tc.end))
			}
			rows, _ := parseOneSleep(t, record)
			if len(rows) != tc.wantRows {
				t.Fatalf("rows = %d, want %d", len(rows), tc.wantRows)
			}
		})
	}
}

func TestSleepLastEligibleRecordWinsItsDayGroup(t *testing.T) {
	base := sleepFixtureBase
	first := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1500, 1560)
	first[sleepMainCountOff] = 1
	first[sleepScoreOff] = 70
	putSleepStage(first, 0, 1500, 1559, 4)
	putSleepTotals(first, 0, 60, 0, 0)
	putNap(first, 0, 1800, 1859, 60)
	putNapStage(first, 0, 1800, 1859, 4)

	second := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1600, 1660)
	second[sleepMainCountOff] = 1
	second[sleepScoreOff] = 80
	putSleepStage(second, 0, 1600, 1659, 4)
	putSleepTotals(second, 0, 60, 0, 0)

	rows, _ := parseOneSleep(t, append(append([]byte{}, first...), second...))
	if len(rows) != 1 || rows[0].IsNap {
		t.Fatalf("rows = %+v, want only the later main", rows)
	}
	if !rows[0].StartedAt.Equal(epochUTC(base + 1600*60)) {
		t.Fatalf("start = %s, want the later record", formatFixtureTime(rows[0].StartedAt))
	}
	if rows[0].Score == nil || *rows[0].Score != 80 {
		t.Fatalf("score = %v, want the later record's 80", rows[0].Score)
	}

	invalid := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 1500, 2701)
	invalid[sleepMainCountOff] = 1
	putSleepTotals(invalid, 0, 1200, 0, 0)
	kept, _ := parseOneSleep(t, append(append([]byte{}, first...), invalid...))
	if len(kept) != 2 || kept[0].IsNap || !kept[1].IsNap {
		t.Fatalf("rows after an ineligible record = %+v, want the earlier main and nap", kept)
	}

	napOnly := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 0, 0)
	napOnly[sleepFlagsOff+1] = 0
	putNap(napOnly, 0, 1900, 1959, 60)
	putNapStage(napOnly, 0, 1900, 1959, 4)
	won, _ := parseOneSleep(t, append(append([]byte{}, first...), napOnly...))
	if len(won) != 1 || !won[0].IsNap || !won[0].StartedAt.Equal(epochUTC(base+1900*60)) {
		t.Fatalf("rows after a nap-only record = %+v, want only the nap", won)
	}
}

func TestNapWithoutStages(t *testing.T) {
	const start, end = 2646, 2662
	base := health.DayOf(epochUTC(sleepFixtureMidnight)).Unix() - 86400
	wantStart, wantEnd := epochUTC(base+start*60), epochUTC(base+(end+1)*60)
	for _, tc := range []struct {
		name    string
		minutes int
		stage   [3]int
		main    bool
		rows    int
		dropped int
	}{
		{name: "unknown stage after the nap", minutes: 17, stage: [3]int{end + 1, end + 192, 0x80}, rows: 1},
		{name: "known stage running past the nap", minutes: 17, stage: [3]int{start, end + 60, 4}, rows: 1},
		{name: "no stage entry", minutes: 17, rows: 1},
		{name: "more minutes than the window", minutes: 18, dropped: 1},
		{name: "inside the main sleep", minutes: 17, main: true, rows: 1, dropped: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 0, 0)
			record[sleepFlagsOff+1] = 0
			if tc.main {
				record = sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, start-60, end+60)
				putSleepTotals(record, 0, 100, 0, 0)
			}
			putNap(record, 0, start, end, tc.minutes)
			if tc.stage != [3]int{} {
				putNapStage(record, 0, tc.stage[0], tc.stage[1], tc.stage[2])
			}
			rows, result := parseOneSleep(t, record)
			if len(rows) != tc.rows || result.Dropped != tc.dropped {
				t.Fatalf("rows = %+v dropped = %d, want %d rows and %d dropped",
					rows, result.Dropped, tc.rows, tc.dropped)
			}
			if tc.main || tc.rows == 0 {
				for _, row := range rows {
					if row.IsNap {
						t.Fatalf("rows = %+v, want no nap", rows)
					}
				}
				return
			}
			nap := rows[0]
			if !nap.IsNap || !nap.StartedAt.Equal(wantStart) || !nap.EndedAt.Equal(wantEnd) ||
				nap.TotalMins != 17 || len(nap.Stages) != 0 || !nap.StagesTruncated ||
				nap.DeepMins != 0 || nap.RemMins != 0 || nap.LightMins != 0 || nap.WakeMins != 0 {
				t.Fatalf("nap = %+v, want 17 minutes and no stages", nap)
			}
		})
	}
}

func TestNapWithoutStagesInsideTheNextDaysSleep(t *testing.T) {
	const start, end = 2646, 2662
	nap := sleepRecord(sleepFixtureWrite, sleepFixtureMidnight, 0, 0)
	nap[sleepFlagsOff+1] = 0
	putNap(nap, 0, start, end, 17)
	next := sleepRecord(sleepFixtureWrite+86400, sleepFixtureMidnight+86400, start-1440-60, end-1440+60)
	putSleepTotals(next, 0, 100, 0, 0)
	for name, raw := range map[string][]byte{
		"nap first": append(slices.Clone(nap), next...),
		"nap last":  append(slices.Clone(next), nap...),
	} {
		t.Run(name, func(t *testing.T) {
			rows, result := parseOneSleep(t, raw)
			if len(rows) != 1 || rows[0].IsNap || result.Dropped != 1 {
				t.Fatalf("rows = %+v dropped = %d, want only the main sleep", rows, result.Dropped)
			}
		})
	}
}
