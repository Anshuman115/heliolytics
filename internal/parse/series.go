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
	inRange    func(int) bool
	row        func(at time.Time, value int, outOfRange bool) T
	at         func(T) time.Time
	flagged    func(T) bool
}

var hrvSpec = scalarSpec[health.HRVSample]{
	code: health.TypeHRV, stride: 6, valueAt: 5, timezoneAt: 4,
	inRange: func(value int) bool { return value > 0 && value <= health.MaxRMSSDMS },
	row: func(at time.Time, value int, outOfRange bool) health.HRVSample {
		return health.HRVSample{At: at, RMSSDMS: float64(value), OutOfRange: outOfRange}
	},
	at:      func(r health.HRVSample) time.Time { return r.At },
	flagged: func(r health.HRVSample) bool { return r.OutOfRange },
}

var respirationSpec = scalarSpec[health.RespSample]{
	code: health.TypeRespiration, stride: 8, valueAt: 5, timezoneAt: 4,
	inRange: func(value int) bool { return value >= health.MinBreathsPerMin && value <= health.MaxBreathsPerMin },
	row: func(at time.Time, value int, outOfRange bool) health.RespSample {
		return health.RespSample{At: at, BRMin: float64(value), OutOfRange: outOfRange}
	},
	at:      func(r health.RespSample) time.Time { return r.At },
	flagged: func(r health.RespSample) bool { return r.OutOfRange },
}

// parseStress decodes 0x13 as one byte per anchored minute. Values above 100,
// including the 0xff missing marker, are out of domain and kept flagged.
func parseStress(raw []byte, catalog Catalog, window Window) ([]health.StressSample, TypeResult, error) {
	records, err := minuteRecords(health.TypeStress, raw, findEntry(catalog, health.TypeStress), 1)
	if err != nil {
		return nil, TypeResult{}, err
	}
	set := newObservationSet[health.StressSample](len(records))
	for _, record := range records {
		value := raw[record.off]
		flagged := !window.contains(record.at) || value > health.MaxStress
		set.put(record.at, flagged, health.StressSample{At: record.at, Stress: int(value), OutOfRange: flagged})
	}
	out := set.sorted(func(r health.StressSample) time.Time { return r.At })
	return out, summarize(out, 0,
		func(r health.StressSample) time.Time { return r.At },
		func(r health.StressSample) bool { return r.OutOfRange }), nil
}

// parseScalarRecords decodes records that carry their own UTC epoch, a signed
// quarter-hour timezone byte and one numeric value byte. The timezone is read
// but neither applied to the epoch nor used to refuse a record. A record out of
// window or out of range is kept flagged.
func parseScalarRecords[T any](spec scalarSpec[T], raw []byte, window Window) ([]T, TypeResult, error) {
	offsets, err := fixedRecords(spec.code, raw, spec.stride)
	if err != nil {
		return nil, TypeResult{}, err
	}
	set := newObservationSet[T](len(offsets))
	for _, off := range offsets {
		epoch := int64(binary.LittleEndian.Uint32(raw[off:]))
		value := raw[off+spec.valueAt]
		at := epochUTC(epoch)
		flagged := !window.contains(at) || !spec.inRange(int(value))
		set.put(at, flagged, spec.row(at, int(value), flagged))
	}
	out := set.sorted(spec.at)
	return out, summarize(out, 0, spec.at, spec.flagged), nil
}
