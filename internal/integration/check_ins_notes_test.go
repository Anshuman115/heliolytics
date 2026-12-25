package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestCheckInsRouteLifecycleAndValidation(t *testing.T) {
	s := newStack(t)

	rec := s.get(t, dashboardClient, "/api/check-ins", "date=2026-12-06")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty GET status = %d: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode empty check-in: %v", err)
	}
	if len(raw) != 1 || raw["dayKey"] != "2026-12-06" {
		t.Fatalf("unanswered = %v, want only dayKey", raw)
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/check-ins/2026-12-06", "",
		[]byte(`{"score":3}`), "application/json"))
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("PUT 3 status = %d body = %q", rec.Code, rec.Body.String())
	}

	type checkIn struct {
		DayKey     string  `json:"dayKey"`
		Score      *int    `json:"score"`
		AnsweredAt *string `json:"answeredAt"`
	}
	get := func() checkIn {
		t.Helper()
		rec := s.get(t, appClient, "/api/check-ins", "date=2026-12-06")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
		}
		var body checkIn
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode check-in: %v", err)
		}
		return body
	}

	first := get()
	if first.DayKey != "2026-12-06" || first.Score == nil || *first.Score != 3 || first.AnsweredAt == nil {
		t.Fatalf("after PUT 3 = %+v", first)
	}
	if _, err := time.Parse(time.RFC3339, *first.AnsweredAt); err != nil {
		t.Fatalf("answeredAt %q is not RFC3339: %v", *first.AnsweredAt, err)
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/check-ins/2026-12-06", "",
		[]byte(`{"score":3}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("repeat PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	if repeated := get(); repeated.AnsweredAt == nil || *repeated.AnsweredAt != *first.AnsweredAt {
		t.Fatalf("repeat changed answeredAt: %+v", repeated)
	}

	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(1100 * time.Millisecond)))
	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/check-ins/2026-12-06", "",
		[]byte(`{"score":4}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT 4 status = %d: %s", rec.Code, rec.Body.String())
	}
	edited := get()
	if edited.Score == nil || *edited.Score != 4 || edited.AnsweredAt == nil ||
		*edited.AnsweredAt == *first.AnsweredAt {
		t.Fatalf("after PUT 4 = %+v, want score 4 and a new answeredAt", edited)
	}

	rec = s.get(t, dashboardClient, "/api/check-ins", "date=2026-12-07")
	raw = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode next day: %v", err)
	}
	if rec.Code != http.StatusOK || len(raw) != 1 || raw["dayKey"] != "2026-12-07" {
		t.Fatalf("next day = %d %v, want only dayKey", rec.Code, raw)
	}

	for _, body := range []string{`{"score":0}`, `{"score":6}`, `{"score":2.5}`} {
		rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/check-ins/2026-12-06", "",
			[]byte(body), "application/json"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d: %s", body, rec.Code, rec.Body.String())
		}
		if code := errorCode(t, rec); code != "invalid_body" {
			t.Fatalf("%s code = %q", body, code)
		}
	}
	for _, target := range []string{"/api/check-ins/nope", "/api/check-ins/2026-02-30"} {
		rec = s.serve(s.newRequest(t, appClient, http.MethodPut, target, "",
			[]byte(`{"score":5}`), "application/json"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d: %s", target, rec.Code, rec.Body.String())
		}
		if code := errorCode(t, rec); code != "invalid_date" {
			t.Fatalf("%s code = %q", target, code)
		}
	}
	rec = s.get(t, dashboardClient, "/api/check-ins", "date=nope")
	if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
		t.Fatalf("bad query status = %d: %s", rec.Code, rec.Body.String())
	}
	if after := get(); after.Score == nil || *after.Score != 4 || *after.AnsweredAt != *edited.AnsweredAt {
		t.Fatalf("rejected writes changed the saved check-in: %+v", after)
	}

	rec = s.serve(s.newRequest(t, dashboardClient, http.MethodPut, "/api/check-ins/2026-12-08", "",
		[]byte(`{"score":5}`), "application/json"))
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
		t.Fatalf("web write = %d: %s", rec.Code, rec.Body.String())
	}
	if n := s.count(t, "check_ins"); n != 1 {
		t.Fatalf("check_ins rows = %d after rejected writes, want 1", n)
	}

	rec = s.get(t, appClient, "/api/check-ins/2026-12-06", "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPut {
		t.Fatalf("GET parameterized = %d Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/check-ins", "",
		nil, ""))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST collection = %d Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestNotesRouteWorkedOutAndEmptyDay(t *testing.T) {
	s := newStack(t)
	execute(t, s, `INSERT INTO notes (day_key, slot, text) VALUES ('2026-11-30', 'today.today', 'you today')`)
	execute(t, s, `INSERT INTO daily_metrics (day_key, stress_avg, workout_count) VALUES ('2026-11-30', 30, 1)`)

	rec := s.get(t, dashboardClient, "/api/notes", "date=2026-11-30")
	if rec.Code != http.StatusOK {
		t.Fatalf("notes status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		DayKey string            `json:"dayKey"`
		Notes  map[string]string `json:"notes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode notes: %v", err)
	}
	if body.DayKey != "2026-11-30" || len(body.Notes) != 3 ||
		body.Notes["day-details.stress"] != "calm day" ||
		body.Notes["trends.trends-stress.day"] != "calm day" ||
		body.Notes["trends.trends-calories.day"] != "one session logged" {
		t.Fatalf("notes = %+v", body)
	}

	rec = s.get(t, appClient, "/api/notes", "date=2026-12-06")
	var empty struct {
		DayKey string         `json:"dayKey"`
		Notes  map[string]any `json:"notes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode empty notes: %v", err)
	}
	if rec.Code != http.StatusOK || empty.DayKey != "2026-12-06" ||
		empty.Notes == nil || len(empty.Notes) != 0 {
		t.Fatalf("empty day notes = %d %+v, want notes {}", rec.Code, empty)
	}

	for _, query := range []string{"date=nope", "date=2026-02-30", "date=2026-11-30&date=2026-12-01"} {
		rec = s.get(t, dashboardClient, "/api/notes", query)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("%s status = %d: %s", query, rec.Code, rec.Body.String())
		}
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/notes", "", nil, ""))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST notes = %d Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}
