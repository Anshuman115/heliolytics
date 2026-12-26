package store

import (
	"context"
	"encoding/binary"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/parse"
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

// WorkoutRecovery returns recovery hours and heart-rate drop for a served phone
// or strap workout.
func (s *Store) WorkoutRecovery(ctx context.Context, served ServedActivity) (WorkoutRecoveryFigures, error) {
	start, hasStrap := served.StrapWorkoutStart()
	if served.Kind != health.KindWorkout || !hasStrap && served.Origin != ActivityOriginPhone {
		return WorkoutRecoveryFigures{}, nil
	}
	var linked []recovery.Sample
	var err error
	if hasStrap {
		if linked, err = s.linkedWorkoutHRSamples(ctx, start); err != nil {
			return WorkoutRecoveryFigures{}, err
		}
	}
	var out WorkoutRecoveryFigures
	if out.RecoveryHours, err = s.workoutRecoveryHours(ctx, served, linked); err != nil {
		return WorkoutRecoveryFigures{}, err
	}
	if out.HRDropBpm, err = s.workoutHRDrop(ctx, served, linked); err != nil {
		return WorkoutRecoveryFigures{}, err
	}
	return out, nil
}

// workoutRecoveryHours needs an effect that belongs to the workout. The strap
// keeps only its latest one, so most workouts have none.
func (s *Store) workoutRecoveryHours(ctx context.Context, served ServedActivity, linked []recovery.Sample) (*int, error) {
	if len(linked) == 0 {
		return nil, nil
	}
	own := recoveryWorkout(served, linked[0].At, linked[len(linked)-1].At)
	if own.SpanEnd.Before(own.SpanStart) {
		return nil, nil
	}
	effects, err := s.recoveryEffectsBetween(ctx, served.Row.StartedAt, own.LatestEffectEnd())
	if err != nil || len(effects) == 0 {
		return nil, err
	}
	workouts, err := s.workoutSampleSpans(ctx, effects[0].EndTime, effects[len(effects)-1].EndTime)
	if err != nil {
		return nil, err
	}
	effect, ok := recovery.Associate(effects, workouts)[served.ID]
	if !ok || effect.RecoveryMin == nil {
		return nil, nil
	}
	return new(recovery.WindowHours(*effect.RecoveryMin)), nil
}

// workoutHRDrop is the heart rate one minute before the served end minus the
// one a minute after it, negative when it rose.
func (s *Store) workoutHRDrop(ctx context.Context, served ServedActivity, linked []recovery.Sample) (*int, error) {
	beforeAt, afterAt := served.Row.EndedAt.Add(-time.Minute), served.Row.EndedAt.Add(time.Minute)
	if beforeAt.Before(served.Row.StartedAt) {
		return nil, nil
	}
	var before int
	after, allDay, err := s.allDayBPM(ctx, afterAt)
	if err != nil {
		return nil, err
	}
	ok := allDay
	if !ok {
		after, ok, err = s.recoveryBlockBPM(ctx, served, linked, afterAt)
	}
	if err == nil && !ok {
		after, ok, err = s.workoutBPM(ctx, served, linked, afterAt)
	}
	if err != nil || !ok {
		return nil, err
	}
	// A late strap start shifts the workout's own readings, so both readings
	// come from them when the all-day ones miss the later instant.
	ok = false
	if allDay {
		before, ok, err = s.allDayBPM(ctx, beforeAt)
	}
	if err == nil && !ok {
		before, ok, err = s.workoutBPM(ctx, served, linked, beforeAt)
	}
	if err != nil || !ok {
		return nil, err
	}
	return new(before - after), nil
}

// allDayBPM is the all-day high-resolution reading nearest to at, preferring
// 0x57 over 0x4C over 0x55 over 0x02 at one instant.
func (s *Store) allDayBPM(ctx context.Context, at time.Time) (int, bool, error) {
	rows, err := s.ListHighResolutionHeartRate(ctx,
		at.Add(-recovery.SampleReach), at.Add(recovery.SampleReach+time.Microsecond))
	if err != nil {
		return 0, false, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return hrSourceRank(rows[i].Source) < hrSourceRank(rows[j].Source)
	})
	samples := make([]recovery.Sample, 0, len(rows))
	for _, row := range rows {
		samples = append(samples, recovery.Sample{At: row.At, BPM: row.BPM})
	}
	bpm, ok := recovery.NearestBPM(samples, at)
	return bpm, ok, nil
}

// recoveryBlockStart is how long after the last workout sample a 0x46 block
// starts. The block carries on the next second, and the workout samples are
// stamped one second behind the all-day readings.
const recoveryBlockStart = 2 * time.Second

// recoveryBlockBPM is the reading nearest to at in the workout's own 0x46 block,
// which has no times. Its start is unknown, so it gives none, when the samples
// do not reach the strap record's end or the strap started late.
func (s *Store) recoveryBlockBPM(ctx context.Context, served ServedActivity, linked []recovery.Sample, at time.Time) (int, bool, error) {
	start, ok := served.StrapWorkoutStart()
	if !ok || len(linked) == 0 {
		return 0, false, nil
	}
	last, end := linked[len(linked)-1].At, served.OriginalEnd
	if served.StrapCopy != nil {
		end = served.StrapCopy.EndedAt
	}
	if last.Sub(end).Abs() > recovery.EndSlack {
		return 0, false, nil
	}
	late, err := s.strapStartedLate(ctx, served, last)
	if err != nil || late {
		return 0, false, err
	}
	payloads, err := s.q.ListRecoveryHRPayloads(ctx, binary.LittleEndian.AppendUint32(nil, uint32(start.Unix())))
	if err != nil {
		return 0, false, err
	}
	for _, payload := range payloads {
		block, ok := parse.RecoveryHR(payload, start)
		if !ok {
			continue
		}
		samples := make([]recovery.Sample, 0, len(block))
		for i, value := range block {
			if bpm := int(value); bpm >= health.MinPerSecondBPM && bpm <= health.MaxPerSecondBPM {
				samples = append(samples, recovery.Sample{
					At: last.Add(recoveryBlockStart + time.Duration(i)*time.Second), BPM: bpm,
				})
			}
		}
		bpm, ok := recovery.NearestBPM(samples, at)
		return bpm, ok, nil
	}
	return 0, false, nil
}

// workoutBPM is the workout's own reading nearest to at: the phone's, else the
// strap's.
func (s *Store) workoutBPM(ctx context.Context, served ServedActivity, linked []recovery.Sample, at time.Time) (int, bool, error) {
	if served.Origin == ActivityOriginPhone {
		workout, err := s.GetFinishedPhoneWorkoutByID(ctx, served.ID)
		if err != nil {
			return 0, false, err
		}
		if workout != nil {
			var samples []recovery.Sample
			for _, sample := range workout.Samples {
				if sample.HR != nil {
					samples = append(samples, recovery.Sample{At: sample.TS, BPM: *sample.HR})
				}
			}
			if bpm, ok := recovery.NearestBPM(samples, at); ok {
				return bpm, true, nil
			}
		}
	}
	if len(linked) == 0 {
		return 0, false, nil
	}
	late, err := s.strapStartedLate(ctx, served, linked[len(linked)-1].At)
	if err != nil || late {
		return 0, false, err
	}
	bpm, ok := recovery.NearestBPM(linked, at)
	return bpm, ok, nil
}

// strapStartedLate reports a strap that began after the start the phone gave
// it. Its samples then run early by the delay, so they end before the phone's
// workout and before the strap's own effect.
func (s *Store) strapStartedLate(ctx context.Context, served ServedActivity, lastSample time.Time) (bool, error) {
	if served.StrapCopy != nil && served.OriginalEnd.After(served.StrapCopy.EndedAt.Add(recovery.EndSlack)) {
		return true, nil
	}
	effects, err := s.recoveryEffectsBetween(ctx,
		lastSample.Add(recovery.EndSlack+time.Microsecond), lastSample.Add(recovery.StartWindow+recovery.EndSlack))
	return len(effects) > 0, err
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
