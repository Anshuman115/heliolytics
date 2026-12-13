package parse

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const stepsMissing = 0xFF

// stepRows emits one row per 0x01 minute with a real step reading. A blank
// minute and the wire value 0xff (the strap recorded nothing) are dropped; a
// known zero is a real row. A minute before the kept floor, or above the served
// step domain, is retained flagged.
func stepRows(records []health.ActivityMinute) ([]health.StepSample, int) {
	set := newObservationSet[health.StepSample](len(records))
	dropped := 0
	for _, record := range records {
		steps := int(record.Raw[2])
		if record.Blank || steps == stepsMissing {
			dropped++
			continue
		}
		flagged := record.OutOfRange || steps > health.MaxStepsPerMinute
		set.put(record.At, flagged, health.StepSample{At: record.At, Steps: steps, OutOfRange: flagged})
	}
	return set.sorted(func(r health.StepSample) time.Time { return r.At }), dropped
}
