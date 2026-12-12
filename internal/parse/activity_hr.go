package parse

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const hrMissing = 0xFF

// heartRateRows emits one row per 0x01 minute that carries a BPM reading. A
// blank minute and the wire values 0 and 0xff are missing readings and are
// dropped. A reading outside the health domain, or dated before the kept floor,
// is retained flagged.
func heartRateRows(records []activityRecord) ([]health.HeartRateSample, int) {
	set := newObservationSet[health.HeartRateSample](len(records))
	dropped := 0
	for _, record := range records {
		if record.blank || record.bpm == 0 || record.bpm == hrMissing {
			dropped++
			continue
		}
		flagged := !keepsMinute(record.at, false) || record.bpm < health.MinBPM || record.bpm > health.MaxBPM
		set.put(record.at, flagged, health.HeartRateSample{
			At: record.at, Source: health.TypeActivity, BPM: int(record.bpm), OutOfRange: flagged,
		})
	}
	return set.sorted(func(r health.HeartRateSample) time.Time { return r.At }), dropped
}
