package parse

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const activityStride = 8

// offWrist mirrors the activity_minutes.off_wrist generated column.
func offWrist(record [activityStride]byte) bool {
	return (record[0]&15) == 3 || (record[0]&15) == 6 || record[0] == 126
}

func activityRecords(raw []byte, catalog Catalog, now time.Time) ([]health.ActivityMinute, error) {
	minutes, err := minuteRecords(health.TypeActivity, raw, findEntry(catalog, health.TypeActivity), activityStride)
	if err != nil {
		return nil, err
	}
	out := make([]health.ActivityMinute, len(minutes))
	cut := false
	for i, minute := range minutes {
		record := [activityStride]byte(raw[minute.off : minute.off+activityStride])
		blank := record == [activityStride]byte{255, 255, 255, 255, 255, 255, 255, 255}
		cut = cut || (blank && minute.at.After(now))
		out[i] = health.ActivityMinute{
			At: minute.at, Raw: record, Blank: blank,
			OutOfRange: cut || !keepsMinute(minute.at, false),
			OffWrist:   offWrist(record),
		}
	}
	return out, nil
}

func parseActivity(raw []byte, catalog Catalog, window Window) ([]health.ActivityMinute, []health.HeartRateSample, []health.StepSample, TypeResult, error) {
	records, err := activityRecords(raw, catalog, window.Now)
	if err != nil {
		return nil, nil, nil, TypeResult{}, err
	}
	heartRate, heartRateDropped := heartRateRows(records)
	steps, stepsDropped := stepRows(records)
	hrEligible, hrFlagged, through := tally(heartRate,
		func(r health.HeartRateSample) time.Time { return r.At },
		func(r health.HeartRateSample) bool { return r.OutOfRange })
	stepEligible, stepFlagged, stepsThrough := tally(steps,
		func(r health.StepSample) time.Time { return r.At },
		func(r health.StepSample) bool { return r.OutOfRange })
	if stepsThrough != nil {
		through = maxTime(through, *stepsThrough)
	}
	result := newResult(hrEligible+stepEligible, heartRateDropped+stepsDropped, through)
	result.Flagged = hrFlagged + stepFlagged
	minutes := newObservationSet[health.ActivityMinute](len(records))
	blanks := newObservationSet[health.ActivityMinute](0)
	for _, record := range records {
		if record.Blank {
			blanks.put(record.At, true, record)
		} else {
			minutes.put(record.At, record.OutOfRange, record)
		}
	}
	at := func(r health.ActivityMinute) time.Time { return r.At }
	return append(minutes.sorted(at), blanks.sorted(at)...), heartRate, steps, result, nil
}
