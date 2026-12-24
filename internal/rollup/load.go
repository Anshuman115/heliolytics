package rollup

import (
	"math"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
)

const (
	// A day with less heart rate than this has no load.
	loadMinMinutes   = 720
	loadMinIntensity = 0.30
)

func maxHeartRate(age int) float64 { return 208 - 0.7*float64(age) }

func loadCoefficients(sex string) (a, b float64, ok bool) {
	switch sex {
	case "male":
		return 0.64, 1.92, true
	case "female":
		return 0.86, 1.67, true
	}
	return 0, 0, false
}

// TRIMP reads hr in time order and keeps the last sample of each minute.
func TRIMP(day time.Time, hr []health.HeartRateSample, hrRest *float64,
	birth *time.Time, sex string) *float64 {
	return trimp(day, hr, hrRest, birth, sex, loadMinMinutes)
}

func trimp(day time.Time, hr []health.HeartRateSample, hrRest *float64,
	birth *time.Time, sex string, minMinutes int) *float64 {
	if birth == nil || sex == "" || hrRest == nil || len(hr) < minMinutes {
		return nil
	}
	a, b, ok := loadCoefficients(sex)
	if !ok {
		return nil
	}
	reserve := maxHeartRate(health.CompletedAge(day, *birth)) - *hrRest
	if math.IsNaN(reserve) || math.IsInf(reserve, 0) || reserve <= 0 {
		return nil
	}

	total := 0.0
	minutes := 0
	for i, s := range hr {
		if i+1 < len(hr) && hr[i+1].At.Unix()/60 == s.At.Unix()/60 {
			continue
		}
		minutes++
		r := (float64(s.BPM) - *hrRest) / reserve
		if r < 0 {
			r = 0
		}
		if r > 1 {
			r = 1
		}
		if r < loadMinIntensity {
			continue
		}
		total += a * r * math.Exp(b*r)
	}
	if minutes < minMinutes {
		return nil
	}
	return new(total)
}

// Load returns TRIMP for hr on day using the resting-HR baseline history.
func Load(day time.Time, hr []health.HeartRateSample, birth *time.Time, sex string,
	resting map[int]float64, current *float64, p readiness.Params) *float64 {
	return TRIMP(day, hr, restingHRBaseline(resting, day, current, p), birth, sex)
}

// WorkoutLoad returns TRIMP for one workout's hr. A workout is shorter than a
// day, so any minute with heart rate counts.
func WorkoutLoad(day time.Time, hr []health.HeartRateSample, birth *time.Time, sex string,
	resting map[int]float64, current *float64, p readiness.Params) *float64 {
	return trimp(day, hr, restingHRBaseline(resting, day, current, p), birth, sex, 1)
}

func restingHRBaseline(history map[int]float64, day time.Time, current *float64,
	p readiness.Params) *float64 {
	all := make([]float64, 0, p.BaselineDays)
	recent := 0
	for i := 1; i <= p.BaselineDays; i++ {
		v, ok := history[readiness.DateKey(day.AddDate(0, 0, -i))]
		if !ok {
			continue
		}
		all = append(all, v)
		if i <= p.RecencyDays {
			recent++
		}
	}
	if len(all) >= p.MinBaseline && recent >= p.MinRecent {
		return new(health.Median(all))
	}
	if current == nil {
		return nil
	}
	return new(*current)
}
