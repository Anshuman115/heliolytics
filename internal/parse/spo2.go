package parse

import (
	"bytes"
	"encoding/binary"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	spo2Stride        = 65
	spo2SleepStride   = 30
	spo2ModeAutomatic = 0x80
)

// spO2SleepPlaceholder is the payload every 0x26 record carries on this
// firmware: 100, duration 64, high 100s, low 99s and a fixed signal tail. It is
// a firmware constant, not an optical measurement.
var spO2SleepPlaceholder = []byte{
	0x64, 0x40,
	0x64, 0x64, 0x64, 0x64, 0x64, 0x64,
	0x63, 0x63, 0x63, 0x63, 0x63, 0x63,
	0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x40, 0x00,
	0x00, 0x00, 0x00, 0x00,
}

// parseSpO2 decodes 0x25 optical samples. The low seven bits are the value and
// bit seven records an automatic measurement.
func parseSpO2(raw []byte, catalog Catalog, window Window) ([]health.SpO2Sample, TypeResult, error) {
	entry := findEntry(catalog, health.TypeSpO2)
	pageSlices, err := pages(health.TypeSpO2, raw, entry)
	if err != nil {
		return nil, TypeResult{}, err
	}
	records, trailing, err := headeredRecords(health.TypeSpO2, pageSlices, entry, spo2Stride)
	if err != nil {
		return nil, TypeResult{}, err
	}
	byTime := make(map[int64]health.SpO2Sample, len(records))
	dropped := 0
	for _, record := range records {
		epoch := int64(binary.LittleEndian.Uint32(raw[record.off:]))
		at := epochUTC(epoch)
		rawValue := raw[record.off+4]
		pct := int(rawValue & 0x7f)
		mode := health.SpO2ModeManual
		if rawValue&spo2ModeAutomatic != 0 {
			mode = health.SpO2ModeAuto
		}
		beyondRound := record.nextRound != nil && at.After(*record.nextRound)
		if !window.contains(at) || beyondRound || pct < health.MinSpO2Pct || pct > health.MaxSpO2Pct {
			dropped++
			continue
		}
		byTime[at.Unix()] = health.SpO2Sample{At: at, Source: health.TypeSpO2, Mode: mode, Pct: pct}
	}
	out := sortedValues(byTime, func(a, b health.SpO2Sample) bool { return a.At.Before(b.At) })
	through := latest(out, func(r health.SpO2Sample) time.Time { return r.At })
	return out, newResult(len(raw), trailing, len(out), dropped, through), nil
}

// parseSpO2Sleep classifies 0x26 records. Every record stays raw: placeholders
// are firmware constants and unvalidated payloads have no confirmed meaning.
func parseSpO2Sleep(raw []byte, catalog Catalog) (TypeResult, error) {
	entry := findEntry(catalog, health.TypeSpO2Sleep)
	pageSlices, err := pages(health.TypeSpO2Sleep, raw, entry)
	if err != nil {
		return TypeResult{}, err
	}
	records, trailing, err := headeredRecords(health.TypeSpO2Sleep, pageSlices, entry, spo2SleepStride)
	if err != nil {
		return TypeResult{}, err
	}
	placeholders, unvalidated := 0, 0
	firstPlaceholder, firstUnvalidated := -1, -1
	for _, record := range records {
		payload := raw[record.off+4 : record.off+4+len(spO2SleepPlaceholder)]
		if bytes.Equal(payload, spO2SleepPlaceholder) {
			placeholders++
			if firstPlaceholder < 0 {
				firstPlaceholder = record.off
			}
			continue
		}
		unvalidated++
		if firstUnvalidated < 0 {
			firstUnvalidated = record.off
		}
	}
	result := TypeResult{
		Status:        StatusRawOnly,
		Dropped:       placeholders + unvalidated,
		TrailingBytes: trailing,
	}
	if placeholders > 0 {
		result.Warnings = append(result.Warnings, Warning{
			Code: "spo2_sleep_placeholder", ByteOffset: firstPlaceholder, Count: placeholders,
		})
	}
	if unvalidated > 0 {
		result.Warnings = append(result.Warnings, Warning{
			Code: "spo2_sleep_unvalidated", ByteOffset: firstUnvalidated, Count: unvalidated,
		})
	}
	return result, nil
}
