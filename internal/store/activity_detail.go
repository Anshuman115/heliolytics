package store

import (
	"context"
	"errors"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

type CompareWorkout struct {
	ID        string
	StartedAt time.Time
	EndedAt   time.Time
	DistanceM *int
	AvgHR     *int
	Events    []byte
}

type WorkoutLoadInput struct {
	StartedAt time.Time
	Samples   []health.HeartRateSample
}

func (s *Store) GetStrapActivity(ctx context.Context, startedAt time.Time, kind string) (*health.ActivityRow, error) {
	row, err := s.q.GetActivityByStartKind(ctx, db.GetActivityByStartKindParams{
		StartedAt: tsAt(startedAt), Kind: kind,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := activityRowOf(row.Activity)
	return &out, nil
}

func (s *Store) GetFinishedPhoneWorkoutByID(ctx context.Context, id string) (*PhoneWorkout, error) {
	clientID, err := s.q.GetFinishedPhoneWorkoutClientIDByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return getPhoneWorkout(ctx, s.q, clientID)
}

func (s *Store) WorkoutHRSamples(ctx context.Context, startedAt time.Time) ([]health.HeartRateSample, error) {
	rows, err := s.q.ListLinkedWorkoutHRSamples(ctx, tsAt(startedAt))
	if err != nil {
		return nil, err
	}
	out := make([]health.HeartRateSample, 0, len(rows))
	for _, row := range rows {
		out = append(out, health.HeartRateSample{At: row.SampledAt.Time.UTC(), BPM: int(row.Bpm)})
	}
	return out, nil
}

func (s *Store) LatestWorkoutBefore(ctx context.Context, sportType int, before time.Time) (*CompareWorkout, error) {
	row, err := s.q.LatestWorkoutBefore(ctx, db.LatestWorkoutBeforeParams{
		SportType: int16(sportType), BeforeAt: tsAt(before),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a := row.Activity
	startedAt := a.StartedAt.Time.UTC()
	return &CompareWorkout{
		ID:        activityIDOf(health.KindWorkout, startedAt),
		StartedAt: startedAt,
		EndedAt:   a.EndedAt.Time.UTC(),
		AvgHR:     int2Val(a.AvgHr),
	}, nil
}

func (s *Store) LatestFinishedPhoneWorkoutBefore(ctx context.Context, sportID string, before time.Time) (*CompareWorkout, error) {
	row, err := s.q.LatestFinishedPhoneWorkoutBefore(ctx, db.LatestFinishedPhoneWorkoutBeforeParams{
		SportID: sportID, BeforeAt: tsAt(before),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &CompareWorkout{
		ID:        row.ID,
		StartedAt: row.StartedAt.Time.UTC(),
		EndedAt:   row.EndedAt.Time.UTC(),
		DistanceM: int4Val(row.DistanceM),
		Events:    nullableJSON(row.Events),
	}, nil
}

func (s *Store) StrapWorkoutLoadInputs(ctx context.Context, fromAt, toAt time.Time) ([]WorkoutLoadInput, error) {
	rows, err := s.q.ListWorkoutsInStartRange(ctx, db.ListWorkoutsInStartRangeParams{
		FromAt: tsAt(fromAt), ToAt: tsAt(toAt),
	})
	if err != nil {
		return nil, err
	}
	out := make([]WorkoutLoadInput, 0, len(rows))
	index := make(map[int64]int, len(rows))
	for _, row := range rows {
		startedAt := row.Activity.StartedAt.Time.UTC()
		index[startedAt.UnixNano()] = len(out)
		out = append(out, WorkoutLoadInput{StartedAt: startedAt})
	}
	samples, err := s.q.ListLinkedWorkoutHRSamplesInStartRange(ctx,
		db.ListLinkedWorkoutHRSamplesInStartRangeParams{FromAt: tsAt(fromAt), ToAt: tsAt(toAt)})
	if err != nil {
		return nil, err
	}
	for _, row := range samples {
		startedAt := row.StartedAt.Time.UTC()
		idx, ok := index[startedAt.UnixNano()]
		if !ok {
			continue
		}
		out[idx].Samples = append(out[idx].Samples, health.HeartRateSample{
			At: row.SampledAt.Time.UTC(), BPM: int(row.Bpm),
		})
	}
	return out, nil
}

func (s *Store) PhoneWorkoutLoadInputs(ctx context.Context, fromAt, toAt time.Time) ([]WorkoutLoadInput, error) {
	rows, err := s.q.ListFinishedPhoneWorkoutsInStartRange(ctx,
		db.ListFinishedPhoneWorkoutsInStartRangeParams{FromAt: tsAt(fromAt), ToAt: tsAt(toAt)})
	if err != nil {
		return nil, err
	}
	out := make([]WorkoutLoadInput, 0, len(rows))
	index := make(map[string]int, len(rows))
	for _, row := range rows {
		index[row.ClientID] = len(out)
		out = append(out, WorkoutLoadInput{StartedAt: row.StartedAt.Time.UTC()})
	}
	samples, err := s.q.ListFinishedPhoneWorkoutHRSamplesInStartRange(ctx,
		db.ListFinishedPhoneWorkoutHRSamplesInStartRangeParams{FromAt: tsAt(fromAt), ToAt: tsAt(toAt)})
	if err != nil {
		return nil, err
	}
	for _, row := range samples {
		idx, ok := index[row.ClientID]
		if !ok || !row.Hr.Valid {
			continue
		}
		out[idx].Samples = append(out[idx].Samples, health.HeartRateSample{
			At: row.Ts.Time.UTC(), BPM: int(row.Hr.Int32),
		})
	}
	return out, nil
}
