package rollup

import "github.com/Anshuman115/heliolytics/internal/health"

const (
	hrvSamplesPerNight  = 60
	respSamplesPerNight = 60
	spo2SamplesMinimum  = 3
)

func meanNightHRV(rows []health.HRVSample, w []span) *float64 {
	total := totalMinutes(w)
	if total == 0 || len(rows) < hrvSamplesPerNight {
		return nil
	}
	if float64(len(rows))*64 < 0.5*float64(total)*60 {
		return nil
	}
	var sum float64
	for _, r := range rows {
		sum += r.RMSSDMS
	}
	return new(sum / float64(len(rows)))
}

func meanNightResp(rows []health.RespSample) *float64 {
	if len(rows) < respSamplesPerNight {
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
