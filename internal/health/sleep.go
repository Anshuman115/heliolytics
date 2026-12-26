package health

import (
	"fmt"
	"strconv"
	"time"
)

const sleepIDDateLayout = "20060102"

// StagesUnmeasured reports a nap stored with the strap's total and no stages;
// its zero stage minutes are not measurements.
func (r SleepRow) StagesUnmeasured() bool {
	return r.IsNap && len(r.Stages) == 0
}

// SleepSessionID is derived from the strap row, never from edited bounds.
func SleepSessionID(row SleepRow, isNap bool) string {
	kind := "m"
	if isNap {
		kind = "n"
	}
	return fmt.Sprintf("s%s%s%d", DayOf(row.DayKey).Format(sleepIDDateLayout), kind, row.StartedAt.Unix())
}

// ParseSleepSessionID is the inverse of SleepSessionID; ok is false for any
// string outside the exact s + YYYYMMDD + m|n + unix-seconds shape.
func ParseSleepSessionID(id string) (day time.Time, isNap bool, start time.Time, ok bool) {
	if len(id) < 11 || id[0] != 's' {
		return time.Time{}, false, time.Time{}, false
	}
	dateText := id[1:9]
	switch id[9] {
	case 'm':
	case 'n':
		isNap = true
	default:
		return time.Time{}, false, time.Time{}, false
	}
	seconds := id[10:]
	for i := range len(seconds) {
		if seconds[i] < '0' || seconds[i] > '9' {
			return time.Time{}, false, time.Time{}, false
		}
	}
	unix, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		return time.Time{}, false, time.Time{}, false
	}
	parsed, err := time.ParseInLocation(sleepIDDateLayout, dateText, IST)
	if err != nil || parsed.Format(sleepIDDateLayout) != dateText {
		return time.Time{}, false, time.Time{}, false
	}
	return Day(parsed.Year(), parsed.Month(), parsed.Day()), isNap, time.Unix(unix, 0).UTC(), true
}

// LongerSleep reports whether a is the main sleep of its day over b.
func LongerSleep(a, b SleepRow) bool {
	return a.TotalMins > b.TotalMins || (a.TotalMins == b.TotalMins && a.StartedAt.Before(b.StartedAt))
}
