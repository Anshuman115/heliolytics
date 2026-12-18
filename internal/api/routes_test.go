package api

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/middleware"
)

func TestNewMuxPanicsOnNilDependency(t *testing.T) {
	keys := testKeys()
	cfg := testConfig(keys)
	st := offlineStore(t)
	ingest := (&stubIngest{}).run
	profile := (&stubProfile{}).update

	cases := []struct {
		name  string
		build func()
	}{
		{"store", func() { NewMux(nil, cfg, ingest, profile) }},
		{"ingest", func() { NewMux(st, cfg, nil, profile) }},
		{"profile", func() { NewMux(st, cfg, ingest, nil) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected a panic for a nil dependency")
				}
			}()
			tc.build()
		})
	}
}

func TestHealthIsPublicText(t *testing.T) {
	mux := newMux(offlineStore(t), testConfig(testKeys()), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	recorder := serve(mux, httptest.NewRequest(http.MethodGet, "/health", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if body := recorder.Body.String(); body != "ok" {
		t.Fatalf("body = %q, want ok", body)
	}
	if contentType := recorder.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "text/plain") {
		t.Fatalf("content type = %q", contentType)
	}
}

func TestVersionReportsNullsWithoutBuildMetadata(t *testing.T) {
	mux := newMux(offlineStore(t), testConfig(testKeys()), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	recorder := serve(mux, httptest.NewRequest(http.MethodGet, "/version", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var body struct {
		Commit  *string `json:"commit"`
		BuiltAt *string `json:"builtAt"`
	}
	decodeJSON(t, recorder, &body)
	if body.Commit != nil || body.BuiltAt != nil {
		t.Fatalf("commit=%v builtAt=%v, want nulls", body.Commit, body.BuiltAt)
	}
}

func TestVersionReportsInjectedMetadata(t *testing.T) {
	cfg := testConfig(testKeys())
	cfg.Commit = "local-w2"
	cfg.BuiltAt = "2026-10-20T00:00:00Z"
	mux := newMux(offlineStore(t), cfg, (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	recorder := serve(mux, httptest.NewRequest(http.MethodGet, "/version", nil))
	var body struct {
		Commit  *string `json:"commit"`
		BuiltAt *string `json:"builtAt"`
	}
	decodeJSON(t, recorder, &body)
	if body.Commit == nil || *body.Commit != "local-w2" {
		t.Fatalf("commit = %v", body.Commit)
	}
	if body.BuiltAt == nil || *body.BuiltAt != "2026-10-20T00:00:00Z" {
		t.Fatalf("builtAt = %v", body.BuiltAt)
	}
}

func TestUnknownAndDeletedPathsAreJSON404(t *testing.T) {
	nonces := newFakeNonces()
	mux := newMux(offlineStore(t), testConfig(testKeys()), (&stubIngest{}).run, (&stubProfile{}).update, nonces)

	paths := []string{
		"/api/reparse", "/api/strain", "/api/recovery",
		"/api/metrics/hrv", "/api/metrics/rhr", "/api/metrics/vo2max",
		"/api/metrics/workouts", "/api/metrics/activity-sessions",
		"/api/daily-health-scores",
		"/api/daily-metrics/", "/api//daily-metrics", "/api/../daily-metrics",
		"/api/goals/", "/api/steps/", "/api/wear-segments/",
		"/api", "/",
	}
	for _, path := range paths {
		recorder := serve(mux, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404", path, recorder.Code)
		}
		if code := errorCode(t, recorder); code != "not_found" {
			t.Fatalf("%s code = %q, want not_found", path, code)
		}
	}
	if calls := nonces.consumeCount(); calls != 0 {
		t.Fatalf("nonce consumed %d times on unknown paths", calls)
	}
}

func TestWrongMethodIsJSON405WithAllow(t *testing.T) {
	nonces := newFakeNonces()
	mux := newMux(offlineStore(t), testConfig(testKeys()), (&stubIngest{}).run, (&stubProfile{}).update, nonces)

	cases := []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPost, "/api/daily-metrics", http.MethodGet},
		{http.MethodDelete, "/api/sleep", http.MethodGet},
		{http.MethodOptions, "/api/metrics/series", http.MethodGet},
		{http.MethodHead, "/api/daily-metrics", http.MethodGet},
		{http.MethodGet, "/api/ingest", http.MethodPost},
		{http.MethodPost, "/api/profile", "GET, PUT"},
		{http.MethodDelete, "/api/profile", "GET, PUT"},
		{http.MethodPost, "/api/hr-zones", http.MethodGet},
		{http.MethodPut, "/api/hr-zones", http.MethodGet},
		{http.MethodPost, "/api/goals", "GET, PUT"},
		{http.MethodHead, "/api/goals", "GET, PUT"},
		{http.MethodPost, "/api/steps", http.MethodGet},
		{http.MethodDelete, "/api/steps", http.MethodGet},
		{http.MethodPost, "/api/recovery-time", http.MethodGet},
		{http.MethodPost, "/api/floors", http.MethodGet},
		{http.MethodPost, "/api/on-your-feet", http.MethodGet},
		{http.MethodPost, "/api/distance", http.MethodGet},
		{http.MethodPut, "/api/wear-segments", http.MethodGet},
		{http.MethodPut, "/api/metrics/coverage", http.MethodGet},
	}
	for _, tc := range cases {
		recorder := serve(mux, httptest.NewRequest(tc.method, tc.path, nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s status = %d, want 405", tc.method, tc.path, recorder.Code)
		}
		if allow := recorder.Header().Get("Allow"); allow != tc.allow {
			t.Fatalf("%s %s allow = %q, want %q", tc.method, tc.path, allow, tc.allow)
		}
		if tc.method == http.MethodHead {
			continue
		}
		if code := errorCode(t, recorder); code != "method_not_allowed" {
			t.Fatalf("%s %s code = %q", tc.method, tc.path, code)
		}
	}
	if calls := nonces.consumeCount(); calls != 0 {
		t.Fatalf("nonce consumed %d times on rejected methods", calls)
	}
}

func TestRangeValidationRejectsBadInput(t *testing.T) {
	keys := testKeys()
	nonces := newFakeNonces()
	mux := newMux(offlineStore(t), testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, nonces)

	cases := []struct {
		target string
		code   string
	}{
		{"/api/daily-metrics?from=2026-10-01", "invalid_date"},
		{"/api/daily-metrics?to=2026-10-01", "invalid_date"},
		{"/api/daily-metrics?from=&to=", "invalid_date"},
		{"/api/daily-metrics?from=2026-1-5&to=2026-10-01", "invalid_date"},
		{"/api/daily-metrics?from=2026-02-30&to=2026-03-01", "invalid_date"},
		{"/api/daily-metrics?from=2026-10-01&to=2026-10-01&from=2026-10-02", "invalid_date"},
		{"/api/daily-metrics?from=2026-10-05&to=2026-10-01", "invalid_range"},
		{"/api/daily-metrics?from=2024-01-01&to=2025-01-01", "range_too_large"},
		{"/api/metrics/hr?from=2026-01-01&to=2026-02-01", "range_too_large"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		signRequest(t, keys, "phone", req, nil)
		recorder := serve(mux, req)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400", tc.target, recorder.Code)
		}
		if code := errorCode(t, recorder); code != tc.code {
			t.Fatalf("%s code = %q, want %q", tc.target, code, tc.code)
		}
	}
	if calls := nonces.consumeCount(); calls != len(cases) {
		t.Fatalf("nonce consumed %d times on invalid ranges, want %d", calls, len(cases))
	}
}

func TestDefaultRangeIsThirtyISTDays(t *testing.T) {
	now := time.Date(2026, 10, 19, 18, 45, 0, 0, time.UTC)
	handler := &metricsHandler{now: func() time.Time { return now }}
	from, to, failure := handler.rangeBounds(
		httptest.NewRequest(http.MethodGet, "/api/daily-metrics", nil), maxDailyRangeDays)
	if failure != nil {
		t.Fatalf("default range rejected: %v", failure)
	}
	if formatDay(from) != "2026-09-21" || formatDay(to) != "2026-10-20" {
		t.Fatalf("from=%s to=%s, want 2026-09-21 and 2026-10-20", formatDay(from), formatDay(to))
	}
}

func TestRangeCapsAcceptExactBoundaries(t *testing.T) {
	handler := &metricsHandler{now: time.Now}
	cases := []struct {
		name    string
		target  string
		maxDays int
	}{
		{"same day", "/api/daily-metrics?from=2026-10-20&to=2026-10-20", maxDailyRangeDays},
		{"leap day", "/api/daily-metrics?from=2024-02-28&to=2024-03-01", maxDailyRangeDays},
		{"366 days", "/api/daily-metrics?from=2024-01-01&to=2024-12-31", maxDailyRangeDays},
		{"31 samples", "/api/metrics/hr?from=2026-10-01&to=2026-10-31", maxSampleRangeDays},
	}
	for _, tc := range cases {
		_, _, failure := handler.rangeBounds(httptest.NewRequest(http.MethodGet, tc.target, nil), tc.maxDays)
		if failure != nil {
			t.Fatalf("%s rejected: %s", tc.name, failure.Code)
		}
	}
}

func patternTestRoutes() map[string]map[string]routeEntry {
	echo := func(label string, params ...string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(params) == 0 {
				_, _ = io.WriteString(w, label)
				return
			}
			values := make([]string, 0, len(params))
			for _, name := range params {
				values = append(values, name+"="+pathParam(r, name))
			}
			_, _ = io.WriteString(w, label+" "+strings.Join(values, ","))
		})
	}
	return map[string]map[string]routeEntry{
		"/api/sleep/deleted":      {http.MethodGet: {handler: echo("deleted")}},
		"/api/sleep/{id}":         {http.MethodGet: {handler: echo("sleep", "id")}},
		"/api/sleep/{id}/restore": {http.MethodDelete: {handler: echo("restore", "id")}},
		"/api/sleep/{date}/score": {http.MethodGet: {handler: echo("score", "date")}},
	}
}

func TestRoutePatternsMatchLiteralAndParameters(t *testing.T) {
	router := newRouter(patternTestRoutes())
	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"literal beats pattern", http.MethodGet, "/api/sleep/deleted", "deleted"},
		{"single parameter", http.MethodGet, "/api/sleep/abc", "sleep id=abc"},
		{"parameter with restore", http.MethodDelete, "/api/sleep/abc/restore", "restore id=abc"},
		{"date parameter with score", http.MethodGet, "/api/sleep/2026-12-06/score", "score date=2026-12-06"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := serve(router, httptest.NewRequest(tc.method, tc.path, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d body = %s, want 200", recorder.Code, recorder.Body.String())
			}
			if body := recorder.Body.String(); body != tc.body {
				t.Fatalf("body = %q, want %q", body, tc.body)
			}
		})
	}
}

func TestRoutePatternsRejectMalformedPaths(t *testing.T) {
	router := newRouter(patternTestRoutes())
	paths := []string{"/api/sleep/", "/api/sleep//restore", "/api/sleep/a/b/c"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			recorder := serve(router, httptest.NewRequest(http.MethodGet, path, nil))
			if recorder.Code != http.StatusNotFound {
				t.Fatalf("status = %d body = %s, want 404", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != "not_found" {
				t.Fatalf("code = %q, want not_found", code)
			}
		})
	}
}

func TestRoutePatternWrongMethodIs405WithAllow(t *testing.T) {
	router := newRouter(patternTestRoutes())
	cases := []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPost, "/api/sleep/abc", http.MethodGet},
		{http.MethodGet, "/api/sleep/abc/restore", http.MethodDelete},
		{http.MethodPut, "/api/sleep/2026-12-06/score", http.MethodGet},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			recorder := serve(router, httptest.NewRequest(tc.method, tc.path, nil))
			if recorder.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d body = %s, want 405", recorder.Code, recorder.Body.String())
			}
			if allow := recorder.Header().Get("Allow"); allow != tc.allow {
				t.Fatalf("allow = %q, want %q", allow, tc.allow)
			}
			if code := errorCode(t, recorder); code != "method_not_allowed" {
				t.Fatalf("code = %q, want method_not_allowed", code)
			}
		})
	}
}

func TestRoutePatternUnsignedRequestIs401BeforeHandler(t *testing.T) {
	keys := testKeys()
	guard := middleware.NewGuard(middleware.Guard{
		Keys:     keys,
		Policy:   middleware.IPPolicy{},
		IPLimit:  middleware.NewLimiter(1000, middleware.MaxIPKeys, time.Now),
		KeyLimit: middleware.NewLimiter(1000, len(keys.Kids()), time.Now),
		Slots:    middleware.NewSemaphore(2),
		Nonces:   newFakeNonces(),
	})
	called := 0
	router := newRouter(map[string]map[string]routeEntry{
		"/api/sleep/{id}": {
			http.MethodGet: {
				protected: true,
				handler: guard.Protect(0, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					called++
				})),
			},
		},
	})
	recorder := serve(router, httptest.NewRequest(http.MethodGet, "/api/sleep/abc", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body = %s, want 401", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, recorder); code != "unauthorized" {
		t.Fatalf("code = %q, want unauthorized", code)
	}
	if called != 0 {
		t.Fatalf("handler called %d times, want 0", called)
	}
}

func TestRoutePatternOutcomeLabelIsPattern(t *testing.T) {
	var buffer bytes.Buffer
	handler := middleware.RequestLog(log.New(&buffer, "", 0))(newRouter(patternTestRoutes()))
	recorder := serve(handler, httptest.NewRequest(http.MethodGet, "/api/sleep/abc", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	line := buffer.String()
	if !strings.Contains(line, "route=/api/sleep/{id}") {
		t.Fatalf("log line %q missing pattern route", line)
	}
	if strings.Contains(line, "route=/api/sleep/abc") {
		t.Fatalf("log line %q leaked raw path", line)
	}
}
