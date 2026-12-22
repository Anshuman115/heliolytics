package health

import "time"

// DailyHR is one resting-heart-rate observation for a calendar day.
type DailyHR struct {
	Day time.Time
	BPM float64
}

// RestingHRMedian returns the median eligible resting heart rate over
// [day-90, day), preferring daily_resting_hr observations and falling back to
// served resting_hr rows only when the window has none.
func RestingHRMedian(dailyResting, servedResting []DailyHR, day time.Time) *float64 {
	from := DayOf(day).AddDate(0, 0, -90)
	to := DayOf(day)
	values := medianValuesInWindow(dailyResting, from, to)
	if len(values) == 0 {
		values = medianValuesInWindow(servedResting, from, to)
	}
	if len(values) == 0 {
		return nil
	}
	return new(Median(values))
}

func medianValuesInWindow(rows []DailyHR, from, to time.Time) []float64 {
	values := make([]float64, 0, len(rows))
	for _, row := range rows {
		day := DayOf(row.Day)
		if !day.Before(from) && day.Before(to) {
			values = append(values, row.BPM)
		}
	}
	return values
}

// MaxHRForDay returns profile maxHr, else the age estimate 208 - 0.7 * age.
func MaxHRForDay(day time.Time, maxHR *int, birthDate *time.Time) *float64 {
	if maxHR != nil {
		return new(float64(*maxHR))
	}
	if birthDate != nil {
		if age := CompletedAge(day, *birthDate); age >= 0 {
			return new(208 - 0.7*float64(age))
		}
	}
	return nil
}
