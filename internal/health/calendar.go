package health

import (
	"fmt"
	"time"
)

// IST is the single calendar zone for day keys. Asia/Kolkata is a fixed
// +05:30 zone with no daylight saving, so no tzdata is needed at runtime.
var IST = time.FixedZone("Asia/Kolkata", 19800)

const DateLayout = "2006-01-02"

func Day(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, IST)
}

func DayOf(t time.Time) time.Time {
	local := t.In(IST)
	return Day(local.Year(), local.Month(), local.Day())
}

func ParseDay(s string) (time.Time, error) {
	t, err := time.ParseInLocation(DateLayout, s, IST)
	if err != nil || t.Format(DateLayout) != s {
		return time.Time{}, fmt.Errorf("invalid date %q", s)
	}
	return t, nil
}

// CompletedAge returns whole completed years from birth to day in IST.
func CompletedAge(day, birth time.Time) int {
	day = DayOf(day)
	birth = DayOf(birth)
	age := day.Year() - birth.Year()
	anniversary := time.Date(day.Year(), birth.Month(), birth.Day(), 0, 0, 0, 0, IST)
	if day.Before(anniversary) {
		age--
	}
	return age
}
