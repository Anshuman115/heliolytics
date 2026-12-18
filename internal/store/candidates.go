package store

import (
	"context"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

type candidate[R any] struct {
	row        R
	sessionID  string
	observedAt time.Time
}

// candidateTable describes an interval table whose canonical rows are the
// non-overlapping winners among every session's stored candidates.
type candidateTable[R any] struct {
	noun      string
	table     string
	normalize func(R) (R, error)
	span      func(R) health.InstantInterval
	day       func(R) time.Time
	equal     func(a, b R) bool
	bySession func(context.Context, *db.Queries, string) ([]R, error)
	insert    func(context.Context, *db.Queries, []R, string, time.Time) error
	observed  func(context.Context, *db.Queries, time.Time, time.Time) ([]candidate[R], error)
	current   func(context.Context, *db.Queries, time.Time, time.Time) ([]candidate[R], error)
	deleteIn  func(context.Context, *db.Queries, []pgtype.Timestamptz) error
	upsert    func(context.Context, *db.Queries, candidate[R]) error
	reconcile func(context.Context, *db.Queries, []R, *mutationBuilder) error
}

// writeCandidates records this session's candidates, then reconciles every
// affected overlap component. A retried envelope must carry the stored set.
func writeCandidates[R any](ctx context.Context, q *db.Queries, t candidateTable[R], rows []R,
	sessionID string, observedAt time.Time, retry bool, b *mutationBuilder) error {
	normalized := make([]R, 0, len(rows))
	for _, r := range rows {
		n, err := t.normalize(r)
		if err != nil {
			return err
		}
		normalized = append(normalized, n)
	}
	sort.Slice(normalized, func(i, j int) bool {
		return t.span(normalized[i]).From.Before(t.span(normalized[j]).From)
	})
	if err := validateBatch(normalized, t.span, t.equal, t.table); err != nil {
		return err
	}

	stored, err := t.bySession(ctx, q, sessionID)
	if err != nil {
		return err
	}
	if len(stored) > 0 {
		if len(stored) != len(normalized) {
			return conflict("stored " + t.noun + " candidates differ from the retried candidates")
		}
		for i := range stored {
			if !t.equal(stored[i], normalized[i]) {
				return conflict("stored " + t.noun + " candidate differs from the retried candidate")
			}
		}
		return nil
	}
	if len(normalized) == 0 {
		return nil
	}
	if retry {
		return conflict("stored " + t.noun + " candidates differ from the retried candidates")
	}
	if err := t.insert(ctx, q, normalized, sessionID, observedAt); err != nil {
		return err
	}
	if t.reconcile != nil {
		return t.reconcile(ctx, q, normalized, b)
	}
	seeds := make([]health.InstantInterval, 0, len(normalized))
	for _, r := range normalized {
		seeds = append(seeds, t.span(r))
	}
	return reconcileComponents(ctx, q, t, seeds, b)
}

// validateBatch requires start-sorted rows that neither repeat nor overlap.
func validateBatch[R any](rows []R, span func(R) health.InstantInterval, equal func(a, b R) bool,
	table string) error {
	for i := 1; i < len(rows); i++ {
		prev, cur := span(rows[i-1]), span(rows[i])
		if prev.From.Equal(cur.From) {
			if !equal(rows[i-1], rows[i]) {
				return invalidRow(table, "conflicting candidates share one start instant")
			}
			return invalidRow(table, "duplicate candidate start instant")
		}
		if cur.From.Before(prev.To) {
			return invalidRow(table, "candidates within one session overlap")
		}
	}
	return nil
}

func reconcileComponents[R any](ctx context.Context, q *db.Queries, t candidateTable[R],
	seeds []health.InstantInterval, b *mutationBuilder) error {
	components := mergeIntervals(seeds)
	for {
		grew := false
		next := make([]health.InstantInterval, 0, len(components))
		for _, c := range components {
			overlapping, err := t.observed(ctx, q, c.From, c.To)
			if err != nil {
				return err
			}
			from, to := c.From, c.To
			for _, o := range overlapping {
				s := t.span(o.row)
				if s.From.Before(from) {
					from = s.From
				}
				if s.To.After(to) {
					to = s.To
				}
			}
			if from.Before(c.From) || to.After(c.To) {
				grew = true
			}
			next = append(next, health.InstantInterval{From: from, To: to})
		}
		components = mergeIntervals(next)
		if !grew {
			break
		}
	}
	for _, c := range components {
		if err := applyWinners(ctx, q, t, c.From, c.To, b); err != nil {
			return err
		}
	}
	return nil
}

func applyWinners[R any](ctx context.Context, q *db.Queries, t candidateTable[R], from, to time.Time,
	b *mutationBuilder) error {
	candidates, err := t.observed(ctx, q, from, to)
	if err != nil {
		return err
	}
	winners := selectWinners(t, candidates)
	currentRows, err := t.current(ctx, q, from, to)
	if err != nil {
		return err
	}
	current := make(map[int64]candidate[R], len(currentRows))
	for _, c := range currentRows {
		current[t.span(c.row).From.UnixNano()] = c
	}
	winnerByStart := make(map[int64]struct{}, len(winners))
	for _, w := range winners {
		winnerByStart[t.span(w.row).From.UnixNano()] = struct{}{}
	}
	touch := func(r R) {
		s := t.span(r)
		b.addDay(t.day(r))
		b.addSpan(s.From, s.To)
	}

	deleteKeys := make([]pgtype.Timestamptz, 0, len(current))
	for start, c := range current {
		if _, keep := winnerByStart[start]; keep {
			continue
		}
		deleteKeys = append(deleteKeys, tsAt(t.span(c.row).From))
		touch(c.row)
	}
	if len(deleteKeys) > 0 {
		if err := t.deleteIn(ctx, q, deleteKeys); err != nil {
			return err
		}
	}

	for _, w := range winners {
		prior, exists := current[t.span(w.row).From.UnixNano()]
		same := exists && t.equal(prior.row, w.row)
		if same && cmpTuple(w.observedAt, w.sessionID, prior.observedAt, prior.sessionID) <= 0 {
			continue
		}
		if !same {
			touch(w.row)
			if exists {
				touch(prior.row)
			}
		}
		if err := t.upsert(ctx, q, w); err != nil {
			return err
		}
	}
	return nil
}

// selectWinners keeps the newest observation tuple of each overlapping set,
// breaking ties by earlier start and then earlier end.
func selectWinners[R any](t candidateTable[R], candidates []candidate[R]) []candidate[R] {
	ordered := make([]candidate[R], len(candidates))
	copy(ordered, candidates)
	sort.Slice(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if c := cmpTuple(a.observedAt, a.sessionID, b.observedAt, b.sessionID); c != 0 {
			return c > 0
		}
		as, bs := t.span(a.row), t.span(b.row)
		if !as.From.Equal(bs.From) {
			return as.From.Before(bs.From)
		}
		return as.To.Before(bs.To)
	})
	winners := make([]candidate[R], 0, len(ordered))
	for _, c := range ordered {
		s := t.span(c.row)
		blocked := false
		for _, w := range winners {
			ws := t.span(w.row)
			if s.From.Before(ws.To) && s.To.After(ws.From) {
				blocked = true
				break
			}
		}
		if !blocked {
			winners = append(winners, c)
		}
	}
	return winners
}

func sleepSpan(r health.SleepRow) health.InstantInterval {
	return health.InstantInterval{From: r.StartedAt, To: r.EndedAt}
}

func reconcileSleepDays(ctx context.Context, q *db.Queries, rows []health.SleepRow,
	b *mutationBuilder) error {
	seen := make(map[int64]struct{})
	for _, r := range rows {
		day := health.DayOf(r.DayKey)
		key := day.UnixNano()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if err := reconcileSleepDay(ctx, q, day, b); err != nil {
			return err
		}
	}
	return nil
}

func reconcileSleepDay(ctx context.Context, q *db.Queries, day time.Time, b *mutationBuilder) error {
	observations, err := q.ListSleepObservationsByDay(ctx, pgDate(day))
	if err != nil {
		return err
	}
	if len(observations) == 0 {
		return nil
	}
	bestAt := observations[0].SleepObservation.ObservedAt.Time
	bestSession := observations[0].SleepObservation.SessionID
	for _, r := range observations[1:] {
		obs := r.SleepObservation
		if cmpTuple(obs.ObservedAt.Time, obs.SessionID, bestAt, bestSession) > 0 {
			bestAt, bestSession = obs.ObservedAt.Time, obs.SessionID
		}
	}
	var winners []candidate[health.SleepRow]
	for _, r := range observations {
		obs := r.SleepObservation
		if obs.SessionID != bestSession || !obs.ObservedAt.Time.Equal(bestAt) {
			continue
		}
		row, err := sleepRowOf(db.SleepSession(obs))
		if err != nil {
			return err
		}
		winners = append(winners, candidate[health.SleepRow]{
			row: row, sessionID: obs.SessionID, observedAt: obs.ObservedAt.Time,
		})
	}
	sort.Slice(winners, func(i, j int) bool { return winners[i].row.StartedAt.Before(winners[j].row.StartedAt) })

	currentRows, err := q.ListSleepSessionsByDay(ctx, pgDate(day))
	if err != nil {
		return err
	}
	current := make(map[int64]candidate[health.SleepRow], len(currentRows))
	for _, r := range currentRows {
		row, err := sleepRowOf(r.SleepSession)
		if err != nil {
			return err
		}
		current[normInstant(row.StartedAt).UnixNano()] = candidate[health.SleepRow]{
			row: row, sessionID: r.SleepSession.SessionID, observedAt: r.SleepSession.ObservedAt.Time,
		}
	}
	starts := make([]pgtype.Timestamptz, 0, len(winners))
	for _, w := range winners {
		starts = append(starts, tsAt(normInstant(w.row.StartedAt)))
	}
	if len(starts) > 0 {
		existing, err := q.ListSleepSessionsByStarts(ctx, starts)
		if err != nil {
			return err
		}
		for _, r := range existing {
			row, err := sleepRowOf(r.SleepSession)
			if err != nil {
				return err
			}
			current[normInstant(row.StartedAt).UnixNano()] = candidate[health.SleepRow]{
				row: row, sessionID: r.SleepSession.SessionID, observedAt: r.SleepSession.ObservedAt.Time,
			}
		}
	}
	winnerByStart := make(map[int64]struct{}, len(winners))
	for _, w := range winners {
		winnerByStart[normInstant(w.row.StartedAt).UnixNano()] = struct{}{}
	}
	touch := func(r health.SleepRow) {
		b.addDay(health.DayOf(r.DayKey))
		b.addSpan(r.StartedAt, r.EndedAt)
	}
	deleteKeys := make([]pgtype.Timestamptz, 0, len(current))
	for start, c := range current {
		if _, keep := winnerByStart[start]; keep {
			continue
		}
		deleteKeys = append(deleteKeys, tsAt(normInstant(c.row.StartedAt)))
		touch(c.row)
	}
	if len(deleteKeys) > 0 {
		if err := q.DeleteSleepSessionsIn(ctx, deleteKeys); err != nil {
			return err
		}
	}
	for _, w := range winners {
		start := normInstant(w.row.StartedAt).UnixNano()
		prior, exists := current[start]
		same := exists && sleepRowsEqual(prior.row, w.row)
		if !same {
			touch(w.row)
			if exists {
				touch(prior.row)
			}
		} else if cmpTuple(w.observedAt, w.sessionID, prior.observedAt, prior.sessionID) <= 0 {
			continue
		}
		if err := upsertSleepSession(ctx, q, w); err != nil {
			return err
		}
	}
	return nil
}

func upsertSleepSession(ctx context.Context, q *db.Queries, w candidate[health.SleepRow]) error {
	stages, err := encodeSleepStages(w.row.Stages)
	if err != nil {
		return err
	}
	return q.UpsertSleepSession(ctx, db.UpsertSleepSessionParams{
		StartedAt:       tsAt(w.row.StartedAt),
		EndedAt:         tsAt(w.row.EndedAt),
		DayKey:          pgDate(w.row.DayKey),
		IsNap:           w.row.IsNap,
		Score:           int2Ptr(w.row.Score),
		TotalMins:       int16(w.row.TotalMins),
		DeepMins:        int16(w.row.DeepMins),
		RemMins:         int16(w.row.RemMins),
		LightMins:       int16(w.row.LightMins),
		WakeMins:        int16(w.row.WakeMins),
		Stages:          stages,
		StagesTruncated: w.row.StagesTruncated,
		ObservedAt:      tsAt(w.observedAt),
		SessionID:       w.sessionID,
	})
}

func activitySpan(r health.ActivityRow) health.InstantInterval {
	return health.InstantInterval{From: r.StartedAt, To: r.EndedAt}
}

var sleepTable = candidateTable[health.SleepRow]{
	noun:  "sleep",
	table: "sleep_observations",
	normalize: func(r health.SleepRow) (health.SleepRow, error) {
		if err := validateSleepRow(r); err != nil {
			return r, err
		}
		r.StartedAt = normInstant(r.StartedAt)
		r.EndedAt = normInstant(r.EndedAt)
		r.DayKey = health.DayOf(r.DayKey)
		return r, nil
	},
	span:  sleepSpan,
	equal: sleepRowsEqual,
	bySession: func(ctx context.Context, q *db.Queries, sessionID string) ([]health.SleepRow, error) {
		rows, err := q.ListSleepObservationsBySession(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		out := make([]health.SleepRow, 0, len(rows))
		for _, r := range rows {
			row, err := sleepRowOf(db.SleepSession(r.SleepObservation))
			if err != nil {
				return nil, err
			}
			out = append(out, row)
		}
		return out, nil
	},
	insert:    insertSleepObservations,
	reconcile: reconcileSleepDays,
}

var workoutTable = candidateTable[health.ActivityRow]{
	noun:  "workout",
	table: "workout_observations",
	normalize: func(r health.ActivityRow) (health.ActivityRow, error) {
		return normalizeActivityRow(r, "workout_observations", health.KindWorkout)
	},
	span:  activitySpan,
	day:   func(r health.ActivityRow) time.Time { return health.DayOf(r.StartedAt) },
	equal: activityRowsEqual,
	bySession: func(ctx context.Context, q *db.Queries, sessionID string) ([]health.ActivityRow, error) {
		rows, err := q.ListWorkoutObservationsBySession(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		out := make([]health.ActivityRow, 0, len(rows))
		for _, r := range rows {
			out = append(out, activityRowOf(db.Activity(r.WorkoutObservation)))
		}
		return out, nil
	},
	insert: insertWorkoutObservations,
	observed: func(ctx context.Context, q *db.Queries, from, to time.Time) ([]candidate[health.ActivityRow], error) {
		rows, err := q.ListWorkoutObservationsOverlapping(ctx, db.ListWorkoutObservationsOverlappingParams{
			FromAt: tsAt(from), ToAt: tsAt(to),
		})
		if err != nil {
			return nil, err
		}
		out := make([]candidate[health.ActivityRow], 0, len(rows))
		for _, r := range rows {
			a := db.Activity(r.WorkoutObservation)
			out = append(out, candidate[health.ActivityRow]{activityRowOf(a), a.SessionID, a.ObservedAt.Time})
		}
		return out, nil
	},
	current: func(ctx context.Context, q *db.Queries, from, to time.Time) ([]candidate[health.ActivityRow], error) {
		rows, err := q.ListWorkoutSessionsOverlapping(ctx, db.ListWorkoutSessionsOverlappingParams{
			FromAt: tsAt(from), ToAt: tsAt(to),
		})
		if err != nil {
			return nil, err
		}
		out := make([]candidate[health.ActivityRow], 0, len(rows))
		for _, r := range rows {
			a := r.Activity
			out = append(out, candidate[health.ActivityRow]{activityRowOf(a), a.SessionID, a.ObservedAt.Time})
		}
		return out, nil
	},
	deleteIn: func(ctx context.Context, q *db.Queries, keys []pgtype.Timestamptz) error {
		if err := q.UnlinkWorkoutHRSamplesAt(ctx, keys); err != nil {
			return err
		}
		return q.DeleteWorkoutSessionsIn(ctx, keys)
	},
	upsert: func(ctx context.Context, q *db.Queries, w candidate[health.ActivityRow]) error {
		return q.UpsertWorkoutSession(ctx, db.UpsertWorkoutSessionParams{
			StartedAt:         tsAt(w.row.StartedAt),
			EndedAt:           tsAt(w.row.EndedAt),
			SportType:         int16(w.row.SportType),
			SportName:         w.row.SportName,
			Calories:          int2Ptr(w.row.Calories),
			AvgHr:             int2Ptr(w.row.AvgHR),
			MaxHr:             int2Ptr(w.row.MaxHR),
			MinHr:             int2Ptr(w.row.MinHR),
			Steps:             int4Ptr(w.row.Steps),
			HasDetail:         w.row.HasDetail,
			ObservedAt:        tsAt(w.observedAt),
			SessionID:         w.sessionID,
			TrackID:           int8Ptr(w.row.TrackID),
			SportSubtype:      int2Ptr(w.row.SportSubtype),
			ExerciseDurationS: int4Ptr(w.row.ExerciseDurationS),
			TotalDurationS:    int4Ptr(w.row.TotalDurationS),
			AerobicTe:         float4Ptr(w.row.AerobicTE),
			AnaerobicTe:       float4Ptr(w.row.AnaerobicTE),
			TrainingLoad:      int8Ptr(w.row.TrainingLoad),
			Vo2maxRaw:         int8Ptr(w.row.VO2MaxRaw),
		})
	},
}
