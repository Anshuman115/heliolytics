package store

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type CompareWorkout struct {
	ID          string
	StartedAt   time.Time
	DurationSec int
	DistanceM   *int
	AvgHR       *int
	Events      []byte
}

type WorkoutLoadInput struct {
	ID        string
	StartedAt time.Time
	Samples   []health.HeartRateSample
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
	served, err := s.ListServedActivities(ctx, time.Unix(0, 0).UTC(), before)
	if err != nil {
		return nil, err
	}
	var best *ServedActivity
	for i := range served {
		activity := &served[i]
		if activity.Origin != ActivityOriginStrap || activity.OriginalKind != health.KindWorkout ||
			activity.Kind != health.KindWorkout || activity.Row.SportType != sportType ||
			!activity.Row.StartedAt.Before(before) {
			continue
		}
		if best == nil || activity.Row.StartedAt.After(best.Row.StartedAt) ||
			(activity.Row.StartedAt.Equal(best.Row.StartedAt) && activity.ID > best.ID) {
			best = activity
		}
	}
	if best == nil {
		return nil, nil
	}
	duration, err := best.DurationSec()
	if err != nil {
		return nil, err
	}
	return &CompareWorkout{
		ID:          best.ID,
		StartedAt:   best.Row.StartedAt,
		DurationSec: duration,
		AvgHR:       best.Row.AvgHR,
	}, nil
}

func (s *Store) LatestSportWorkoutBefore(ctx context.Context, sportID string, before time.Time) (*CompareWorkout, error) {
	served, err := s.ListServedActivities(ctx, time.Unix(0, 0).UTC(), before)
	if err != nil {
		return nil, err
	}
	var best *ServedActivity
	for i := range served {
		activity := &served[i]
		if activity.Origin == ActivityOriginStrap || activity.SportID == nil ||
			*activity.SportID != sportID || !activity.Row.StartedAt.Before(before) {
			continue
		}
		if best == nil || activity.Row.StartedAt.After(best.Row.StartedAt) ||
			(activity.Row.StartedAt.Equal(best.Row.StartedAt) && activity.ID > best.ID) {
			best = activity
		}
	}
	if best == nil {
		return nil, nil
	}
	duration, err := best.DurationSec()
	if err != nil {
		return nil, err
	}
	return &CompareWorkout{
		ID:          best.ID,
		StartedAt:   best.Row.StartedAt,
		DurationSec: duration,
		DistanceM:   best.DistanceM,
		AvgHR:       best.Row.AvgHR,
		Events:      best.Events,
	}, nil
}

// ServedWorkoutLoadInputs returns served workload inputs started in [fromAt, toAt),
// with HR samples clipped to each workout's served bounds.
func (s *Store) ServedWorkoutLoadInputs(ctx context.Context, fromAt, toAt time.Time) ([]WorkoutLoadInput, error) {
	served, err := s.ListServedActivities(ctx, fromAt, toAt)
	if err != nil {
		return nil, err
	}
	manual, err := s.ManualHeartRate(ctx, served...)
	if err != nil {
		return nil, err
	}
	type bounds struct{ start, end time.Time }
	out := make([]WorkoutLoadInput, 0, len(served))
	clip := make([]bounds, 0, len(served))
	strapIndex := make(map[int64]int)
	phoneIndex := make(map[string]int)
	copyStarts := make(map[int]time.Time)
	starts := make([]pgtype.Timestamptz, 0)
	ids := make([]string, 0)
	for _, activity := range served {
		start := activity.Row.StartedAt.UTC()
		if start.Before(fromAt) || !start.Before(toAt) {
			continue
		}
		idx := len(out)
		samples := []health.HeartRateSample{}
		switch {
		case activity.Origin == ActivityOriginStrap && activity.OriginalKind == health.KindWorkout:
			strapIndex[activity.OriginalStart.UTC().UnixNano()] = idx
			starts = append(starts, tsAt(activity.OriginalStart.UTC()))
		case activity.Origin == ActivityOriginPhone:
			phoneIndex[activity.ID] = idx
			ids = append(ids, activity.ID)
			if strapStart, ok := activity.StrapWorkoutStart(); ok {
				copyStarts[idx] = strapStart
			}
		case len(manual[activity.ID]) > 0:
			samples = manual[activity.ID]
		default:
			continue
		}
		out = append(out, WorkoutLoadInput{
			ID: activity.ID, StartedAt: start, Samples: samples,
		})
		clip = append(clip, bounds{activity.Row.StartedAt.UTC(), activity.Row.EndedAt.UTC()})
	}
	if len(ids) > 0 {
		rows, err := s.q.ListPhoneWorkoutHRSamplesByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			idx, ok := phoneIndex[row.ID]
			if !ok || !row.Ts.Valid || !row.Hr.Valid {
				continue
			}
			at := row.Ts.Time.UTC()
			if at.Before(clip[idx].start) || at.After(clip[idx].end) {
				continue
			}
			out[idx].Samples = append(out[idx].Samples, health.HeartRateSample{At: at, BPM: int(row.Hr.Int32)})
		}
	}
	// A phone workout without heart rate takes its strap copy's.
	for idx, strapStart := range copyStarts {
		if len(out[idx].Samples) == 0 {
			strapIndex[strapStart.UnixNano()] = idx
			starts = append(starts, tsAt(strapStart))
		}
	}
	if len(starts) > 0 {
		rows, err := s.q.ListWorkoutHRSamplesByStarts(ctx, starts)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if !row.WorkoutStartedAt.Valid || !row.SampledAt.Valid {
				continue
			}
			idx, ok := strapIndex[row.WorkoutStartedAt.Time.UTC().UnixNano()]
			if !ok {
				continue
			}
			at := row.SampledAt.Time.UTC()
			if at.Before(clip[idx].start) || at.After(clip[idx].end) {
				continue
			}
			out[idx].Samples = append(out[idx].Samples, health.HeartRateSample{At: at, BPM: int(row.Bpm)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
