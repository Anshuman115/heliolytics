package parse

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const activityStride = 8

// activityRecord is one decoded 0x01 minute. Steps and BPM keep their raw wire
// values so the emitters can tell a known zero from a missing reading.
type activityRecord struct {
	at    time.Time
	off   int
	steps byte
	bpm   byte
}

func activityRecords(raw []byte, catalog Catalog) ([]activityRecord, int, error) {
	minutes, trailing, err := minuteRecords(health.TypeActivity, raw, findEntry(catalog, health.TypeActivity), activityStride)
	if err != nil {
		return nil, 0, err
	}
	out := make([]activityRecord, len(minutes))
	for i, minute := range minutes {
		out[i] = activityRecord{
			at:    minute.at,
			off:   minute.off,
			steps: raw[minute.off+2],
			bpm:   raw[minute.off+3],
		}
	}
	return out, trailing, nil
}

func parseActivity(raw []byte, catalog Catalog, window Window) ([]health.HeartRateSample, []health.StepSample, TypeResult, error) {
	records, trailing, err := activityRecords(raw, catalog)
	if err != nil {
		return nil, nil, TypeResult{}, err
	}
	heartRate, heartRateDropped := heartRateRows(records, window)
	steps, stepsDropped := stepRows(records, window)
	through := latest(heartRate, func(r health.HeartRateSample) time.Time { return r.At })
	if stepsThrough := latest(steps, func(r health.StepSample) time.Time { return r.At }); stepsThrough != nil {
		through = maxTime(through, *stepsThrough)
	}
	result := newResult(len(raw), trailing, len(heartRate)+len(steps), heartRateDropped+stepsDropped, through)
	return heartRate, steps, result, nil
}
