package rollup

import "github.com/Anshuman115/heliolytics/internal/health"

const (
	// nightSamplesMinimum is the fewest HRV, respiration or temperature
	// samples a night needs to report a mean.
	nightSamplesMinimum = 60
	spo2SamplesMinimum  = 3
	// nightCoverageRatio is the share of the sleep window the samples must
	// cover. An HRV sample covers hrvSampleSeconds.
	nightCoverageRatio = 0.5
	hrvSampleSeconds   = 64
	secondsPerMinute   = 60
)

func meanNightHRV(rows []health.HRVSample, w []span) *float64 {
	total := totalMinutes(w)
	if total == 0 || len(rows) < nightSamplesMinimum {
		return nil
	}
	if float64(len(rows))*hrvSampleSeconds < nightCoverageRatio*float64(total)*secondsPerMinute {
		return nil
	}
	var sum float64
	for _, r := range rows {
		sum += r.RMSSDMS
	}
	return new(sum / float64(len(rows)))
}

func meanNightResp(rows []health.RespSample) *float64 {
	if len(rows) < nightSamplesMinimum {
		return nil
	}
	var sum float64
	for _, r := range rows {
		sum += r.BRMin
	}
	return new(sum / float64(len(rows)))
}

func spo2Summary(rows []health.SpO2Sample) (*float64, *int, int) {
	n := len(rows)
	if n == 0 {
		return nil, nil, 0
	}
	sum := 0
	minPct := rows[0].Pct
	for _, r := range rows {
		sum += r.Pct
		if r.Pct < minPct {
			minPct = r.Pct
		}
	}
	if n < spo2SamplesMinimum {
		return nil, nil, n
	}
	return new(float64(sum) / float64(n)), new(minPct), n
}
