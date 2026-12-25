package store

import (
	"cmp"
	"context"
	"slices"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

const workoutCopyTolerance = 2 * time.Second

// workoutCopies are the strap activities and finished phone workouts around a
// window, with the strap copy of each phone workout that has one, by phone id.
type workoutCopies struct {
	straps []health.ActivityRow
	phones []db.ListFinishedPhoneWorkoutsOverlappingRow
	joined map[string]health.ActivityRow
}

// readWorkoutCopies reads past both window edges, so that a workout is joined
// the same way whichever of its copies the window holds.
func readWorkoutCopies(ctx context.Context, q *db.Queries, from, to time.Time) (workoutCopies, error) {
	const margin = 2 * workoutCopyTolerance
	out, err := readActivityRows(ctx, q, from.Add(-margin), to.Add(margin))
	if err != nil {
		return workoutCopies{}, err
	}
	// A workout that began before the window can have a copy that ended before it.
	if earliest := out.earliestStart(from); earliest.Before(from) {
		if out, err = readActivityRows(ctx, q, earliest.Add(-margin), to.Add(margin)); err != nil {
			return workoutCopies{}, err
		}
	}
	out.join()
	return out, nil
}

func readActivityRows(ctx context.Context, q *db.Queries, from, to time.Time) (workoutCopies, error) {
	straps, err := q.ListActivitiesOverlapping(ctx, db.ListActivitiesOverlappingParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return workoutCopies{}, err
	}
	out := workoutCopies{straps: make([]health.ActivityRow, len(straps))}
	for i, r := range straps {
		out.straps[i] = activityRowOf(r.Activity)
	}
	out.phones, err = q.ListFinishedPhoneWorkoutsOverlapping(ctx,
		db.ListFinishedPhoneWorkoutsOverlappingParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	return out, err
}

// earliestStart is the first start among the rows, or before when none is earlier.
func (c *workoutCopies) earliestStart(before time.Time) time.Time {
	if len(c.straps) > 0 {
		before = health.Earlier(before, c.straps[0].StartedAt)
	}
	if len(c.phones) > 0 {
		before = health.Earlier(before, c.phones[0].StartedAt.Time)
	}
	return before
}

// join pairs each strap workout with at most one phone workout whose original
// start is within the tolerance: the nearest first, ties to the earlier start.
func (c *workoutCopies) join() {
	type pair struct {
		strap, phone int
		gap          time.Duration
	}
	var pairs []pair
	for s, strap := range c.straps {
		if strap.Kind != health.KindWorkout {
			continue
		}
		first := sort.Search(len(c.phones), func(i int) bool {
			return !c.phones[i].StartedAt.Time.Before(strap.StartedAt.Add(-workoutCopyTolerance))
		})
		for p := first; p < len(c.phones); p++ {
			gap := c.phones[p].StartedAt.Time.Sub(strap.StartedAt)
			if gap > workoutCopyTolerance {
				break
			}
			pairs = append(pairs, pair{strap: s, phone: p, gap: gap.Abs()})
		}
	}
	slices.SortStableFunc(pairs, func(a, b pair) int { return cmp.Compare(a.gap, b.gap) })
	c.joined = make(map[string]health.ActivityRow, len(pairs))
	taken := make(map[int]bool, len(pairs))
	for _, p := range pairs {
		id := c.phones[p.phone].ID
		if _, ok := c.joined[id]; ok || taken[p.strap] {
			continue
		}
		c.joined[id], taken[p.strap] = c.straps[p.strap], true
	}
}

// joinedStrapIDs are the strap activity ids that a phone workout stands for.
func (c *workoutCopies) joinedStrapIDs() map[string]bool {
	out := make(map[string]bool, len(c.joined))
	for _, strap := range c.joined {
		out[activityIDOf(strap.Kind, strap.StartedAt)] = true
	}
	return out
}

// hasPhoneCopy reports whether a phone workout stands for the strap workout.
func hasPhoneCopy(ctx context.Context, q *db.Queries, id string, startedAt time.Time) (bool, error) {
	copies, err := readWorkoutCopies(ctx, q, startedAt, startedAt.Add(time.Microsecond))
	if err != nil {
		return false, err
	}
	return copies.joinedStrapIDs()[id], nil
}

// takeStrapCopy gives a phone workout the figures it lacks from its strap copy.
func (a *ServedActivity) takeStrapCopy(strap health.ActivityRow) {
	a.StrapCopy = &strap
	row := &a.Row
	row.AerobicTE, row.Calories = strap.AerobicTE, strap.Calories
	row.HasDetail = row.HasDetail || strap.HasDetail
	if row.Steps == nil {
		row.Steps = strap.Steps
	}
	if row.AvgHR == nil {
		row.AvgHR, row.MaxHR, row.MinHR = strap.AvgHR, strap.MaxHR, strap.MinHR
	}
}

// StrapRow is the strap record behind an activity: a strap activity's own row,
// or a phone workout's strap copy inside the phone's trim.
func (a ServedActivity) StrapRow() (health.ActivityRow, bool) {
	if a.Origin == ActivityOriginStrap {
		return a.Row, true
	}
	if a.StrapCopy == nil {
		return health.ActivityRow{}, false
	}
	row := *a.StrapCopy
	if a.Edit != nil && a.Edit.EditedStart != nil && a.Edit.EditedEnd != nil {
		row.StartedAt = health.Later(row.StartedAt, *a.Edit.EditedStart)
		row.EndedAt = health.Earlier(row.EndedAt, *a.Edit.EditedEnd)
	}
	return row, true
}

// StrapWorkoutStart is the start the strap's workout samples are stored under.
func (a ServedActivity) StrapWorkoutStart() (time.Time, bool) {
	if a.StrapCopy != nil {
		return a.StrapCopy.StartedAt.UTC(), true
	}
	if a.Origin == ActivityOriginStrap && a.OriginalKind == health.KindWorkout {
		return a.OriginalStart, true
	}
	return time.Time{}, false
}
