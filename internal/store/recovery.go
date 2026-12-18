package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/recovery"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

// RecoveryInputs are the effects and linked HR sample spans needed to compute
// recovery time for one day.
type RecoveryInputs struct {
	Effects  []recovery.Effect
	Workouts []recovery.Workout
}

// WorkoutRecoveryFigures are the recovery hours and heart-rate drop for one
// workout.
type WorkoutRecoveryFigures struct {
	RecoveryHours *int
	HRDropBpm     *int
}

// ListRecoveryInputs loads the effects from day onwards and the linked sample
// spans that can be candidates for them.
func (s *Store) ListRecoveryInputs(ctx context.Context, day time.Time) (RecoveryInputs, error) {
	dayStart := health.DayOf(day)
	rows, err := s.q.ListRecoveryEffectsFrom(ctx, tsAt(dayStart))
	if err != nil {
		return RecoveryInputs{}, err
	}
	effects := make([]recovery.Effect, 0, len(rows))
	for _, r := range rows {
		if !r.EndTime.Valid {
			continue
		}
		effects = append(effects, recoveryEffect(r.EndTime, r.RecoveryMin))
	}
	out := RecoveryInputs{Effects: effects, Workouts: []recovery.Workout{}}
	if len(effects) == 0 {
		return out, nil
	}
	out.Workouts, err = s.workoutSampleSpans(ctx, effects[0].EndTime, effects[len(effects)-1].EndTime)
	if err != nil {
		return RecoveryInputs{}, err
	}
	return out, nil
}

// WorkoutRecovery returns recovery hours and heart-rate drop for the canonical
// workout that starts at startedAt.
func (s *Store) WorkoutRecovery(ctx context.Context, startedAt time.Time) (WorkoutRecoveryFigures, error) {
	start := startedAt.UTC()
	samples, err := s.linkedWorkoutHRSamples(ctx, start)
	if err != nil {
		return WorkoutRecoveryFigures{}, err
	}
	if len(samples) == 0 {
		return WorkoutRecoveryFigures{}, nil
	}
	spanEnd := samples[len(samples)-1].At
	effects, err := s.recoveryEffectsBetween(ctx, start, spanEnd)
	if err != nil {
		return WorkoutRecoveryFigures{}, err
	}
	if len(effects) == 0 {
		return WorkoutRecoveryFigures{}, nil
	}
	workouts, err := s.workoutSampleSpans(ctx, effects[0].EndTime, effects[len(effects)-1].EndTime)
	if err != nil {
		return WorkoutRecoveryFigures{}, err
	}
	associated := recovery.Associate(effects, workouts)
	effect, ok := associated[activityIDOf(health.KindWorkout, start)]
	if !ok {
		return WorkoutRecoveryFigures{}, nil
	}
	var out WorkoutRecoveryFigures
	if effect.RecoveryMin != nil {
		hours := recovery.WindowHours(*effect.RecoveryMin)
		out.RecoveryHours = &hours
	}
	out.HRDropBpm = recovery.HRDrop(samples, effect.EndTime)
	return out, nil
}

func recoveryEffect(endTime, recoveryMin pgtype.Int8) recovery.Effect {
	effect := recovery.Effect{EndTime: time.Unix(endTime.Int64, 0).UTC()}
	if recoveryMin.Valid {
		minutes := int(recoveryMin.Int64)
		effect.RecoveryMin = &minutes
	}
	return effect
}

func (s *Store) recoveryEffectsBetween(ctx context.Context, from, to time.Time) ([]recovery.Effect, error) {
	rows, err := s.q.ListRecoveryEffectsBetween(ctx, db.ListRecoveryEffectsBetweenParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]recovery.Effect, 0, len(rows))
	for _, r := range rows {
		if !r.EndTime.Valid {
			continue
		}
		out = append(out, recoveryEffect(r.EndTime, r.RecoveryMin))
	}
	return out, nil
}

func (s *Store) workoutSampleSpans(ctx context.Context, from, to time.Time) ([]recovery.Workout, error) {
	rows, err := s.q.ListWorkoutSampleSpans(ctx, db.ListWorkoutSampleSpansParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]recovery.Workout, 0, len(rows))
	for _, r := range rows {
		if !r.StartedAt.Valid || !r.SpanStart.Valid || !r.SpanEnd.Valid {
			continue
		}
		startedAt := r.StartedAt.Time.UTC()
		out = append(out, recovery.Workout{
			ID:        activityIDOf(health.KindWorkout, startedAt),
			StartedAt: startedAt,
			SpanStart: r.SpanStart.Time.UTC(),
			SpanEnd:   r.SpanEnd.Time.UTC(),
			HasSpan:   true,
		})
	}
	return out, nil
}

func (s *Store) linkedWorkoutHRSamples(ctx context.Context, startedAt time.Time) ([]recovery.Sample, error) {
	rows, err := s.q.ListLinkedWorkoutHRSamples(ctx, tsAt(startedAt))
	if err != nil {
		return nil, err
	}
	out := make([]recovery.Sample, 0, len(rows))
	for _, r := range rows {
		out = append(out, recovery.Sample{At: r.SampledAt.Time.UTC(), BPM: int(r.Bpm)})
	}
	return out, nil
}
