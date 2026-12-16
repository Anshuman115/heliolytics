package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestRegularityIndexIncludesTodaySleepDay(t *testing.T) {
	st := testStore(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, health.IST)
	today := health.DayOf(now)
	rows := map[time.Time]byte{}
	for back := 4; back >= 0; back-- {
		day := today.AddDate(0, 0, -back)
		wearRun(rows, day.Add(8*time.Hour), 12*60, 0x70)
	}
	seedWear(t, st, "regularity-today", rows)
	for back := 4; back >= 0; back-- {
		day := today.AddDate(0, 0, -back)
		start := day.AddDate(0, 0, -1).Add(22*time.Hour + 30*time.Minute)
		end := day.Add(6*time.Hour + 30*time.Minute)
		seed(t, st, `INSERT INTO sleep_sessions
			(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
			 stages, stages_truncated, observed_at, session_id)
			VALUES ($1, $2, $3, false, 480, 0, 0, 480, 0, '[]'::jsonb, false, $1, 'regularity-today')`,
			start, end, formatDay(day))
	}

	h := &metricsHandler{st: st, now: func() time.Time { return now }}
	rec := httptest.NewRecorder()
	h.regularity(rec, httptest.NewRequest(http.MethodGet, "/api/regularity?date="+formatDay(today), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var body regularityResponse
	decodeJSON(t, rec, &body)
	if body.Index == nil || body.NightsUsed != 5 {
		t.Fatalf("regularity = index %v nightsUsed %d, want non-null index with 5 nights",
			body.Index, body.NightsUsed)
	}
}
