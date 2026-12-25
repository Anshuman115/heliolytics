package parse

import (
	"encoding/binary"
	"math"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	warningDuplicateNamedField = "duplicate_named_field"
	warningUnexpectedWireType  = "unexpected_wire_type"
)

// workoutEffectNamedWires maps each named 0x3B field to its expected wire type.
var workoutEffectNamedWires = map[int]int{
	7:  protoWireFixed32,
	11: protoWireVarint,
	21: protoWireVarint,
	26: protoWireVarint,
}

// parseWorkoutEffects decodes one bare protobuf per catalog page. A named field
// takes its first expected-wire value.
func parseWorkoutEffects(raw []byte, catalog Catalog, window Window) ([]health.WorkoutEffect, TypeResult, error) {
	entry := findEntry(catalog, health.TypeWorkoutEffect)
	parts := pages(raw, entry)
	set := newObservationSet[health.WorkoutEffect](len(parts))
	var warnings []Warning
	pageOffset := 0
	for i, page := range parts {
		fields, err := readFields(page)
		if err != nil {
			return nil, TypeResult{}, newError(ErrCodeMalformedProtobuf, health.TypeWorkoutEffect,
				pageOffset, "%v", err)
		}
		row := health.WorkoutEffect{}
		seen := make(map[int]bool)
		unexpected, duplicate := 0, 0
		for _, field := range fields {
			expected, named := workoutEffectNamedWires[field.number]
			if !named {
				continue
			}
			if field.wire != expected {
				unexpected++
				continue
			}
			if seen[field.number] {
				duplicate++
				continue
			}
			seen[field.number] = true
			setWorkoutEffectField(&row, field)
		}
		at, ok, err := workoutEffectTime(row.EndTime, entry, i)
		if err != nil {
			return nil, TypeResult{}, err
		}
		if !ok {
			return nil, TypeResult{}, newError(ErrCodeMissingAnchor, health.TypeWorkoutEffect, pageOffset,
				"page has neither a positive end time nor a header time")
		}
		row.EffectTime = at
		row.OutOfRange = !window.contains(at)
		set.put(at, row.OutOfRange, row)
		if unexpected > 0 {
			warnings = append(warnings, Warning{
				Code: warningUnexpectedWireType, ByteOffset: pageOffset, Count: unexpected,
			})
		}
		if duplicate > 0 {
			warnings = append(warnings, Warning{
				Code: warningDuplicateNamedField, ByteOffset: pageOffset, Count: duplicate,
			})
		}
		pageOffset += len(page)
	}
	rows, result := set.finish(0,
		func(row health.WorkoutEffect) time.Time { return row.EffectTime },
		func(row health.WorkoutEffect) bool { return row.OutOfRange })
	result.Warnings = append(result.Warnings, warnings...)
	return rows, result, nil
}

func setWorkoutEffectField(row *health.WorkoutEffect, field protoField) {
	if field.wire == protoWireVarint {
		value, ok := workoutEffectInt(field.varint)
		if !ok {
			return
		}
		switch field.number {
		case 11:
			row.RecoveryMin = value
		case 21:
			row.LastValidVO2Max = value
		case 26:
			row.EndTime = value
		}
		return
	}
	value := float64(math.Float32frombits(binary.LittleEndian.Uint32(field.fixed)))
	row.VO2Max = &value
}

func workoutEffectInt(value uint64) (*int64, bool) {
	if value > math.MaxInt64 {
		return nil, false
	}
	number := int64(value)
	return &number, true
}

func workoutEffectTime(endTime *int64, entry *catalogEntry, page int) (time.Time, bool, error) {
	if endTime != nil && *endTime > 0 {
		return epochUTC(*endTime), true, nil
	}
	if entry == nil || page >= len(entry.RoundSegments) {
		return time.Time{}, false, nil
	}
	segment := entry.RoundSegments[page]
	if segment.HeaderTime == "" {
		return time.Time{}, false, nil
	}
	parsed, err := time.Parse(time.RFC3339, segment.HeaderTime)
	if err != nil {
		return time.Time{}, false, newError(ErrCodeInvalidCatalog, health.TypeWorkoutEffect,
			segment.ByteOffset, "header time is not RFC3339")
	}
	return parsed.UTC(), true, nil
}
