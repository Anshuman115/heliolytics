package store

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/jackc/pgx/v5/pgtype"
)

func dayRange(from, to string) (time.Time, time.Time, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return fromDay, nextDay(toDay), nil
}

func nextDay(t time.Time) time.Time { return t.AddDate(0, 0, 1) }

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func dateOf(d pgtype.Date) time.Time {
	return health.Day(d.Time.Year(), d.Time.Month(), d.Time.Day())
}

func dateVal(d pgtype.Date) *time.Time {
	if !d.Valid {
		return nil
	}
	return new(dateOf(d))
}

func dayKeyOf(d pgtype.Date) string { return dateOf(d).Format(health.DateLayout) }

func pgDates(days []time.Time) []pgtype.Date {
	out := make([]pgtype.Date, len(days))
	for i, d := range days {
		out[i] = pgDate(d)
	}
	return out
}

func daysOf(dates []pgtype.Date) []time.Time {
	out := make([]time.Time, 0, len(dates))
	for _, d := range dates {
		if !d.Valid {
			continue
		}
		out = append(out, dateOf(d))
	}
	return out
}

func tsAt(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

func tsTime(v pgtype.Timestamptz) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time
	return &t
}

func int2Ptr[T ~int | ~uint8](v *T) pgtype.Int2 {
	if v == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: int16(*v), Valid: true}
}

func int2Val(v pgtype.Int2) *int {
	if !v.Valid {
		return nil
	}
	return new(int(v.Int16))
}

func int8Ptr(v *int64) pgtype.Int8 {
	if v == nil {
		return pgtype.Int8{}
	}
	return pgtype.Int8{Int64: *v, Valid: true}
}

func int8Val(v pgtype.Int8) *int64 {
	if !v.Valid {
		return nil
	}
	return new(v.Int64)
}

func int4Ptr(v *int) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(*v), Valid: true}
}

func int4Val(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	return new(int(v.Int32))
}

func float4Val(v pgtype.Float4) *float64 {
	if !v.Valid {
		return nil
	}
	return new(float64(v.Float32))
}

func float4Ptr(v *float64) pgtype.Float4 {
	if v == nil {
		return pgtype.Float4{}
	}
	return pgtype.Float4{Float32: float32(*v), Valid: true}
}

func textPtr(v *string) pgtype.Text {
	if v == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *v, Valid: true}
}

func textValue(v string) pgtype.Text {
	if v == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: v, Valid: true}
}

func textVal(v pgtype.Text) *string {
	if !v.Valid {
		return nil
	}
	return new(v.String)
}

func boolPtr(v *bool) pgtype.Bool {
	if v == nil {
		return pgtype.Bool{}
	}
	return pgtype.Bool{Bool: *v, Valid: true}
}

func boolVal(v pgtype.Bool) *bool {
	if !v.Valid {
		return nil
	}
	return new(v.Bool)
}

func numericFromFloat(v float64) (pgtype.Numeric, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return pgtype.Numeric{}, fmt.Errorf("non-finite number %v", v)
	}
	return numericFromString(strconv.FormatFloat(v, 'f', -1, 64))
}

func numericFromInt(v int) pgtype.Numeric {
	return pgtype.Numeric{Int: big.NewInt(int64(v)), Valid: true}
}

func numericFromString(s string) (pgtype.Numeric, error) {
	var n pgtype.Numeric
	if err := n.Scan(s); err != nil {
		return pgtype.Numeric{}, err
	}
	if !n.Valid {
		return pgtype.Numeric{}, fmt.Errorf("numeric invalid after scan of %q", s)
	}
	return n, nil
}

func numericVal(v pgtype.Numeric) *float64 {
	if !v.Valid {
		return nil
	}
	f, err := v.Float64Value()
	if err != nil || !f.Valid {
		return nil
	}
	return new(f.Float64)
}

func numericPtr(v *float64) (pgtype.Numeric, error) {
	if v == nil {
		return pgtype.Numeric{}, nil
	}
	return numericFromFloat(*v)
}

func numericIntPtr(v *int) pgtype.Numeric {
	if v == nil {
		return pgtype.Numeric{}
	}
	return numericFromInt(*v)
}

func numericInt64Ptr(v *int64) pgtype.Numeric {
	if v == nil {
		return pgtype.Numeric{}
	}
	return pgtype.Numeric{Int: big.NewInt(*v), Valid: true}
}

func numericFloatPtr(v *float64) pgtype.Numeric {
	if v == nil {
		return pgtype.Numeric{}
	}
	switch value := *v; {
	case math.IsNaN(value):
		return pgtype.Numeric{NaN: true, Valid: true}
	case math.IsInf(value, 1):
		return pgtype.Numeric{InfinityModifier: pgtype.Infinity, Valid: true}
	case math.IsInf(value, -1):
		return pgtype.Numeric{InfinityModifier: pgtype.NegativeInfinity, Valid: true}
	}
	n, err := numericFromFloat(*v)
	if err != nil {
		return pgtype.Numeric{}
	}
	return n
}

func uniqueDays(days []time.Time) []time.Time {
	seen := make(map[int64]struct{}, len(days))
	out := make([]time.Time, 0, len(days))
	for _, day := range days {
		normalized := health.DayOf(day)
		key := normalized.UnixNano()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, normalized)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func dayBounds(from, to string) (time.Time, time.Time, error) {
	fromDay, err := health.ParseDay(from)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	toDay, err := health.ParseDay(to)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return fromDay, toDay, nil
}

func datePtr(t *time.Time) pgtype.Date {
	if t == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: *t, Valid: true}
}
