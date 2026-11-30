package parse

import (
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type scalarSpec[T any] struct {
	code       string
	stride     int
	valueAt    int
	timezoneAt int
	accept     func(int) bool
	row        func(at time.Time, value int) T
	at         func(T) time.Time
}

var hrvSpec = scalarSpec[health.HRVSample]{
	code: health.TypeHRV, stride: 6, valueAt: 5, timezoneAt: 4,
	accept: func(value int) bool { return value > 0 && value <= health.MaxRMSSDMS },
	row: func(at time.Time, value int) health.HRVSample {
		return health.HRVSample{At: at, RMSSDMS: float64(value)}
	},
	at: func(r health.HRVSample) time.Time { return r.At },
}

var respirationSpec = scalarSpec[health.RespSample]{
	code: health.TypeRespiration, stride: 8, valueAt: 5, timezoneAt: 4,
	accept: func(value int) bool { return value >= health.MinBreathsPerMin && value <= health.MaxBreathsPerMin },
	row: func(at time.Time, value int) health.RespSample {
		return health.RespSample{At: at, BRMin: float64(value)}
	},
	at: func(r health.RespSample) time.Time { return r.At },
}

// parseStress decodes 0x13 as one byte per anchored minute. Values above 100,
// including the 0xff missing marker, are out of domain.
func parseStress(raw []byte, catalog Catalog, window Window) ([]health.StressSample, TypeResult, error) {
	records, trailing, err := minuteRecords(health.TypeStress, raw, findEntry(catalog, health.TypeStress), 1)
	if err != nil {
		return nil, TypeResult{}, err
	}
	byTime := make(map[int64]health.StressSample, len(records))
	dropped := 0
	for _, record := range records {
		value := raw[record.off]
		if !window.contains(record.at) || value > health.MaxStress {
			dropped++
			continue
		}
		byTime[record.at.Unix()] = health.StressSample{At: record.at, Stress: int(value)}
	}
	out := sortedValues(byTime, func(a, b health.StressSample) bool { return a.At.Before(b.At) })
	through := latest(out, func(r health.StressSample) time.Time { return r.At })
	return out, newResult(len(raw), trailing, len(out), dropped, through), nil
}

// parseScalarRecords decodes records that carry their own UTC epoch, a device
// timezone byte that must be IST and one numeric value byte.
func parseScalarRecords[T any](spec scalarSpec[T], raw []byte, window Window) ([]T, TypeResult, error) {
	offsets, trailing, err := fixedRecords(spec.code, raw, spec.stride)
	if err != nil {
		return nil, TypeResult{}, err
	}
	byTime := make(map[int64]T, len(offsets))
	dropped := 0
	for _, off := range offsets {
		if raw[off+spec.timezoneAt] != istTimezoneQuarter {
			return nil, TypeResult{}, timezoneError(spec.code, off+spec.timezoneAt, raw[off+spec.timezoneAt])
		}
		epoch := int64(binary.LittleEndian.Uint32(raw[off:]))
		value := raw[off+spec.valueAt]
		at := epochUTC(epoch)
		if !window.contains(at) || !spec.accept(int(value)) {
			dropped++
			continue
		}
		byTime[at.Unix()] = spec.row(at, int(value))
	}
	out := sortedValues(byTime, func(a, b T) bool { return spec.at(a).Before(spec.at(b)) })
	return out, newResult(len(raw), trailing, len(out), dropped, latest(out, spec.at)), nil
}
