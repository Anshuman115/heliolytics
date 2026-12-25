package parse

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func workoutEffectWarningFor(result TypeResult, code string) *Warning {
	for i := range result.Warnings {
		if result.Warnings[i].Code == code {
			return &result.Warnings[i]
		}
	}
	return nil
}

func TestWorkoutEffectDecodesNamedFields(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	epoch := int64(1782020813)
	vo2Bits := math.Float32bits(46.5)
	raw := protoVarintField(nil, 11, 61)
	raw = protoVarintField(raw, 26, uint64(epoch))
	raw = protoFixed32Field(raw, 7, vo2Bits)
	raw = protoVarintField(raw, 1, 7)
	raw = protoBytesField(raw, 27, []byte{0x08, 0x01})

	rows, result, err := parseWorkoutEffects(raw, Catalog{}, Window{Now: now})
	if err != nil || len(rows) != 1 {
		t.Fatalf("parse = %+v, %v; want one row", rows, err)
	}
	row := rows[0]
	if !row.EffectTime.Equal(time.Unix(epoch, 0).UTC()) ||
		row.EndTime == nil || *row.EndTime != epoch ||
		row.RecoveryMin == nil || *row.RecoveryMin != 61 ||
		row.VO2Max == nil || math.Float32bits(float32(*row.VO2Max)) != vo2Bits {
		t.Fatalf("row = %+v", row)
	}
	if row.LastValidVO2Max != nil || row.OutOfRange {
		t.Fatalf("row = %+v, want absent named fields null", row)
	}
	if result.Status != statusAccepted || result.Rows != 1 || result.Flagged != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestWorkoutEffectHeaderTimeFallback(t *testing.T) {
	header := time.Date(2026, 7, 26, 5, 30, 0, 0, time.UTC)
	now := header.Add(time.Hour)
	catalog := Catalog{Chunked: []catalogEntry{{
		Code:          health.TypeWorkoutEffect,
		RoundSegments: []roundSegment{{ByteOffset: 0, HeaderTime: header.Format(time.RFC3339)}},
	}}}
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"absent end time", protoVarintField(nil, 11, 61)},
		{"zero end time", protoVarintField(protoVarintField(nil, 11, 61), 26, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, result, err := parseWorkoutEffects(tc.raw, catalog, Window{Now: now})
			if err != nil || len(rows) != 1 || result.Rows != 1 {
				t.Fatalf("parse = %+v %+v, %v", rows, result, err)
			}
			row := rows[0]
			if !row.EffectTime.Equal(header) || row.RecoveryMin == nil || *row.RecoveryMin != 61 {
				t.Fatalf("row = %+v, want effect_time header %s", row, header)
			}
		})
	}
}

func TestWorkoutEffectMissingAnchorRejected(t *testing.T) {
	raw := protoVarintField(nil, 11, 61)
	for _, catalog := range []Catalog{
		{},
		{Chunked: []catalogEntry{{Code: health.TypeWorkoutEffect}}},
		{Chunked: []catalogEntry{{
			Code:          health.TypeWorkoutEffect,
			RoundSegments: []roundSegment{{ByteOffset: 0}},
		}}},
	} {
		_, _, err := parseWorkoutEffects(raw, catalog, Window{Now: time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)})
		var parseErr *ParseError
		if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeMissingAnchor {
			t.Fatalf("error = %v, want missing_anchor", err)
		}
		batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeWorkoutEffect: raw},
			Window{Now: time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)})
		if err != nil {
			t.Fatalf("ParseBlobs: %v", err)
		}
		result := batch.Types[health.TypeWorkoutEffect]
		if result.Status != StatusRejected || len(result.Warnings) != 1 ||
			result.Warnings[0].String() != "type_rejected key=0x3B reason=missing_anchor offset=0" ||
			len(batch.Observations.WorkoutEffects) != 0 {
			t.Fatalf("result = %+v", result)
		}
	}
}

func TestWorkoutEffectTruncatedVarintRejected(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	raw := []byte{0x58, 0x80} // field 11 varint continuation without a terminator
	catalog := Catalog{Chunked: []catalogEntry{{Code: health.TypeWorkoutEffect}}}
	_, _, err := parseWorkoutEffects(raw, catalog, Window{Now: now})
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeMalformedProtobuf {
		t.Fatalf("error = %v, want malformed_protobuf", err)
	}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeWorkoutEffect: raw}, Window{Now: now})
	if err != nil {
		t.Fatalf("ParseBlobs: %v", err)
	}
	result := batch.Types[health.TypeWorkoutEffect]
	if result.Status != StatusRejected || result.Rows != 0 || len(result.Warnings) != 1 ||
		result.Warnings[0].String() != "type_rejected key=0x3B reason=malformed_protobuf offset=0" ||
		len(batch.Observations.WorkoutEffects) != 0 {
		t.Fatalf("result = %+v", result)
	}
}

func TestWorkoutEffectDuplicateAndUnexpectedWireWarnings(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	epoch := uint64(1782020813)
	vo2Bits := math.Float32bits(46.5)
	raw := protoVarintField(nil, 11, 61)
	raw = protoVarintField(raw, 11, 62)
	raw = protoVarintField(raw, 7, 3) // wrong wire type, later valid fixed32 wins
	raw = protoFixed32Field(raw, 7, vo2Bits)
	raw = protoVarintField(raw, 26, epoch)

	rows, result, err := parseWorkoutEffects(raw, Catalog{}, Window{Now: now})
	if err != nil || len(rows) != 1 {
		t.Fatalf("parse = %+v, %v", rows, err)
	}
	row := rows[0]
	if row.RecoveryMin == nil || *row.RecoveryMin != 61 {
		t.Fatalf("recovery min = %v, want the first valid occurrence 61", row.RecoveryMin)
	}
	if row.VO2Max == nil || math.Float32bits(float32(*row.VO2Max)) != vo2Bits {
		t.Fatalf("vo2max = %v, want the valid fixed32 occurrence", row.VO2Max)
	}
	duplicate := workoutEffectWarningFor(result, warningDuplicateNamedField)
	if duplicate == nil || duplicate.Count != 1 || duplicate.String() != "duplicate_named_field offset=0 count=1" {
		t.Fatalf("duplicate warning = %+v (%v)", duplicate, result.Warnings)
	}
	unexpected := workoutEffectWarningFor(result, warningUnexpectedWireType)
	if unexpected == nil || unexpected.Count != 1 || unexpected.String() != "unexpected_wire_type offset=0 count=1" {
		t.Fatalf("unexpected warning = %+v (%v)", unexpected, result.Warnings)
	}
}

func TestWorkoutEffectWindowFlagAndRepeatPrecedence(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	t.Run("outside window is flagged", func(t *testing.T) {
		raw := protoVarintField(nil, 26, 1704067199) // 2023-12-31T23:59:59Z
		rows, result, err := parseWorkoutEffects(raw, Catalog{}, Window{Now: now})
		if err != nil || len(rows) != 1 {
			t.Fatalf("parse = %+v, %v", rows, err)
		}
		if !rows[0].OutOfRange || result.Rows != 0 || result.Flagged != 1 {
			t.Fatalf("row=%+v result=%+v, want one flagged row", rows[0], result)
		}
	})
	t.Run("last page wins at one effect time", func(t *testing.T) {
		epoch := int64(1782020813)
		first := protoVarintField(protoVarintField(nil, 26, uint64(epoch)), 11, 61)
		second := protoVarintField(protoVarintField(nil, 26, uint64(epoch)), 11, 62)
		raw := append(first, second...)
		catalog := Catalog{Chunked: []catalogEntry{{
			Code: health.TypeWorkoutEffect,
			RoundSegments: []roundSegment{
				{ByteOffset: 0},
				{ByteOffset: len(first)},
			},
		}}}
		rows, result, err := parseWorkoutEffects(raw, catalog, Window{Now: now})
		if err != nil || len(rows) != 1 || result.Rows != 1 {
			t.Fatalf("parse = %+v %+v, %v", rows, result, err)
		}
		if rows[0].RecoveryMin == nil || *rows[0].RecoveryMin != 62 {
			t.Fatalf("row = %+v, want the later page value", rows[0])
		}
	})
}
