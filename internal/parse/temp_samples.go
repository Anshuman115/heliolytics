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
	records, err := minuteRecords(health.TypeTemperature, raw,
		findEntry(catalog, health.TypeTemperature), temperatureStride)
	if err != nil {
		return nil, TypeResult{}, err
	}
	set := newObservationSet[health.TemperatureSample](len(records))
	for _, record := range records {
		value := int16(binary.LittleEndian.Uint16(raw[record.off+2:]))
		flagged := !window.contains(record.at) || value < 0 || value > health.MaxCentiC
		set.put(record.at, flagged, health.TemperatureSample{At: record.at, CentiC: int(value), OutOfRange: flagged})
	}
	out := set.sorted(func(r health.TemperatureSample) time.Time { return r.At })
	return out, summarize(out, 0,
		func(r health.TemperatureSample) time.Time { return r.At },
		func(r health.TemperatureSample) bool { return r.OutOfRange }), nil
}
