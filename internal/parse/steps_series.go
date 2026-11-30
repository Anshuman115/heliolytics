package parse

import "github.com/Anshuman115/heliolytics/internal/health"

const stepsMissing = 0xFF

// stepRows emits one row per 0x01 minute with a real step reading. The wire
// value 0xff means the strap recorded nothing; a known zero is a real row.
func stepRows(records []activityRecord, window Window) ([]health.StepSample, int) {
	byMinute := make(map[int64]health.StepSample, len(records))
	dropped := 0
	for _, record := range records {
		if !window.contains(record.at) || record.steps == stepsMissing {
			dropped++
			continue
		}
		byMinute[record.at.Unix()] = health.StepSample{At: record.at, Steps: int(record.steps)}
	}
	return sortedValues(byMinute, func(a, b health.StepSample) bool { return a.At.Before(b.At) }), dropped
}
