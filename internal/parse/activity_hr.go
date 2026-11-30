package parse

import "github.com/Anshuman115/heliolytics/internal/health"

// heartRateRows emits one row per 0x01 minute that carries a BPM in the health
// domain. The wire values 0 and 0xff are missing readings and fall outside it.
func heartRateRows(records []activityRecord, window Window) ([]health.HeartRateSample, int) {
	byMinute := make(map[int64]health.HeartRateSample, len(records))
	dropped := 0
	for _, record := range records {
		if !window.contains(record.at) || record.bpm < health.MinBPM || record.bpm > health.MaxBPM {
			dropped++
			continue
		}
		byMinute[record.at.Unix()] = health.HeartRateSample{
			At: record.at, Source: health.TypeActivity, BPM: int(record.bpm),
		}
	}
	return sortedValues(byMinute, func(a, b health.HeartRateSample) bool { return a.At.Before(b.At) }), dropped
}
