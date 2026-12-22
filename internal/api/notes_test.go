package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

func getNotes(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	authorize(req, auth.ClientDashboard)
	return serve(handler, req)
}

func TestNotesTwoSlotsAndEmptyDay(t *testing.T) {
	handler, st := checkInsMux(t)
	seed(t, st, `INSERT INTO notes (day_key, slot, text) VALUES
		('2026-11-30', 'today.today', 'you today'),
		('2026-11-30', 'health-metrics.steps', 'a short walk helps')`)

	recorder := getNotes(t, handler, "/api/notes?date=2026-11-30")
	if recorder.Code != http.StatusOK {
		t.Fatalf("notes status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		DayKey string            `json:"dayKey"`
		Notes  map[string]string `json:"notes"`
	}
	decodeJSON(t, recorder, &body)
	if body.DayKey != "2026-11-30" || len(body.Notes) != 2 ||
		body.Notes["today.today"] != "you today" ||
		body.Notes["health-metrics.steps"] != "a short walk helps" {
		t.Fatalf("notes = %+v", body)
	}

	recorder = getNotes(t, handler, "/api/notes?date=2026-12-06")
	var empty struct {
		DayKey string         `json:"dayKey"`
		Notes  map[string]any `json:"notes"`
	}
	decodeJSON(t, recorder, &empty)
	if empty.DayKey != "2026-12-06" || empty.Notes == nil || len(empty.Notes) != 0 {
		t.Fatalf("empty day notes = %+v, want notes {}", empty)
	}

	for _, target := range []string{
		"/api/notes?date=2026-02-30",
		"/api/notes?date=nope",
		"/api/notes?date=2026-11-30&date=2026-12-01",
	} {
		recorder = getNotes(t, handler, target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body = %s", target, recorder.Code, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != "invalid_date" {
			t.Fatalf("%s code = %q", target, code)
		}
	}
}
