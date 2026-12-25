package recovery

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestRecoveryWindowHoursHoursLeftAndRecovered(t *testing.T) {
	day := health.Day(2026, time.December, 6)
	end := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	workout := Workout{
		ID:        "w1780000000",
		StartedAt: end.Add(-30 * time.Minute),
		SpanStart: end.Add(-30 * time.Minute),
		SpanEnd:   end.Add(2 * time.Minute),
		HasSpan:   true,
	}
	recoveryMin := 61
	effects := []Effect{{EndTime: end, RecoveryMin: &recoveryMin}}
	readyAt := end.Add(61 * time.Minute)

	cases := []struct {
		name      string
		now       time.Time
		hoursLeft int
		recovered bool
	}{
		{"at end", end, 2, false},
		{"30 seconds after end", end.Add(30 * time.Second), 2, false},
		{"60 minutes after end", end.Add(60 * time.Minute), 1, false},
		{"61 minutes after end", end.Add(61 * time.Minute), 0, true},
		{"after ready", end.Add(2 * time.Hour), 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Compute(day, tc.now, effects, []Workout{workout})
			if got.DayKey != "2026-12-06" || got.WindowHours == nil || *got.WindowHours != 2 {
				t.Fatalf("day = %+v, want windowHours 2", got)
			}
			if got.ReadyAt == nil || !got.ReadyAt.Equal(readyAt) {
				t.Fatalf("readyAt = %v, want %v", got.ReadyAt, readyAt)
			}
			if got.WorkoutID == nil || *got.WorkoutID != workout.ID {
				t.Fatalf("workoutId = %v, want %s", got.WorkoutID, workout.ID)
			}
			if got.HoursLeft == nil || *got.HoursLeft != tc.hoursLeft {
				t.Fatalf("hoursLeft = %v, want %d", got.HoursLeft, tc.hoursLeft)
			}
			if got.Recovered == nil || *got.Recovered != tc.recovered {
				t.Fatalf("recovered = %v, want %t", got.Recovered, tc.recovered)
			}
		})
	}
}

func TestRecoveryWindowHoursCeil(t *testing.T) {
	cases := []struct {
		minutes int
		want    int
	}{
		{61, 2},
		{60, 1},
		{120, 2},
		{1, 1},
		{0, 0},
	}
	for _, tc := range cases {
		if got := WindowHours(tc.minutes); got != tc.want {
			t.Fatalf("WindowHours(%d) = %d, want %d", tc.minutes, got, tc.want)
		}
	}
}

func TestRecoveryAmbiguousWorkoutGivesNull(t *testing.T) {
	day := health.Day(2026, time.December, 6)
	end := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	recoveryMin := 61
	effects := []Effect{{EndTime: end, RecoveryMin: &recoveryMin}}
	workouts := []Workout{
		{
			ID: "w1", StartedAt: end.Add(-40 * time.Minute),
			SpanStart: end.Add(-40 * time.Minute), SpanEnd: end.Add(10 * time.Minute), HasSpan: true,
		},
		{
			ID: "w2", StartedAt: end.Add(-30 * time.Minute),
			SpanStart: end.Add(-30 * time.Minute), SpanEnd: end.Add(10 * time.Minute), HasSpan: true,
		},
	}
	got := Compute(day, end, effects, workouts)
	if got.DayKey != "2026-12-06" || got.WorkoutID != nil || got.ReadyAt != nil ||
		got.WindowHours != nil || got.HoursLeft != nil || got.Recovered != nil {
		t.Fatalf("ambiguous day = %+v, want only dayKey", got)
	}
	if associated := Associate(effects, workouts); len(associated) != 0 {
		t.Fatalf("ambiguous association = %+v, want none", associated)
	}
}

func TestRecoveryAssociationRules(t *testing.T) {
	end := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	recoveryMin := 61
	effect := Effect{EndTime: end, RecoveryMin: &recoveryMin}
	workout := func(id string, start, spanStart, spanEnd time.Time, hasSpan bool) Workout {
		return Workout{ID: id, StartedAt: start, SpanStart: spanStart, SpanEnd: spanEnd, HasSpan: hasSpan}
	}
	cases := []struct {
		name        string
		effects     []Effect
		workouts    []Workout
		wantID      string
		wantEndTime time.Time
	}{
		{
			name:     "single candidate",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(time.Minute), true)},
			wantID:   "w1", wantEndTime: end,
		},
		{
			name:     "start equal end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end, end, end.Add(time.Minute), true)},
			wantID:   "w1", wantEndTime: end,
		},
		{
			name:     "span first equal end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end, end.Add(time.Minute), true)},
			wantID:   "w1", wantEndTime: end,
		},
		{
			name:     "span last equal end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Minute), end, true)},
			wantID:   "w1", wantEndTime: end,
		},
		{
			name:     "start after end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(time.Second), end.Add(-time.Hour), end.Add(time.Minute), true)},
		},
		{
			name:     "span ends one second before end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(-time.Second), true)},
			wantID:   "w1", wantEndTime: end,
		},
		{
			name:     "span ends two seconds before end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(-2*time.Second), true)},
			wantID:   "w1", wantEndTime: end,
		},
		{
			name:     "span ends the start window and slack before end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(-122*time.Second), true)},
			wantID:   "w1", wantEndTime: end,
		},
		{
			name:     "span ends past the start window and slack before end",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(-123*time.Second), true)},
		},
		{
			name:    "trimmed end takes only the slack",
			effects: []Effect{effect},
			workouts: []Workout{{
				ID: "w1", StartedAt: end.Add(-time.Hour), SpanStart: end.Add(-time.Hour),
				SpanEnd: end.Add(-3 * time.Second), HasSpan: true, EndTrimmed: true,
			}},
		},
		{
			name:    "the nearest span end wins",
			effects: []Effect{effect},
			workouts: []Workout{
				workout("w1", end.Add(-2*time.Hour), end.Add(-2*time.Hour), end.Add(-100*time.Second), true),
				workout("w2", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(-time.Second), true),
			},
			wantID: "w2", wantEndTime: end,
		},
		{
			name:     "no span",
			effects:  []Effect{effect},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(time.Minute), false)},
		},
		{
			name:    "one spanning candidate among two",
			effects: []Effect{effect},
			workouts: []Workout{
				workout("w1", end.Add(-2*time.Hour), end.Add(-2*time.Hour), end.Add(-time.Hour), true),
				workout("w2", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(time.Minute), true),
			},
			wantID: "w2", wantEndTime: end,
		},
		{
			name: "latest end time wins on one workout",
			effects: []Effect{
				{EndTime: end.Add(-10 * time.Minute), RecoveryMin: &recoveryMin},
				{EndTime: end, RecoveryMin: &recoveryMin},
			},
			workouts: []Workout{workout("w1", end.Add(-time.Hour), end.Add(-time.Hour), end.Add(time.Minute), true)},
			wantID:   "w1", wantEndTime: end,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			associated := Associate(tc.effects, tc.workouts)
			got, ok := associated[tc.wantID]
			if tc.wantID == "" {
				if len(associated) != 0 {
					t.Fatalf("association = %+v, want none", associated)
				}
				return
			}
			if !ok || !got.EndTime.Equal(tc.wantEndTime) {
				t.Fatalf("association = %+v, want %s at %v", associated, tc.wantID, tc.wantEndTime)
			}
		})
	}
}

func TestNearestBPM(t *testing.T) {
	target := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	at := func(offset time.Duration, bpm int) Sample { return Sample{At: target.Add(offset), BPM: bpm} }
	for name, tc := range map[string]struct {
		samples []Sample
		want    int
		found   bool
	}{
		"none":               {},
		"nearest":            {[]Sample{at(-2*time.Second, 90), at(time.Second, 100)}, 100, true},
		"tie goes earlier":   {[]Sample{at(2*time.Second, 90), at(-2*time.Second, 100)}, 100, true},
		"same instant first": {[]Sample{at(0, 100), at(0, 90)}, 100, true},
		"outside the reach":  {[]Sample{at(-2*time.Second-time.Millisecond, 90), at(3*time.Second, 100)}, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got, found := NearestBPM(tc.samples, target); got != tc.want || found != tc.found {
				t.Fatalf("NearestBPM = %d %v, want %d %v", got, found, tc.want, tc.found)
			}
		})
	}
}
