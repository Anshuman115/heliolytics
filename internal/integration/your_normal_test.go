package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type yourNormalRouteBody struct {
	DayKey   string `json:"dayKey"`
	Baseline struct {
		Nights int `json:"nights"`
		Of     int `json:"of"`
	} `json:"baseline"`
	Signals []struct {
		ID            string   `json:"id"`
		Label         string   `json:"label"`
		Today         *float64 `json:"today"`
		Low           *float64 `json:"low"`
		High          *float64 `json:"high"`
		PreviousLow   *float64 `json:"previousLow"`
		PreviousHigh  *float64 `json:"previousHigh"`
		NightsCounted int      `json:"nightsCounted"`
		PartialNights int      `json:"partialNights"`
	} `json:"signals"`
}

func TestYourNormalRoute(t *testing.T) {
	s := newStack(t)

	recorder := s.get(t, dashboardClient, "/api/your-normal", "date=2026-11-30")
	if recorder.Code != http.StatusOK {
		t.Fatalf("empty status %d: %s", recorder.Code, recorder.Body.String())
	}
	var empty yourNormalRouteBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode empty: %v", err)
	}
	if empty.Baseline.Nights != 0 || empty.Baseline.Of != health.BandMinNights || len(empty.Signals) != 0 {
		t.Fatalf("empty body = %s", recorder.Body.String())
	}

	ctx := t.Context()
	if _, err := s.sql.Exec(ctx, `INSERT INTO sync_sessions
		(session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('yn-session', '02:00:00:00:00:01', '2026-11-01T00:00:00Z', '2026-12-01T00:00:00Z', '{"chunked":[]}'::jsonb)`); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	for i := range 14 {
		day, err := health.ParseDay(fmt.Sprintf("2026-11-%02d", 16+i))
		if err != nil {
			t.Fatalf("parse seed day: %v", err)
		}
		start := day.Add(20 * time.Hour)
		if _, err := s.sql.Exec(ctx, `INSERT INTO sleep_sessions
			(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
			 stages, stages_truncated, observed_at, session_id)
			VALUES ($1, $2, $3, false, 60, 0, 0, 60, 0, '[]'::jsonb, false, $1, 'yn-session')`,
			start, start.Add(10*time.Hour), day.Format(health.DateLayout)); err != nil {
			t.Fatalf("seed sleep: %v", err)
		}
		if _, err := s.sql.Exec(ctx, `INSERT INTO daily_metrics
			(day_key, hrv_rmssd_ms, resting_hr, resp_rate, skin_temp_dev_c)
			VALUES ($1, $2, $3, $4, $5)`,
			day.Format(health.DateLayout), 50+i, 60, 14, 0.1); err != nil {
			t.Fatalf("seed metrics: %v", err)
		}
	}
	if _, err := s.sql.Exec(ctx, `INSERT INTO daily_metrics
		(day_key, hrv_rmssd_ms, resting_hr, resp_rate, skin_temp_dev_c)
		VALUES ('2026-11-30', 52, 61, 14.2, 0.1)`); err != nil {
		t.Fatalf("seed target: %v", err)
	}

	recorder = s.get(t, dashboardClient, "/api/your-normal", "date=2026-11-30")
	if recorder.Code != http.StatusOK {
		t.Fatalf("populated status %d: %s", recorder.Code, recorder.Body.String())
	}
	var populated yourNormalRouteBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &populated); err != nil {
		t.Fatalf("decode populated: %v", err)
	}
	if populated.DayKey != "2026-11-30" || populated.Baseline.Nights != 14 ||
		populated.Baseline.Of != health.BandMinNights || len(populated.Signals) != 4 {
		t.Fatalf("populated body = %s", recorder.Body.String())
	}
	for _, signal := range populated.Signals {
		if signal.Today == nil || signal.Low == nil || signal.High == nil || signal.NightsCounted != 14 {
			t.Fatalf("signal %s incomplete: %+v", signal.ID, signal)
		}
	}

	for _, query := range []string{"date=2026-13-01", "date=nope", "date=2026-11-30&date=2026-11-29"} {
		recorder = s.get(t, dashboardClient, "/api/your-normal", query)
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_date" {
			t.Fatalf("bad date %q = %d %s", query, recorder.Code, recorder.Body.String())
		}
	}

	anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/your-normal?date=2026-11-30"))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
	wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/your-normal", "", nil, ""))
	if wrong.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method status = %d", wrong.Code)
	}
	if allow := wrong.Header().Get("Allow"); allow != http.MethodGet {
		t.Fatalf("allow = %q", allow)
	}
}

func mustNewRequest(t *testing.T, method, target string) *http.Request {
	t.Helper()
	request, err := http.NewRequest(method, "http://api.test"+target, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	return request
}
