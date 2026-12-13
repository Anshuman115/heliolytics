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
	blank bool
}

func activityRecords(raw []byte, catalog Catalog) ([]activityRecord, error) {
	minutes, err := minuteRecords(health.TypeActivity, raw, findEntry(catalog, health.TypeActivity), activityStride)
	if err != nil {
		return nil, err
	}
	out := make([]activityRecord, len(minutes))
	for i, minute := range minutes {
		out[i] = activityRecord{
			at:    minute.at,
			off:   minute.off,
			steps: raw[minute.off+2],
			bpm:   raw[minute.off+3],
			blank: blankActivityMinute(raw[minute.off : minute.off+activityStride]),
		}
	}
	return out, nil
}

// blankActivityMinute reports an unwritten minute: every byte is 0xff.
func blankActivityMinute(record []byte) bool {
	for _, value := range record {
		if value != 0xFF {
			return false
		}
	}
	return true
}

// cutAheadOfNow ends the payload at the first blank minute dated after the
// parse clock. A blank minute ahead of the clock means nothing real follows it.
func cutAheadOfNow(records []activityRecord, now time.Time) []activityRecord {
	for i, record := range records {
		if record.blank && record.at.After(now) {
			return records[:i]
		}
	}
	return records
}

func parseActivity(raw []byte, catalog Catalog, window Window) ([]health.HeartRateSample, []health.StepSample, TypeResult, error) {
	records, err := activityRecords(raw, catalog)
	if err != nil {
		return nil, nil, TypeResult{}, err
	}
	records = cutAheadOfNow(records, window.Now)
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
	return heartRate, steps, result, nil
}
