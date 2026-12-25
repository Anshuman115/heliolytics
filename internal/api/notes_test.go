package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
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
		"health-metrics.steps":              "an easy win",
		"day-details.stress":                "stress is up",
		"day-details.day":                   "a hard monday",
		"day-details.t4-night":              "woke 3 times",
		"today.related-rows":                "Mon 30 on every screen",
		"trends.trends-calories.day":        "two sessions logged",
		"trends.trends-sleep-hrs.day":       "woke 3 times",
		"trends.trends-stress.day":          "stress is up",
		"sleep.sleep-plan":                  "",
		"sleep.wake-buzz":                   "",
		"today.today":                       "",
		"health-metrics.night-vitals":       "",
		"trends.trends-stress.m":            "",
		"health-metrics.compare.overlaid":   "",
		"health-metrics.compare.no-overlap": "",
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
