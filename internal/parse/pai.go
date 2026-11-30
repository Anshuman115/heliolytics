package parse

import (
	"encoding/binary"
	"math"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	paiStride     = 102
	paiMarker     = 0x05
	paiEpochAt    = 1
	paiTimezoneAt = 5
	paiScoreAt    = 59
)

// parsePAI decodes 102-byte records that start with the 0x05 marker. The score
// is the float32 total at marker+59, never a byte read from the exponent.
func parsePAI(raw []byte, window Window) ([]health.PAIScore, TypeResult, error) {
	offsets, trailing, err := fixedRecords(health.TypePAI, raw, paiStride)
	if err != nil {
		return nil, TypeResult{}, err
	}
	byDay := make(map[int64]health.PAIScore, len(offsets))
	dropped := 0
	for _, off := range offsets {
		if raw[off] != paiMarker {
			return nil, TypeResult{}, newError(ErrCodeInvalidFraming, health.TypePAI, off,
				"record does not start with the 0x05 marker")
		}
		if raw[off+paiTimezoneAt] != istTimezoneQuarter {
			return nil, TypeResult{}, timezoneError(health.TypePAI, off+paiTimezoneAt, raw[off+paiTimezoneAt])
		}
		epoch := int64(binary.LittleEndian.Uint32(raw[off+paiEpochAt:]))
		score, ok := paiScore(raw[off : off+paiStride])
		at := epochUTC(epoch)
		if !ok || !window.contains(at) {
			dropped++
			continue
		}
		row := health.PAIScore{SampledAt: at, DayKey: health.DayOf(at), Score: score}
		dayKey := row.DayKey.Unix()
		previous, exists := byDay[dayKey]
		if !exists || !row.SampledAt.Before(previous.SampledAt) {
			byDay[dayKey] = row
		}
	}
	out := sortedValues(byDay, func(a, b health.PAIScore) bool {
		if !a.DayKey.Equal(b.DayKey) {
			return a.DayKey.Before(b.DayKey)
		}
		return a.SampledAt.Before(b.SampledAt)
	})
	through := latest(out, func(r health.PAIScore) time.Time { return r.SampledAt })
	return out, newResult(len(raw), trailing, len(out), dropped, through), nil
}

func paiScore(record []byte) (int, bool) {
	value := math.Float32frombits(binary.LittleEndian.Uint32(record[paiScoreAt:]))
	total := float64(value)
	if math.IsNaN(total) || math.IsInf(total, 0) || total < 0 || total > health.MaxPAIScore {
		return 0, false
	}
	return int(math.Round(total)), true
}
