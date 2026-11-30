package rollup

import "github.com/Anshuman115/heliolytics/internal/health"

func meanDayHeartRate(rows []health.HeartRateSample) *float64 {
	var sum float64
	n := 0
	for _, r := range rows {
		if r.Source != health.TypeActivity {
			continue
		}
		sum += float64(r.BPM)
		n++
	}
	if n == 0 {
		return nil
	}
	return new(sum / float64(n))
}
