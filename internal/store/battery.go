package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func (t *Tx) writeBattery(ctx context.Context, meta SessionMeta, readings []health.BatteryReading, modules []health.BatteryModuleInfo) error {
	observedAt := tsAt(meta.EndedAt)
	for _, row := range readings {
		var life pgtype.Int8
		if row.BatteryLifeMin != nil {
			life = pgtype.Int8{Int64: *row.BatteryLifeMin, Valid: true}
		}
		if err := t.q.InsertBatteryReading(ctx, db.InsertBatteryReadingParams{
			SessionID: meta.ID, EntryIndex: int32(row.EntryIndex), ReceivedAt: tsAt(row.ReceivedAt),
			Source: row.Source, Flags: int16(row.Flags), Level: int16(row.Level), ChargeState: int2Ptr(row.ChargeState),
			LastFullChargeAt: batteryTimestamp(row.LastFullChargeAt), LastChargeAt: batteryTimestamp(row.LastChargeAt),
			LastChargeLevel: int2Ptr(row.LastChargeLevel), BatteryLifeMin: life, ChargeTimeMin: int4Ptr(row.ChargeTimeMin),
			Raw: row.Raw, ObservedAt: observedAt,
		}); err != nil {
			return err
		}
	}
	for _, row := range modules {
		if err := t.q.InsertBatteryModuleInfo(ctx, db.InsertBatteryModuleInfoParams{
			SessionID: meta.ID, EntryIndex: int32(row.EntryIndex), ReceivedAt: tsAt(row.ReceivedAt),
			Version: int16(row.Version), TrickleCharge: boolPtr(row.TrickleCharge), SolarCharge: boolPtr(row.SolarCharge),
			Raw: row.Raw, ObservedAt: observedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}

func batteryTimestamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return tsAt(*t)
}

type BatteryPoint struct {
	At             time.Time
	Level          int
	ChargeState    *int
	BatteryLifeMin *int64
	ChargeTimeMin  *int
}

type BatteryHistory struct {
	Points           []BatteryPoint
	DrainPerDayPct   *float64
	Charges14        *int
	LastFullChargeAt *time.Time
}

// BatteryHistory serves module readings in the inclusive IST date range. The
// scan starts before it so the first charge transition has its predecessor.
func (s *Store) BatteryHistory(ctx context.Context, from, to string) (BatteryHistory, error) {
	start, end, err := dayRange(from, to)
	if err != nil {
		return BatteryHistory{}, err
	}
	chargeStart := end.AddDate(0, 0, -14)
	scanStart := chargeStart
	if start.Before(scanStart) {
		scanStart = start
	}
	rows, err := s.q.ListBatteryReadings(ctx, db.ListBatteryReadingsParams{
		EndAt: tsAt(end), ScanAt: tsAt(scanStart),
	})
	if err != nil {
		return BatteryHistory{}, err
	}

	history := BatteryHistory{Points: []BatteryPoint{}}
	var charges int
	var fall int
	var elapsed time.Duration
	var prev db.ListBatteryReadingsRow
	var hasPrev bool
	for i := range rows {
		row := rows[i]
		at := row.ReceivedAt.Time
		if hasPrev && !at.Before(chargeStart) && batteryStateOf(prev, 0) &&
			(batteryStateOf(row, 1) || batteryStateOf(row, 2)) {
			charges++
		}
		prev, hasPrev = rows[i], true
		if row.OutOfRange || at.Before(start) {
			continue
		}
		point := BatteryPoint{
			At: at, Level: int(row.Level), ChargeState: int2Val(row.ChargeState),
			ChargeTimeMin: int4Val(row.ChargeTimeMin),
		}
		if row.BatteryLifeMin.Valid {
			point.BatteryLifeMin = new(row.BatteryLifeMin.Int64)
		}
		if last, ok := lastPoint(history.Points); ok && *last.ChargeState == 0 && batteryStateOf(row, 0) &&
			last.Level >= point.Level && at.After(last.At) {
			fall += last.Level - point.Level
			elapsed += at.Sub(last.At)
		}
		history.Points = append(history.Points, point)
		if row.LastFullChargeAt.Valid && (history.LastFullChargeAt == nil || row.LastFullChargeAt.Time.After(*history.LastFullChargeAt)) {
			history.LastFullChargeAt = tsTime(row.LastFullChargeAt)
		}
	}
	if len(history.Points) != 0 {
		history.Charges14 = &charges
	}
	if elapsed > 0 {
		history.DrainPerDayPct = new(float64(fall) / (float64(elapsed) / float64(24*time.Hour)))
	}
	return history, nil
}

// lastPoint returns the latest served point with a known charge state, so a
// charging reading between two discharged ones does not join them.
func lastPoint(points []BatteryPoint) (BatteryPoint, bool) {
	for i := len(points) - 1; i >= 0; i-- {
		if points[i].ChargeState != nil {
			return points[i], true
		}
	}
	return BatteryPoint{}, false
}

func batteryStateOf(row db.ListBatteryReadingsRow, state int16) bool {
	return !row.OutOfRange && row.ChargeState.Valid && row.ChargeState.Int16 == state
}
