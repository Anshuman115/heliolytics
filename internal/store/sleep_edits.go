package store

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrSleepNotFound       = errors.New("sleep session not found")
	ErrSleepInvalidRange   = errors.New("sleep range invalid")
	ErrSleepRestoreExpired = errors.New("sleep restore expired")
)

const sleepRestoreWindow = 7 * 24 * time.Hour

type SleepEdit struct {
	ID          string
	EditedStart *time.Time
	EditedEnd   *time.Time
	DeletedAt   *time.Time
	UpdatedAt   time.Time
}

type SleepView struct {
	ID        string
	Row       health.SleepRow
	Original  health.SleepRow
	Edited    bool
	DeletedAt *time.Time
}

func (v SleepView) RestoreUntil() *time.Time {
	if v.DeletedAt == nil {
		return nil
	}
	until := v.DeletedAt.Add(sleepRestoreWindow)
	return &until
}

func sleepEditOf(row db.SleepEdit) SleepEdit {
	return SleepEdit{
		ID:          row.ID,
		EditedStart: tsTime(row.EditedStart),
		EditedEnd:   tsTime(row.EditedEnd),
		DeletedAt:   tsTime(row.DeletedAt),
		UpdatedAt:   row.UpdatedAt.Time,
	}
}

func tsPtr(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return tsAt(*t)
}

// sleepViewOf applies one edit row to the strap row. Every sleep read goes
// through it so the API and the rollup agree.
func sleepViewOf(row health.SleepRow, edit *SleepEdit) SleepView {
	view := SleepView{
		ID:       health.SleepSessionID(row, row.IsNap),
		Row:      row,
		Original: row,
	}
	if edit != nil {
		view.DeletedAt = edit.DeletedAt
		if edit.EditedStart != nil && edit.EditedEnd != nil {
			view.Edited = true
			start, end := *edit.EditedStart, *edit.EditedEnd
			view.Row.StartedAt = start
			view.Row.EndedAt = end
			view.Row.Score = nil
			if len(row.Stages) > 0 {
				view.Row.Stages = clipSleepStages(row.Stages, start, end)
				deep, rem, light, wake := sleepStageMinutes(view.Row.Stages)
				view.Row.DeepMins = deep
				view.Row.RemMins = rem
				view.Row.LightMins = light
				view.Row.WakeMins = wake
				view.Row.TotalMins = deep + rem + light
			}
		}
	}
	if view.Row.IsNap {
		view.Row.Score = nil
	}
	return view
}

func clipSleepStages(stages []health.SleepStagePoint, start, end time.Time) []health.SleepStagePoint {
	out := make([]health.SleepStagePoint, 0, len(stages))
	for _, stage := range stages {
		from := stage.Start
		if from.Before(start) {
			from = start
		}
		to := stage.End
		if to.After(end) {
			to = end
		}
		if !to.After(from) {
			continue
		}
		out = append(out, health.SleepStagePoint{Start: from, End: to, Type: stage.Type})
	}
	return out
}

func sleepStageMinutes(stages []health.SleepStagePoint) (deep, rem, light, wake int) {
	var deepDur, remDur, lightDur, wakeDur time.Duration
	for _, stage := range stages {
		dur := stage.End.Sub(stage.Start)
		switch stage.Type {
		case 4:
			lightDur += dur
		case 5:
			deepDur += dur
		case 7:
			wakeDur += dur
		case 8:
			remDur += dur
		}
	}
	return int(deepDur / time.Minute), int(remDur / time.Minute),
		int(lightDur / time.Minute), int(wakeDur / time.Minute)
}

func listSleepViews(ctx context.Context, q *db.Queries, fromDay, toDay time.Time) ([]SleepView, error) {
	rows, err := q.ListSleepSessions(ctx, db.ListSleepSessionsParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	sessions := make([]health.SleepRow, 0, len(rows))
	for _, r := range rows {
		row, err := sleepRowOf(r.SleepSession)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, row)
	}
	return applySleepEdits(ctx, q, sessions)
}

func listSleepViewsOverlapping(ctx context.Context, q *db.Queries, from, to time.Time) ([]SleepView, error) {
	rows, err := q.ListSleepSessionsOverlapping(ctx, db.ListSleepSessionsOverlappingParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	sessions := make([]health.SleepRow, 0, len(rows))
	for _, r := range rows {
		row, err := sleepRowOf(r.SleepSession)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, row)
	}
	return applySleepEdits(ctx, q, sessions)
}

func applySleepEdits(ctx context.Context, q *db.Queries, sessions []health.SleepRow) ([]SleepView, error) {
	ids := make([]string, 0, len(sessions))
	for _, row := range sessions {
		ids = append(ids, health.SleepSessionID(row, row.IsNap))
	}
	edits := make(map[string]*SleepEdit, len(ids))
	if len(ids) > 0 {
		editRows, err := q.ListSleepEditsByIDs(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, r := range editRows {
			edit := sleepEditOf(r.SleepEdit)
			edits[edit.ID] = &edit
		}
	}
	views := make([]SleepView, 0, len(sessions))
	for _, row := range sessions {
		id := health.SleepSessionID(row, row.IsNap)
		views = append(views, sleepViewOf(row, edits[id]))
	}
	return views, nil
}

func getSleepEdit(ctx context.Context, q *db.Queries, id string) (*SleepEdit, error) {
	row, err := q.GetSleepEdit(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	edit := sleepEditOf(row.SleepEdit)
	return &edit, nil
}

func getSleepSession(ctx context.Context, q *db.Queries, id string) (*health.SleepRow, error) {
	_, _, start, ok := health.ParseSleepSessionID(id)
	if !ok {
		return nil, nil
	}
	row, err := q.GetSleepSessionByStart(ctx, tsAt(start))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	original, err := sleepRowOf(row.SleepSession)
	if err != nil {
		return nil, err
	}
	if health.SleepSessionID(original, original.IsNap) != id {
		return nil, nil
	}
	return &original, nil
}

func getSleepView(ctx context.Context, q *db.Queries, id string) (*SleepView, error) {
	original, err := getSleepSession(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if original == nil {
		return nil, nil
	}
	edit, err := getSleepEdit(ctx, q, id)
	if err != nil {
		return nil, err
	}
	view := sleepViewOf(*original, edit)
	return &view, nil
}

func (s *Store) GetSleepView(ctx context.Context, id string) (*SleepView, error) {
	return getSleepView(ctx, s.q, id)
}

func (t *Tx) GetSleepView(ctx context.Context, id string) (*SleepView, error) {
	return getSleepView(ctx, t.q, id)
}

func (s *Store) ListDeletedSleep(ctx context.Context, now time.Time) ([]SleepView, error) {
	now = normInstant(now)
	cutoff := now.Add(-sleepRestoreWindow)
	editRows, err := s.q.ListActiveDeletedSleepEdits(ctx, tsAt(cutoff))
	if err != nil {
		return nil, err
	}
	if len(editRows) == 0 {
		return []SleepView{}, nil
	}
	starts := make([]pgtype.Timestamptz, 0, len(editRows))
	editByID := make(map[string]SleepEdit, len(editRows))
	for _, r := range editRows {
		edit := sleepEditOf(r.SleepEdit)
		_, _, start, ok := health.ParseSleepSessionID(edit.ID)
		if !ok {
			continue
		}
		editByID[edit.ID] = edit
		starts = append(starts, tsAt(start))
	}
	if len(editByID) == 0 {
		return []SleepView{}, nil
	}
	rows, err := s.q.ListSleepSessionsByStarts(ctx, starts)
	if err != nil {
		return nil, err
	}
	views := make([]SleepView, 0, len(rows))
	for _, r := range rows {
		original, err := sleepRowOf(r.SleepSession)
		if err != nil {
			return nil, err
		}
		id := health.SleepSessionID(original, original.IsNap)
		edit, ok := editByID[id]
		if !ok || edit.DeletedAt == nil {
			continue
		}
		if !edit.DeletedAt.Add(sleepRestoreWindow).After(now) {
			continue
		}
		views = append(views, sleepViewOf(original, &edit))
	}
	sort.Slice(views, func(i, j int) bool {
		if !views[i].Row.DayKey.Equal(views[j].Row.DayKey) {
			return views[i].Row.DayKey.After(views[j].Row.DayKey)
		}
		return views[i].Row.StartedAt.After(views[j].Row.StartedAt)
	})
	return views, nil
}

func sleepSessionAndEdit(ctx context.Context, q *db.Queries, id string) (health.SleepRow, *SleepEdit, error) {
	original, err := getSleepSession(ctx, q, id)
	if err != nil {
		return health.SleepRow{}, nil, err
	}
	if original == nil {
		return health.SleepRow{}, nil, ErrSleepNotFound
	}
	edit, err := getSleepEdit(ctx, q, id)
	if err != nil {
		return health.SleepRow{}, nil, err
	}
	return *original, edit, nil
}

// PutSleepEdit validates and stores the trimmed bounds, or clears the edit
// when the original bounds are given. It returns the first IST day the
// strap session touches, so the rollup covers every day it changes.
func (t *Tx) PutSleepEdit(ctx context.Context, id string, start, end, now time.Time) (time.Time, error) {
	original, edit, err := sleepSessionAndEdit(ctx, t.q, id)
	if err != nil {
		return time.Time{}, err
	}
	if edit != nil && edit.DeletedAt != nil {
		return time.Time{}, ErrSleepNotFound
	}
	start = normInstant(start)
	end = normInstant(end)
	if !start.Before(end) || start.Before(original.StartedAt) || end.After(original.EndedAt) {
		return time.Time{}, ErrSleepInvalidRange
	}
	if start.Equal(original.StartedAt) && end.Equal(original.EndedAt) {
		err = t.q.DeleteSleepEdit(ctx, id)
	} else {
		err = t.q.SetSleepEditBounds(ctx, db.SetSleepEditBoundsParams{
			ID:          id,
			EditedStart: tsAt(start),
			EditedEnd:   tsAt(end),
			UpdatedAt:   tsAt(normInstant(now)),
		})
	}
	if err != nil {
		return time.Time{}, err
	}
	return firstSleepDay(original), nil
}

// DeleteSleep soft deletes the session; a repeated delete keeps deleted_at.
func (t *Tx) DeleteSleep(ctx context.Context, id string, now time.Time) (time.Time, error) {
	original, edit, err := sleepSessionAndEdit(ctx, t.q, id)
	if err != nil {
		return time.Time{}, err
	}
	if edit == nil || edit.DeletedAt == nil {
		at := normInstant(now)
		err = t.q.MarkSleepDeleted(ctx, db.MarkSleepDeletedParams{
			ID:        id,
			DeletedAt: tsAt(at),
			UpdatedAt: tsAt(at),
		})
		if err != nil {
			return time.Time{}, err
		}
	}
	return firstSleepDay(original), nil
}

// RestoreSleep clears the soft delete when still inside the seven-day window.
func (t *Tx) RestoreSleep(ctx context.Context, id string, now time.Time) (time.Time, error) {
	original, edit, err := sleepSessionAndEdit(ctx, t.q, id)
	if err != nil {
		return time.Time{}, err
	}
	if edit == nil || edit.DeletedAt == nil {
		return firstSleepDay(original), nil
	}
	now = normInstant(now)
	if !now.Before(edit.DeletedAt.Add(sleepRestoreWindow)) {
		return time.Time{}, ErrSleepRestoreExpired
	}
	if edit.EditedStart == nil && edit.EditedEnd == nil {
		err = t.q.DeleteSleepEdit(ctx, id)
	} else {
		err = t.q.ClearSleepDeleted(ctx, db.ClearSleepDeletedParams{
			ID:        id,
			UpdatedAt: tsAt(now),
		})
	}
	if err != nil {
		return time.Time{}, err
	}
	return firstSleepDay(original), nil
}

func (s *Store) ListSleepEdits(ctx context.Context) ([]SleepEdit, error) {
	return listSleepEdits(ctx, s.q)
}

func (t *Tx) ListSleepEdits(ctx context.Context) ([]SleepEdit, error) {
	return listSleepEdits(ctx, t.q)
}

func listSleepEdits(ctx context.Context, q *db.Queries) ([]SleepEdit, error) {
	rows, err := q.ListSleepEdits(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SleepEdit, 0, len(rows))
	for _, r := range rows {
		out = append(out, sleepEditOf(r.SleepEdit))
	}
	return out, nil
}

func (t *Tx) PutSleepEditRow(ctx context.Context, edit SleepEdit) error {
	return t.q.PutSleepEditRow(ctx, db.PutSleepEditRowParams{
		ID:          edit.ID,
		EditedStart: tsPtr(edit.EditedStart),
		EditedEnd:   tsPtr(edit.EditedEnd),
		DeletedAt:   tsPtr(edit.DeletedAt),
		UpdatedAt:   tsAt(edit.UpdatedAt),
	})
}

func firstSleepDay(row health.SleepRow) time.Time {
	day := health.DayOf(row.DayKey)
	if start := health.DayOf(row.StartedAt); start.Before(day) {
		return start
	}
	return day
}
