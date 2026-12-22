package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestRecoveryTimeHandlerUsesInjectedNow(t *testing.T) {
	st := testStore(t)
	end := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	start := end.Add(-30 * time.Minute)
	seed(t, st, `INSERT INTO sync_sessions
		(session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('recovery-unit', '02:00:00:00:00:01',
			'2026-12-01T00:00:00Z', '2026-12-20T00:00:00Z', '{"chunked":[]}'::jsonb)`)
	seed(t, st, `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id, track_id)
		VALUES ($1, 'workout', $2, 92, 'Run', true, $1, 'recovery-unit', $3)`,
		start, end, start.Unix())
	for _, sample := range []struct {
		at  time.Time
		bpm int
	}{
		{start, 100},
		{end, 120},
		{end.Add(time.Minute), 110},
	} {
		seed(t, st, `INSERT INTO workout_hr_samples
			(track_id, workout_started_at, sampled_at, bpm, session_id, observed_at)
			VALUES ($1, $2, $3, $4, 'recovery-unit', $3)`,
			start.Unix(), start, sample.at, sample.bpm)
	}
	seed(t, st, `INSERT INTO workout_effects
		(effect_time, recovery_min, end_time, fields, session_id, observed_at)
		VALUES ($1, 61, $2, '{}'::jsonb, 'recovery-unit', $1)`, end, end.Unix())

	now := end.Add(60 * time.Minute)
	handler := &metricsHandler{st: st, now: func() time.Time { return now }}
	request := func() recoveryTimeResponse {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.recoveryTime(recorder, httptest.NewRequest(http.MethodGet, "/api/recovery-time?date=2026-12-06", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
		}
		var body recoveryTimeResponse
		decodeJSON(t, recorder, &body)
		return body
	}

	body := request()
	wantID := "w" + strconv.FormatInt(start.Unix(), 10)
	if body.DayKey != "2026-12-06" || body.WorkoutID == nil || *body.WorkoutID != wantID ||
		body.WindowHours == nil || *body.WindowHours != 2 ||
		body.HoursLeft == nil || *body.HoursLeft != 1 ||
		body.Recovered == nil || *body.Recovered ||
		body.ReadyAt == nil || *body.ReadyAt != "2026-12-06T06:01:00Z" {
		t.Fatalf("at +60 min body = %+v", body)
	}

	now = end.Add(61 * time.Minute)
	body = request()
	if body.HoursLeft == nil || *body.HoursLeft != 0 ||
		body.Recovered == nil || !*body.Recovered {
		t.Fatalf("at +61 min body = %+v, want hoursLeft 0 and recovered true", body)
	}
}
