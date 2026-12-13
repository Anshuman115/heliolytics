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
func heartRateRows(records []health.ActivityMinute) ([]health.HeartRateSample, int) {
	set := newObservationSet[health.HeartRateSample](len(records))
	dropped := 0
	for _, record := range records {
		bpm := record.Raw[3]
		if record.Blank || bpm == 0 || bpm == hrMissing {
			dropped++
			continue
		}
		flagged := record.OutOfRange || bpm < health.MinBPM || bpm > health.MaxBPM
		set.put(record.At, flagged, health.HeartRateSample{
			At: record.At, Source: health.TypeActivity, BPM: int(bpm), OutOfRange: flagged,
		})
	}
	return set.sorted(func(r health.HeartRateSample) time.Time { return r.At }), dropped
}
