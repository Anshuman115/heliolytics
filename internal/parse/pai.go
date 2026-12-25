package parse

import (
	"encoding/binary"
	"math"
	"slices"
	"sort"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const warningUnknownPAIVersion = "unknown_pai_version"

// paiSizes is the record length by version byte. Every version starts with
// version u8 and time u32.
var paiSizes = [...]int{1: 69, 2: 97, 3: 97, 4: 99, 5: 102}

const (
	paiEpochAt = 1
	paiTotalAt = 59
	paiMaxHRAt = 65
)

// parsePAI decodes the 0x0D part, which is a walk of versioned records.
func parsePAI(raw []byte, window Window) ([]health.PAIRecord, TypeResult, error) {
	records, unknownAt, err := decodePAIRecords(health.TypePAI, raw, 0, window)
	if err != nil {
		return nil, TypeResult{}, err
	}
	return records, paiResult(records, unknownAt), nil
}

// decodePAIRecords walks records from start. At a version it does not know it
// stops and returns the offset; it never scans for another record. A truncated
// record of a known version fails the whole part.
func decodePAIRecords(code string, raw []byte, start int, window Window) ([]health.PAIRecord, int, error) {
	var records []health.PAIRecord
	for off := start; off < len(raw); {
		version := int(raw[off])
		if version < 1 || version >= len(paiSizes) {
			return records, off, nil
		}
		size := paiSizes[version]
		if len(raw)-off < size {
			return nil, -1, newError(ErrCodeInvalidFraming, code, off,
				"v%d PAI record needs %d bytes, %d remain", version, size, len(raw)-off)
		}
		records = append(records, decodePAIRecord(code, raw[off:off+size], window))
		off += size
	}
	return records, -1, nil
}

func decodePAIRecord(code string, b []byte, window Window) health.PAIRecord {
	r := health.PAIRecord{
		SampledAt: epochUTC(int64(binary.LittleEndian.Uint32(b[paiEpochAt:]))),
		TotalPAI:  math.Float32frombits(binary.LittleEndian.Uint32(b[paiTotalAt:])),
		MaxHR:     binary.LittleEndian.Uint16(b[paiMaxHRAt:]),
		Sources:   []string{code},
	}
	r.OutOfRange = !window.contains(r.SampledAt) || !paiTotalEligible(r.TotalPAI)
	return r
}

func paiTotalEligible(total float32) bool {
	v := float64(total)
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= health.MaxPAIScore
}

func paiResult(records []health.PAIRecord, unknownAt int) TypeResult {
	result := summarize(records, 0, func(r health.PAIRecord) bool { return r.OutOfRange })
	if unknownAt < 0 {
		return result
	}
	result.Status = StatusPartial
	if len(records) == 0 {
		result.Status = StatusRawOnly
	}
	result.Warnings = []Warning{{Code: warningUnknownPAIVersion, ByteOffset: unknownAt}}
	return result
}

// mergePAIRecords combines the parts of one upload. Copies at one time merge
// their sources; a flagged copy never meets an eligible one. Within a time the
// later of the parts listed last wins, so callers pass the channel before 0x0D.
func mergePAIRecords(parts ...[]health.PAIRecord) []health.PAIRecord {
	type key struct {
		at      int64
		flagged bool
	}
	merged := map[key]health.PAIRecord{}
	for _, part := range parts {
		for _, r := range part {
			k := key{r.SampledAt.Unix(), r.OutOfRange}
			if prior, ok := merged[k]; ok {
				r.Sources = unionSources(prior.Sources, r.Sources)
			}
			merged[k] = r
		}
	}
	out := make([]health.PAIRecord, 0, len(merged))
	for _, r := range merged {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].SampledAt.Equal(out[j].SampledAt) {
			return out[i].SampledAt.Before(out[j].SampledAt)
		}
		return !out[i].OutOfRange && out[j].OutOfRange
	})
	return out
}

func unionSources(a, b []string) []string {
	out := slices.Concat(a, b)
	slices.Sort(out)
	return slices.Compact(out)
}

// paiScores derives one score per IST day from the eligible records: the
// latest record of the day, rounded total.
func paiScores(records []health.PAIRecord) []health.PAIScore {
	byDay := map[int64]health.PAIScore{}
	for _, r := range records {
		if r.OutOfRange {
			continue
		}
		day := health.DayOf(r.SampledAt)
		if prior, ok := byDay[day.Unix()]; ok && prior.SampledAt.After(r.SampledAt) {
			continue
		}
		byDay[day.Unix()] = health.PAIScore{
			DayKey: day, SampledAt: r.SampledAt,
			Score: int(math.Round(float64(r.TotalPAI))), Sources: r.Sources,
		}
	}
	return sortedValues(byDay, func(a, b health.PAIScore) bool { return a.DayKey.Before(b.DayKey) })
}
