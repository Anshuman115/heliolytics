package store

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
)

var (
	ErrActivityNotFound     = errors.New("activity not found")
	ErrActivityInvalidRange = errors.New("activity range invalid")
	ErrActivityNotAuto      = errors.New("activity is not auto")
)

type ActivityEdit struct {
	ActivityID  string
	EditedStart *time.Time
	EditedEnd   *time.Time
	DeletedAt   *time.Time
	Kept        bool
	DismissedAt *time.Time
	UpdatedAt   time.Time
	// StrapCopyKept marks a phone workout deleted while its strap copy was
	// still an entry of its own. The strap copy stays listed.
	StrapCopyKept bool
}

type ManualWorkout struct {
	ID        string
	SportID   string
	StartedAt time.Time
	EndedAt   time.Time
}

type WorkoutSuggestion struct {
	ID    string
	Start time.Time
	End   time.Time
}

type activityOrigin struct {
	ID     string
	Kind   string
	Start  time.Time
	End    time.Time
	Source string
}

func activityEditOf(row db.ActivityEdit) ActivityEdit {
	return ActivityEdit{
		ActivityID:  row.ActivityID,
		EditedStart: tsTime(row.EditedStart),
		EditedEnd:   tsTime(row.EditedEnd),
		DeletedAt:   tsTime(row.DeletedAt),
		Kept:        row.Kept,
		DismissedAt: tsTime(row.DismissedAt),
		UpdatedAt:   row.UpdatedAt.Time,

		StrapCopyKept: row.StrapCopyKept,
	}
}

func manualWorkoutOf(row db.ManualWorkout) ManualWorkout {
	return ManualWorkout{
		ID:        row.ID,
		SportID:   row.SportID,
		StartedAt: row.StartedAt.Time.UTC(),
		EndedAt:   row.EndedAt.Time.UTC(),
	}
}

// Days returns every IST day the interval touches.
func (m ManualWorkout) Days() []time.Time {
	return activityDays(m.StartedAt, m.EndedAt)
}

func activityDays(start, end time.Time) []time.Time {
	first := health.DayOf(start)
	if !end.After(start) {
		return []time.Time{first}
	}
	last := health.DayOf(end.Add(-time.Nanosecond))
	days := make([]time.Time, 0, 2)
	for day := first; !day.After(last); day = day.AddDate(0, 0, 1) {
		days = append(days, day)
	}
	return days
}

func activityEditsByIDs(ctx context.Context, q *db.Queries, ids []string) (map[string]*ActivityEdit, error) {
	edits := make(map[string]*ActivityEdit, len(ids))
	if len(ids) == 0 {
		return edits, nil
	}
	rows, err := q.ListActivityEditsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		edit := activityEditOf(row.ActivityEdit)
		edits[edit.ActivityID] = &edit
	}
	return edits, nil
}

func getActivityEdit(ctx context.Context, q *db.Queries, id string) (*ActivityEdit, error) {
	row, err := q.GetActivityEdit(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	edit := activityEditOf(row.ActivityEdit)
	return &edit, nil
}

func getActivityOrigin(ctx context.Context, q *db.Queries, id string) (*activityOrigin, error) {
	ref, ok := ParseActivityID(id)
	if !ok {
		return nil, nil
	}
	switch ref.Origin {
	case ActivityOriginManual:
		row, err := q.GetManualWorkout(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		workout := manualWorkoutOf(row)
		return &activityOrigin{ID: id, Kind: health.KindWorkout, Start: workout.StartedAt,
			End: workout.EndedAt, Source: "manual"}, nil
	case ActivityOriginPhone:
		row, err := q.GetPhoneWorkoutByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		workout := row.PhoneWorkout
		if workout.State != "finished" || !workout.EndedAt.Valid {
			return nil, nil
		}
		return &activityOrigin{ID: id, Kind: health.KindWorkout, Start: workout.StartedAt.Time.UTC(),
			End: workout.EndedAt.Time.UTC(), Source: "phone"}, nil
	default:
		rows, err := q.ListActivitiesByStartSecond(ctx, db.ListActivitiesByStartSecondParams{
			Kind: ref.Kind, Unix: ref.Unix,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			row := activityRowOf(r.Activity)
			if activityIDOf(row.Kind, row.StartedAt) != id {
				continue
			}
			return &activityOrigin{ID: id, Kind: row.Kind, Start: row.StartedAt,
				End: row.EndedAt, Source: "strap"}, nil
		}
		return nil, nil
	}
}

func activityOriginAndEdit(ctx context.Context, q *db.Queries, id string) (*activityOrigin, *ActivityEdit, error) {
	origin, err := getActivityOrigin(ctx, q, id)
	if err != nil {
		return nil, nil, err
	}
	if origin == nil {
		return nil, nil, ErrActivityNotFound
	}
	if origin.Source == "strap" && origin.Kind == health.KindWorkout {
		joined, err := hasPhoneCopy(ctx, q, id, origin.Start)
		if err != nil {
			return nil, nil, err
		}
		if joined {
			return nil, nil, ErrActivityNotFound
		}
	}
	edit, err := getActivityEdit(ctx, q, id)
	if err != nil {
		return nil, nil, err
	}
	return origin, edit, nil
}

func activityServedDays(origin *activityOrigin, edit *ActivityEdit) []time.Time {
	start, end := origin.Start, origin.End
	if edit != nil && edit.EditedStart != nil && edit.EditedEnd != nil {
		start, end = *edit.EditedStart, *edit.EditedEnd
	}
	return activityDays(start, end)
}

// PutActivityEdit trims served bounds inside the original bounds and returns
// every IST day the old and new bounds touch.
func (t *Tx) PutActivityEdit(ctx context.Context, id string, start, end, now time.Time) ([]time.Time, error) {
	origin, edit, err := activityOriginAndEdit(ctx, t.q, id)
	if err != nil {
		return nil, err
	}
	if edit != nil && edit.DeletedAt != nil {
		return nil, ErrActivityNotFound
	}
	start, end = normInstant(start), normInstant(end)
	if !start.Before(end) || start.Before(origin.Start) || end.After(origin.End) {
		return nil, ErrActivityInvalidRange
	}
	days := uniqueDays(append(activityServedDays(origin, edit), activityDays(start, end)...))
	at := normInstant(now)
	if start.Equal(origin.Start) && end.Equal(origin.End) {
		if edit != nil {
			if err := t.q.ClearActivityEditBounds(ctx, db.ClearActivityEditBoundsParams{
				ActivityID: id, UpdatedAt: tsAt(at),
			}); err != nil {
				return nil, err
			}
			if edit.DeletedAt == nil && !edit.Kept && edit.DismissedAt == nil {
				if err := t.q.DeleteActivityEdit(ctx, id); err != nil {
					return nil, err
				}
			}
		}
		return days, nil
	}
	if err := t.q.SetActivityEditBounds(ctx, db.SetActivityEditBoundsParams{
		ActivityID:  id,
		EditedStart: tsAt(start),
		EditedEnd:   tsAt(end),
		UpdatedAt:   tsAt(at),
	}); err != nil {
		return nil, err
	}
	return days, nil
}

// DeleteActivity soft deletes an activity; a repeated delete keeps deleted_at.
func (t *Tx) DeleteActivity(ctx context.Context, id string, now time.Time) ([]time.Time, error) {
	origin, edit, err := activityOriginAndEdit(ctx, t.q, id)
	if err != nil {
		return nil, err
	}
	if edit == nil || edit.DeletedAt == nil {
		at := normInstant(now)
		if err := t.q.MarkActivityDeleted(ctx, db.MarkActivityDeletedParams{
			ActivityID: id, DeletedAt: tsAt(at), UpdatedAt: tsAt(at),
		}); err != nil {
			return nil, err
		}
	}
	return activityServedDays(origin, edit), nil
}

// RestoreActivity clears a soft delete and its edit row when nothing else is stored.
func (t *Tx) RestoreActivity(ctx context.Context, id string, now time.Time) ([]time.Time, error) {
	origin, edit, err := activityOriginAndEdit(ctx, t.q, id)
	if err != nil {
		return nil, err
	}
	if edit == nil || edit.DeletedAt == nil {
		return activityServedDays(origin, edit), nil
	}
	at := normInstant(now)
	if err := t.q.ClearActivityDeleted(ctx, db.ClearActivityDeletedParams{
		ActivityID: id, UpdatedAt: tsAt(at),
	}); err != nil {
		return nil, err
	}
	if edit.EditedStart == nil && !edit.Kept && edit.DismissedAt == nil {
		if err := t.q.DeleteActivityEdit(ctx, id); err != nil {
			return nil, err
		}
	}
	return activityServedDays(origin, edit), nil
}

// KeepActivity marks an auto activity as a kept workout.
func (t *Tx) KeepActivity(ctx context.Context, id string, now time.Time) ([]time.Time, error) {
	origin, edit, err := activityOriginAndEdit(ctx, t.q, id)
	if err != nil {
		return nil, err
	}
	if edit != nil && edit.DeletedAt != nil {
		return nil, ErrActivityNotFound
	}
	if origin.Kind != health.KindAuto {
		return nil, ErrActivityNotAuto
	}
	if edit == nil || !edit.Kept {
		at := normInstant(now)
		if err := t.q.MarkActivityKept(ctx, db.MarkActivityKeptParams{
			ActivityID: id, UpdatedAt: tsAt(at),
		}); err != nil {
			return nil, err
		}
	}
	return activityServedDays(origin, edit), nil
}

func (t *Tx) DismissWorkoutSuggestion(ctx context.Context, id string, now time.Time) error {
	if _, edit, err := activityOriginAndEdit(ctx, t.q, id); err != nil {
		return err
	} else if edit != nil && edit.DismissedAt != nil {
		return nil
	}
	at := normInstant(now)
	return t.q.MarkActivityDismissed(ctx, db.MarkActivityDismissedParams{
		ActivityID: id, DismissedAt: tsAt(at), UpdatedAt: tsAt(at),
	})
}

func (t *Tx) InsertManualWorkout(ctx context.Context, workout ManualWorkout) error {
	workout.StartedAt, workout.EndedAt = normInstant(workout.StartedAt), normInstant(workout.EndedAt)
	return t.q.InsertManualWorkout(ctx, db.InsertManualWorkoutParams{
		ID: workout.ID, SportID: workout.SportID,
		StartedAt: tsAt(workout.StartedAt), EndedAt: tsAt(workout.EndedAt),
	})
}

func (s *Store) ListWorkoutSuggestions(ctx context.Context, now time.Time) ([]WorkoutSuggestion, error) {
	today := health.DayOf(now)
	first := today.AddDate(0, 0, -6)
	served, err := s.ListServedActivities(ctx, first, nextDay(today))
	if err != nil {
		return nil, err
	}
	out := make([]WorkoutSuggestion, 0)
	for _, activity := range served {
		if activity.Origin != ActivityOriginStrap || activity.OriginalKind != health.KindAuto {
			continue
		}
		if activity.Edit != nil && (activity.Edit.Kept || activity.Edit.DismissedAt != nil) {
			continue
		}
		day := health.DayOf(activity.Row.StartedAt)
		if day.Before(first) || day.After(today) {
			continue
		}
		out = append(out, WorkoutSuggestion{
			ID: activity.ID, Start: activity.Row.StartedAt, End: activity.Row.EndedAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.After(out[j].Start)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func listManualWorkouts(ctx context.Context, q *db.Queries) ([]ManualWorkout, error) {
	rows, err := q.ListManualWorkouts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ManualWorkout, 0, len(rows))
	for _, row := range rows {
		out = append(out, manualWorkoutOf(row))
	}
	return out, nil
}

func (s *Store) ListManualWorkouts(ctx context.Context) ([]ManualWorkout, error) {
	return listManualWorkouts(ctx, s.q)
}

func (t *Tx) ListManualWorkouts(ctx context.Context) ([]ManualWorkout, error) {
	return listManualWorkouts(ctx, t.q)
}

func (t *Tx) PutManualWorkoutRow(ctx context.Context, workout ManualWorkout) error {
	workout.StartedAt, workout.EndedAt = normInstant(workout.StartedAt), normInstant(workout.EndedAt)
	return t.q.PutManualWorkoutRow(ctx, db.PutManualWorkoutRowParams{
		ID: workout.ID, SportID: workout.SportID,
		StartedAt: tsAt(workout.StartedAt), EndedAt: tsAt(workout.EndedAt),
	})
}

func listActivityEdits(ctx context.Context, q *db.Queries) ([]ActivityEdit, error) {
	rows, err := q.ListActivityEdits(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ActivityEdit, 0, len(rows))
	for _, row := range rows {
		out = append(out, activityEditOf(row.ActivityEdit))
	}
	return out, nil
}

func (s *Store) ListActivityEdits(ctx context.Context) ([]ActivityEdit, error) {
	return listActivityEdits(ctx, s.q)
}

func (t *Tx) ListActivityEdits(ctx context.Context) ([]ActivityEdit, error) {
	return listActivityEdits(ctx, t.q)
}

func (t *Tx) PutActivityEditRow(ctx context.Context, edit ActivityEdit) error {
	return t.q.PutActivityEditRow(ctx, db.PutActivityEditRowParams{
		ActivityID:  edit.ActivityID,
		EditedStart: tsPtr(edit.EditedStart),
		EditedEnd:   tsPtr(edit.EditedEnd),
		DeletedAt:   tsPtr(edit.DeletedAt),
		Kept:        edit.Kept,
		DismissedAt: tsPtr(edit.DismissedAt),
		UpdatedAt:   tsAt(edit.UpdatedAt),

		StrapCopyKept: edit.StrapCopyKept,
	})
}
