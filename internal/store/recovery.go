package store

import (
	"context"
	"sort"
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

// WorkoutRecovery returns recovery hours and heart-rate drop for a served
// workout that has a strap record, using the record's served bounds.
func (s *Store) WorkoutRecovery(ctx context.Context, served ServedActivity) (WorkoutRecoveryFigures, error) {
	start, ok := served.StrapWorkoutStart()
	if !ok || served.Kind != health.KindWorkout {
		return WorkoutRecoveryFigures{}, nil
	}
	samples, err := s.linkedWorkoutHRSamples(ctx, start)
	if err != nil {
		return WorkoutRecoveryFigures{}, err
	}
	if len(samples) == 0 {
		return WorkoutRecoveryFigures{}, nil
	}
	lastSample := samples[len(samples)-1].At
	own := recoveryWorkout(served, samples[0].At, lastSample)
	if own.SpanEnd.Before(own.SpanStart) {
		return WorkoutRecoveryFigures{}, nil
	}
	effects, err := s.recoveryEffectsBetween(ctx, served.Row.StartedAt, own.LatestEffectEnd())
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
	effect, ok := associated[served.ID]
	if !ok {
		return WorkoutRecoveryFigures{}, nil
	}
	var out WorkoutRecoveryFigures
	if effect.RecoveryMin != nil {
		hours := recovery.WindowHours(*effect.RecoveryMin)
		out.RecoveryHours = &hours
	}
	// After a late start the samples run early by the delay, so no drop is read.
	if effect.EndTime.After(lastSample.Add(recovery.EndSlack)) {
		return out, nil
	}
	samples, err = s.hrDropSamples(ctx, effect.EndTime, samples)
	if err != nil {
		return WorkoutRecoveryFigures{}, err
	}
	out.HRDropBpm = recovery.HRDrop(samples, effect.EndTime)
	return out, nil
}

// hrDropSamples appends the all-day high-resolution readings within two
// seconds of the after target, preferring 0x57 over 0x4C over 0x55 over 0x02
// at one instant so HRDrop keeps the winner.
func (s *Store) hrDropSamples(ctx context.Context, endTime time.Time, linked []recovery.Sample) ([]recovery.Sample, error) {
	target := endTime.Add(time.Minute)
	rows, err := s.ListHighResolutionHeartRate(ctx,
		target.Add(-2*time.Second), target.Add(2*time.Second+time.Nanosecond))
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return linked, nil
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].At.Equal(rows[j].At) {
			return rows[i].At.Before(rows[j].At)
		}
		return hrSourceRank(rows[i].Source) < hrSourceRank(rows[j].Source)
	})
	out := make([]recovery.Sample, 0, len(linked)+len(rows))
	out = append(out, linked...)
	for _, row := range rows {
		out = append(out, recovery.Sample{At: row.At, BPM: row.BPM})
	}
	return out, nil
}

func hrSourceRank(source string) int {
	switch source {
	case health.TypeHRBlocks:
		return 0
	case health.TypeHRFlatOlder:
		return 1
	case health.TypeHRFlat:
		return 2
	default:
		return 3
	}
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
	served, err := s.ListServedActivities(ctx,
		from.Add(-recovery.StartWindow-recovery.EndSlack-time.Microsecond), to.Add(time.Microsecond))
	if err != nil {
		return nil, err
	}
	byStart := make(map[int64]ServedActivity, len(served))
	starts := make([]pgtype.Timestamptz, 0, len(served))
	for _, activity := range served {
		start, ok := activity.StrapWorkoutStart()
		if !ok || activity.Kind != health.KindWorkout || activity.Row.StartedAt.After(to) {
			continue
		}
		byStart[start.UnixNano()] = activity
		starts = append(starts, tsAt(start))
	}
	if len(starts) == 0 {
		return []recovery.Workout{}, nil
	}
	rows, err := s.q.ListWorkoutSampleSpans(ctx, starts)
	if err != nil {
		return nil, err
	}
	out := make([]recovery.Workout, 0, len(rows))
	for _, r := range rows {
		if !r.WorkoutStartedAt.Valid || !r.SpanStart.Valid || !r.SpanEnd.Valid {
			continue
		}
		activity, ok := byStart[r.WorkoutStartedAt.Time.UTC().UnixNano()]
		if !ok {
			continue
		}
		workout := recoveryWorkout(activity, r.SpanStart.Time.UTC(), r.SpanEnd.Time.UTC())
		if workout.SpanEnd.Before(workout.SpanStart) || workout.LatestEffectEnd().Before(from) {
			continue
		}
		out = append(out, workout)
	}
	return out, nil
}

// recoveryWorkout is a served workout with its HR span clipped to the strap
// record.
func recoveryWorkout(activity ServedActivity, firstSample, lastSample time.Time) recovery.Workout {
	strap, _ := activity.StrapRow()
	return recovery.Workout{
		ID:         activity.ID,
		StartedAt:  activity.Row.StartedAt,
		SpanStart:  health.Later(firstSample, strap.StartedAt),
		SpanEnd:    health.Earlier(lastSample, strap.EndedAt),
		HasSpan:    true,
		EndTrimmed: activity.Row.EndedAt.Before(activity.OriginalEnd),
	}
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
