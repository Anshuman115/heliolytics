package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// refreshTypeCoverage recomputes exact canonical watermarks and removes empty
// ones. Workout summaries also refresh detail coverage because a summary-only
// winner can displace a detailed workout.
func (t *Tx) refreshTypeCoverage(ctx context.Context, typeCodes []string) error {
	q := t.q
	refreshDetail := false
	hasDetail := false
	for _, code := range typeCodes {
		if code == health.TypeWorkout {
			refreshDetail = true
		}
		if code == health.TypeWorkoutDetail {
			hasDetail = true
		}
		if !isMeasuredType(code) {
			continue
		}
		if err := refreshCanonicalCoverage(ctx, q, code); err != nil {
			return err
		}
	}
	if refreshDetail && !hasDetail {
		return refreshCanonicalCoverage(ctx, q, health.TypeWorkoutDetail)
	}
	return nil
}

func refreshCanonicalCoverage(ctx context.Context, q *db.Queries, code string) error {
	at, err := maxCanonicalAt(ctx, q, code, pgtype.Text{})
	if err != nil {
		return err
	}
	return writeCoverage(ctx, q, code, at)
}

func writeCoverage(ctx context.Context, q *db.Queries, typeCode string, dataThrough *time.Time) error {
	if dataThrough == nil {
		return q.DeleteCoverage(ctx, typeCode)
	}
	return q.UpsertCoverage(ctx, db.UpsertCoverageParams{
		TypeCode:    typeCode,
		DataThrough: tsAt(*dataThrough),
	})
}

func maxCanonicalAt(ctx context.Context, q *db.Queries, typeCode string, sessionID pgtype.Text) (*time.Time, error) {
	var (
		at  pgtype.Timestamptz
		err error
	)
	switch typeCode {
	case health.TypeActivity:
		steps, stepErr := scalarTime(q.MaxStepSampleAt(ctx, sessionID))
		if stepErr != nil {
			return nil, stepErr
		}
		heartRate, hrErr := scalarTime(q.MaxHeartRateSampleAt(ctx, db.MaxHeartRateSampleAtParams{
			Source:    health.TypeActivity,
			SessionID: sessionID,
		}))
		if hrErr != nil {
			return nil, hrErr
		}
		return latestOf(timePtr(steps), timePtr(heartRate)), nil
	case health.TypeContinuousHR:
		at, err = q.MaxHeartRateSampleAt(ctx, db.MaxHeartRateSampleAtParams{Source: health.TypeContinuousHR, SessionID: sessionID})
	case health.TypeWorkout:
		at, err = q.MaxWorkoutEndAt(ctx, db.MaxWorkoutEndAtParams{SessionID: sessionID})
	case health.TypeWorkoutDetail:
		at, err = q.MaxWorkoutEndAt(ctx, db.MaxWorkoutEndAtParams{
			HasDetail: pgtype.Bool{Bool: true, Valid: true},
			SessionID: sessionID,
		})
	case health.TypePAI:
		at, err = q.MaxPaiSampledAt(ctx, sessionID)
	case health.TypeStress:
		at, err = q.MaxStressSampleAt(ctx, sessionID)
	case health.TypeSpO2:
		at, err = q.MaxSpo2SampleAt(ctx, sessionID)
	case health.TypeTemperature:
		at, err = q.MaxTemperatureSampleAt(ctx, sessionID)
	case health.TypeRespiration:
		at, err = q.MaxRespSampleAt(ctx, sessionID)
	case health.TypeSleep:
		at, err = q.MaxSleepEndAt(ctx, sessionID)
	case health.TypeHRV:
		at, err = q.MaxHrvSampleAt(ctx, sessionID)
	default:
		return nil, invalidRow("coverage", "type_code %q has no canonical mapping", typeCode)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return tsTime(at), nil
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return new(t)
}

func scalarTime(at pgtype.Timestamptz, err error) (time.Time, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	return at.Time, nil
}

func latestOf(a, b *time.Time) *time.Time {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case b.After(*a):
		return b
	default:
		return a
	}
}

func (s *Store) GetCoverage(ctx context.Context) (DataCoverage, error) {
	rows, err := s.q.ListCoverage(ctx)
	if err != nil {
		return DataCoverage{}, err
	}
	types := make(map[string]*time.Time, len(health.MeasuredTypes))
	for _, code := range health.MeasuredTypes {
		types[code] = nil
	}
	for _, r := range rows {
		if _, ok := types[r.TypeCode]; !ok {
			continue
		}
		types[r.TypeCode] = tsTime(r.DataThrough)
	}

	lastIngest, err := s.q.LastSessionReceivedAt(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return DataCoverage{}, err
	}

	out := DataCoverage{Types: types}
	if err == nil {
		out.LastIngestAt = tsTime(lastIngest)
	}
	for _, at := range types {
		if at == nil {
			continue
		}
		out.HasData = true
		if out.DataThrough == nil || at.After(*out.DataThrough) {
			out.DataThrough = at
		}
	}
	return out, nil
}
