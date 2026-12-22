package rollup

import "github.com/Anshuman115/heliolytics/internal/health"

func activityCounts(rows []health.ActivityRow) (workouts, autos int, calories *int) {
	total := 0
	reported := false
	for _, r := range rows {
		if r.Kind == health.KindAuto {
			autos++
			continue
		}
		workouts++
		if r.Calories == nil {
			continue
		}
		total += *r.Calories
		reported = true
	}
	if reported {
		calories = new(total)
	}
	return workouts, autos, calories
}
