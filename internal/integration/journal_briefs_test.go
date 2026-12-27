package integration

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestJournalRoutes(t *testing.T) {
	s := newStack(t)
	want := func(method, path, query, body string, client string, status int, text string) {
		t.Helper()
		contentType := ""
		if body != "" {
			contentType = "application/json"
		}
		device := appClient
		if client == "dashboard" {
			device = dashboardClient
		}
		rec := s.serve(s.newRequest(t, device, method, path, query, []byte(body), contentType))
		if rec.Code != status || !strings.Contains(rec.Body.String(), text) {
			t.Fatalf("%s %s?%s %s = %d %s, want %d %s", method, path, query, body, rec.Code, rec.Body.String(), status, text)
		}
	}

	want("GET", "/api/journal", "", "", "dashboard", 200, `{"days":[],"ownTags":[]}`)
	want("GET", "/api/journal/effects", "", "", "dashboard", 200, `"effects":[],"waiting":[]}`)

	want("PUT", "/api/journal/2026-11-30", "", `{"tags":["Alcohol","चाय","Late Tea"],"text":" late dinner "}`, "app", 200,
		`{"dayKey":"2026-11-30","tags":["alcohol","चाय","late tea"],"text":"late dinner"}`)
	want("PUT", "/api/journal/2026-12-01", "", `{"tags":["late tea"],"text":""}`, "app", 200, `"tags":["late tea"]`)
	want("PUT", "/api/journal/2026-12-02", "", `{"tags":[],"text":"only text"}`, "app", 200, `"tags":[]`)
	want("GET", "/api/journal", "from=2026-11-30&to=2026-12-01", "", "dashboard", 200,
		`{"days":[{"dayKey":"2026-11-30","tags":["alcohol","चाय","late tea"],"text":"late dinner"},`+
			`{"dayKey":"2026-12-01","tags":["late tea"],"text":""}],"ownTags":["late tea","चाय"]}`)
	want("GET", "/api/journal/effects", "", "", "app", 200,
		`"effects":[],"waiting":[{"tag":"alcohol","nights":0,"need":5}`)

	want("PUT", "/api/journal/2026-12-02", "", `{"tags":[],"text":" "}`, "app", 200, `{"dayKey":"2026-12-02","tags":[],"text":""}`)
	if n := s.count(t, "journal_days"); n != 2 {
		t.Fatalf("journal days = %d after an empty save, want 2", n)
	}

	for _, body := range []string{
		`{}`, `{"tags":[]}`, `{"text":""}`, `{"tags":null,"text":""}`, `{"tags":[],"text":null}`, `{"tags":[1],"text":""}`,
		`{"tags":[],"text":"","more":1}`, `{"tags":["a_b"],"text":""}`, `{"tags":["a","b","c","d","e","f","g","h","i"],"text":""}`,
		`{"tags":[],"text":"` + strings.Repeat("a", 501) + `"}`, `{"tags":[],"text":"\u0000"}`,
	} {
		want("PUT", "/api/journal/2026-12-01", "", body, "app", 400, "invalid_body")
	}
	tomorrow := health.DayOf(time.Now()).AddDate(0, 0, 1).Format(health.DateLayout)
	for _, date := range []string{"nope", "2026-02-30", tomorrow} {
		want("PUT", "/api/journal/"+date, "", `{"tags":["ill"],"text":""}`, "app", 400, "invalid_date")
	}
	want("PUT", "/api/journal/2026-12-01", "", `{"tags":["ill"],"text":""}`, "dashboard", 403, "forbidden")
	want("PUT", "/api/journal/2026-12-01", "", `{"tags":[],"text":"`+strings.Repeat("a", 17<<10)+`"}`, "app", 413, "payload_too_large")
	want("GET", "/api/journal", "from=2026-12-01", "", "app", 400, "invalid_date")
	want("GET", "/api/journal", "from=2026-12-02&to=2026-12-01", "", "app", 400, "invalid_range")
	want("GET", "/api/journal", "from=2025-01-01&to=2026-12-01", "", "app", 400, "range_too_large")
	want("GET", "/api/journal/2026-12-01", "", "", "app", 405, "method_not_allowed")
	want("POST", "/api/journal", "", "", "app", 405, "method_not_allowed")
	want("POST", "/api/journal/effects", "", "", "app", 405, "method_not_allowed")
}

func TestBriefsRouteWithoutAI(t *testing.T) {
	s := newStack(t)
	rec := s.get(t, appClient, "/api/briefs", "date=2026-12-07")
	if want := `{"dayKey":"2026-12-07","morning":null,"week":null,"writing":false}`; rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("not set up = %d %s", rec.Code, rec.Body.String())
	}
	if rec := s.get(t, appClient, "/api/briefs", "date=nope"); rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
		t.Fatalf("bad date = %d %s", rec.Code, rec.Body.String())
	}
	if rec := s.get(t, dashboardClient, "/api/briefs", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("dashboard = %d %s", rec.Code, rec.Body.String())
	}
	if rec := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/briefs", "", nil, "")); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body.String())
	}
}
