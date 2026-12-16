package store

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestSleepViewAppliesEditAndClipsStages(t *testing.T) {
	day := health.Day(2026, 12, 5)
	start := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	stages := []health.SleepStagePoint{
		{Start: start, End: start.Add(2 * time.Hour), Type: 4},
		{Start: start.Add(2 * time.Hour), End: start.Add(4 * time.Hour), Type: 5},
		{Start: start.Add(4 * time.Hour), End: start.Add(6 * time.Hour), Type: 8},
		{Start: start.Add(6 * time.Hour), End: start.Add(7 * time.Hour), Type: 7},
		{Start: start.Add(7 * time.Hour), End: end, Type: 4},
	}
	score := 81
	base := health.SleepRow{
		StartedAt: start, EndedAt: end, DayKey: day, Score: &score,
		TotalMins: 420, DeepMins: 120, RemMins: 120, LightMins: 180, WakeMins: 60,
		Stages: stages,
	}
	editedStart := time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC)
	editedEnd := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	noStages := base
	noStages.Stages = nil
	nap := base
	nap.IsNap = true
	withoutScore := base
	withoutScore.Score = nil
	deletedAt := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)

	edit := &SleepEdit{EditedStart: &editedStart, EditedEnd: &editedEnd}
	cases := []struct {
		name        string
		row         health.SleepRow
		edit        *SleepEdit
		wantStart   time.Time
		wantEnd     time.Time
		wantEdited  bool
		wantScore   *int
		wantDeep    int
		wantRem     int
		wantLight   int
		wantWake    int
		wantTotal   int
		wantStages  int
		wantDeleted *time.Time
	}{
		{
			name: "untrimmed keeps strap row", row: base,
			wantStart: start, wantEnd: end, wantScore: &score,
			wantDeep: 120, wantRem: 120, wantLight: 180, wantWake: 60, wantTotal: 420, wantStages: 5,
		},
		{
			name: "trimmed clips stages and recomputes", row: base, edit: edit,
			wantStart: editedStart, wantEnd: editedEnd, wantEdited: true,
			wantDeep: 120, wantRem: 120, wantLight: 60, wantWake: 60, wantTotal: 300, wantStages: 4,
		},
		{
			name: "no stages keeps strap minutes", row: noStages, edit: edit,
			wantStart: editedStart, wantEnd: editedEnd, wantEdited: true,
			wantDeep: 120, wantRem: 120, wantLight: 180, wantWake: 60, wantTotal: 420, wantStages: 0,
		},
		{
			name: "nap score stays null", row: nap,
			wantStart: start, wantEnd: end,
			wantDeep: 120, wantRem: 120, wantLight: 180, wantWake: 60, wantTotal: 420, wantStages: 5,
		},
		{
			name: "deleted untrimmed keeps bounds", row: base,
			edit:      &SleepEdit{DeletedAt: &deletedAt},
			wantStart: start, wantEnd: end, wantScore: &score,
			wantDeep: 120, wantRem: 120, wantLight: 180, wantWake: 60, wantTotal: 420, wantStages: 5,
			wantDeleted: &deletedAt,
		},
		{
			name: "trimmed without score", row: withoutScore, edit: edit,
			wantStart: editedStart, wantEnd: editedEnd, wantEdited: true,
			wantDeep: 120, wantRem: 120, wantLight: 60, wantWake: 60, wantTotal: 300, wantStages: 4,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view := sleepViewOf(tc.row, tc.edit)
			if !view.Row.StartedAt.Equal(tc.wantStart) || !view.Row.EndedAt.Equal(tc.wantEnd) {
				t.Fatalf("bounds = %v..%v, want %v..%v", view.Row.StartedAt, view.Row.EndedAt, tc.wantStart, tc.wantEnd)
			}
			if view.Edited != tc.wantEdited {
				t.Fatalf("edited = %v, want %v", view.Edited, tc.wantEdited)
			}
			if !equalIntPtr(view.Row.Score, tc.wantScore) {
				t.Fatalf("score = %v, want %v", view.Row.Score, tc.wantScore)
			}
			if view.Row.DeepMins != tc.wantDeep || view.Row.RemMins != tc.wantRem ||
				view.Row.LightMins != tc.wantLight || view.Row.WakeMins != tc.wantWake ||
				view.Row.TotalMins != tc.wantTotal {
				t.Fatalf("minutes = %d/%d/%d/%d total %d, want %d/%d/%d/%d total %d",
					view.Row.DeepMins, view.Row.RemMins, view.Row.LightMins, view.Row.WakeMins, view.Row.TotalMins,
					tc.wantDeep, tc.wantRem, tc.wantLight, tc.wantWake, tc.wantTotal)
			}
			if len(view.Row.Stages) != tc.wantStages {
				t.Fatalf("stages = %d, want %d", len(view.Row.Stages), tc.wantStages)
			}
			if want := health.SleepSessionID(tc.row, tc.row.IsNap); view.ID != want {
				t.Fatalf("id = %q, want strap-derived id %q", view.ID, want)
			}
			if !equalTimePtr(view.DeletedAt, tc.wantDeleted) {
				t.Fatalf("deletedAt = %v, want %v", view.DeletedAt, tc.wantDeleted)
			}
		})
	}
}

func equalTimePtr(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
