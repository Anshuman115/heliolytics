package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func getNotes(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	authorize(req, auth.ClientDashboard)
	return serve(handler, req)
}

type notesBody struct {
	DayKey string            `json:"dayKey"`
	Notes  map[string]string `json:"notes"`
}

func notesOf(t *testing.T, handler http.Handler, day string) notesBody {
	t.Helper()
	recorder := getNotes(t, handler, "/api/notes?date="+day)
	if recorder.Code != http.StatusOK {
		t.Fatalf("notes status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body notesBody
	decodeJSON(t, recorder, &body)
	if body.DayKey != day || body.Notes == nil {
		t.Fatalf("notes = %+v, want day %s and an object", body, day)
	}
	return body
}

// TestNotesMatchServedNumbers seeds one past day, a Monday, and checks the
// lines that come from different sources.
func TestNotesMatchServedNumbers(t *testing.T) {
	handler, st := checkInsMux(t)
	day := time.Date(2026, time.November, 30, 0, 0, 0, 0, health.IST)
	seedStepsGoal(t, st, 1000)
	walked := make(map[time.Time]int)
	for minute := range 11 {
		walked[day.Add(9*time.Hour+time.Duration(minute)*time.Minute)] = 100
	}
	seedSteps(t, st, "notes", walked)
	seed(t, st, `INSERT INTO daily_metrics (day_key, stress_avg, trimp, workout_count, hrv_rmssd_ms)
		VALUES ('2026-11-30', 41, 15, 2, 45)`)
	seed(t, st, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, score, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		VALUES ($1, $2, '2026-11-30', false, 70, 420, 0, 0, 420, 15,
		 '[{"start":"2026-11-29T19:00:00Z","end":"2026-11-29T19:05:00Z","type":7},
		   {"start":"2026-11-29T20:00:00Z","end":"2026-11-29T20:05:00Z","type":7},
		   {"start":"2026-11-29T21:00:00Z","end":"2026-11-29T21:05:00Z","type":7}]'::jsonb, false, $2, 'notes')`,
		day.Add(-30*time.Minute), day.Add(7*time.Hour))
	seed(t, st, `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id)
		VALUES ($1, 'auto', $2, 0, 'Walk', false, $2, 'notes')`,
		day.Add(9*time.Hour), day.Add(9*time.Hour+40*time.Minute))

	want := map[string]string{
		"health-metrics.steps":        "an easy win",
		"day-details.stress":          "stress is up",
		"day-details.day":             "a hard monday",
		"day-details.t4-night":        "woke 3 times",
		"today.related-rows":          "Mon 30 on every screen",
		"trends.trends-calories.day":  "two sessions logged",
		"trends.trends-sleep-hrs.day": "woke 3 times",
		"trends.trends-stress.day":    "stress is up",
		"sleep.sleep-plan":            "",
		"sleep.wake-buzz":             "",
		"today.today":                 "",
		"health-metrics.night-vitals": "",
		"trends.trends-stress.m":      "",
	}
	body := notesOf(t, handler, "2026-11-30")
	for slot, text := range want {
		if got := body.Notes[slot]; got != text {
			t.Errorf("%s = %q, want %q", slot, got, text)
		}
	}
	walks := 0
	for slot, text := range body.Notes {
		if strings.HasPrefix(slot, "workouts.summary.") {
			walks++
			if text != "the long way home" {
				t.Errorf("%s = %q, want the long way home", slot, text)
			}
		}
	}
	if walks != 1 {
		t.Errorf("workout lines = %d in %v, want 1", walks, body.Notes)
	}

	seed(t, st, `ALTER TABLE step_samples RENAME TO step_samples_gone`)
	body = notesOf(t, handler, "2026-11-30")
	if _, ok := body.Notes["health-metrics.steps"]; ok || body.Notes["day-details.stress"] != "stress is up" {
		t.Fatalf("notes with the steps read failing = %v, want the other lines only", body.Notes)
	}
}

func TestNotesEmptyFutureAndInvalidDay(t *testing.T) {
	handler, _ := checkInsMux(t)
	future := formatDay(health.DayOf(time.Now()).AddDate(0, 0, 1))
	for _, day := range []string{"2026-11-20", future} {
		if body := notesOf(t, handler, day); len(body.Notes) != 0 {
			t.Fatalf("%s notes = %v, want none", day, body.Notes)
		}
	}

	for _, target := range []string{
		"/api/notes?date=2026-02-30",
		"/api/notes?date=nope",
		"/api/notes?date=2026-11-30&date=2026-12-01",
	} {
		recorder := getNotes(t, handler, target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body = %s", target, recorder.Code, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != "invalid_date" {
			t.Fatalf("%s code = %q", target, code)
		}
	}
}

// TestNotesFollowTheTrendRoutes seeds the year of days before 30 November.
func TestNotesFollowTheTrendRoutes(t *testing.T) {
	handler, st := checkInsMux(t)
	seedSession(t, st, "notes-trends")
	seed(t, st, `INSERT INTO strap_readiness
		(scored_at, strap_updated_at, tz_quarter_hours, status, sleep_hrv_ms, sleep_rhr_bpm, insight_id,
		 algorithm_major, algorithm_minor, score, tail, session_id, observed_at)
		SELECT day AT TIME ZONE 'Asia/Kolkata', 1, 22, 0, 60, 55, 1, 4, 3,
			CASE WHEN day < '2026-06-01' THEN 60 ELSE 80 END,
			decode(repeat('00', 22), 'hex'), 'notes-trends', day AT TIME ZONE 'Asia/Kolkata'
		FROM generate_series('2025-12-01'::timestamp, '2026-11-30', '1 day') AS day`)
	// Low single readings with high daily averages, as the trend pages show them.
	seed(t, st, `INSERT INTO daily_metrics (day_key, spo2_avg, spo2_min)
		SELECT day::date, 98, 88 FROM generate_series('2026-06-01'::timestamp, '2026-11-30', '1 day') AS day`)

	body := notesOf(t, handler, "2026-11-30")
	for slot, want := range map[string]string{
		"trends.trends-recovery.y":  "a rising year",
		"trends.trends-recovery.6m": "holding steady",
		"trends.trends-spo2.w":      "all in range",
		"trends.trends-spo2.m":      "steady oxygen",
		"trends.trends-spo2.6m":     "no dips",
		"trends.trends-spo2.day":    "",
	} {
		if got := body.Notes[slot]; got != want {
			t.Errorf("%s = %q, want %q", slot, got, want)
		}
	}
}

func TestStrongWeekNeedsEnoughDaysLastWeek(t *testing.T) {
	const slot = "today.your-week.week-story-page"
	// 29 November is a Sunday, the last day of a week from Monday.
	for name, tc := range map[string]struct {
		lastWeekFrom string
		steps        int
		want         string
	}{
		"five days, the same pace": {"2026-11-18", 10000, ""},
		"five days, a faster pace": {"2026-11-18", 11000, "a strong week"},
		"four days":                {"2026-11-19", 20000, ""},
	} {
		t.Run(name, func(t *testing.T) {
			handler, st := checkInsMux(t)
			seed(t, st, `INSERT INTO daily_metrics (day_key, steps)
				SELECT day::date, CASE WHEN day < '2026-11-23' THEN 10000 ELSE $2::int END
				FROM generate_series($1::timestamp, '2026-11-29', '1 day') AS day`, tc.lastWeekFrom, tc.steps)
			if got := notesOf(t, handler, "2026-11-29").Notes[slot]; got != tc.want {
				t.Fatalf("%s = %q, want %q", slot, got, tc.want)
			}
		})
	}
}

func TestNextPlanWake(t *testing.T) {
	everyDay := store.SleepPlan{WakeWeekday: "06:30", WakeWeekend: "08:00", DaysMask: "1111111"}
	workdays, never, fridays := everyDay, everyDay, everyDay
	workdays.DaysMask, never.DaysMask, fridays.DaysMask = "1111100", "0000000", "0000100"
	friday := time.Date(2026, time.December, 25, 0, 0, 0, 0, health.IST)
	for name, tc := range map[string]struct {
		plan store.SleepPlan
		now  time.Time
		want string
	}{
		"still ahead today":       {everyDay, friday.Add(6*time.Hour + 29*time.Minute), "06:30"},
		"passed, weekend is next": {everyDay, friday.Add(6*time.Hour + 30*time.Minute), "08:00"},
		"passed, weekend off":     {workdays, friday.Add(20 * time.Hour), "06:30"},
		"a week away":             {fridays, friday.Add(20 * time.Hour), "06:30"},
		"no days":                 {never, friday, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := ""
			if wake, ok := nextPlanWake(&tc.plan, tc.now); ok {
				got = formatClock(wake)
			}
			if got != tc.want {
				t.Fatalf("next wake = %q, want %q", got, tc.want)
			}
		})
	}
}
