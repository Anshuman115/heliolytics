package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const temperatureStride = 8

// parseTemperature decodes the signed int16 hundredths field at record+2 and
// keeps the raw precision. The surrounding padding bytes are not a wear flag.
func parseTemperature(raw []byte, catalog Catalog, window Window) ([]health.TemperatureSample, TypeResult, error) {
	records, trailing, err := minuteRecords(health.TypeTemperature, raw,
		findEntry(catalog, health.TypeTemperature), temperatureStride)
	if err != nil {
		return nil, TypeResult{}, err
	}
	byTime := make(map[int64]health.TemperatureSample, len(records))
	dropped := 0
	for _, record := range records {
		value := int16(binary.LittleEndian.Uint16(raw[record.off+2:]))
		if !window.contains(record.at) || value < 0 || value > health.MaxCentiC {
			dropped++
			continue
		}
		byTime[record.at.Unix()] = health.TemperatureSample{At: record.at, CentiC: int(value)}
	}
	out := sortedValues(byTime, func(a, b health.TemperatureSample) bool { return a.At.Before(b.At) })
	through := latest(out, func(r health.TemperatureSample) time.Time { return r.At })
	return out, newResult(len(raw), trailing, len(out), dropped, through), nil
}
