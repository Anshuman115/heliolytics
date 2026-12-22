package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/config"
)

func TestBrowserAccess(t *testing.T) {
	listed := config.Defaults().DashboardOrigins[0]
	const unlisted = "https://evil.example.com"
	cfg := testConfig()
	cfg.DashboardOrigins = []string{listed}
	mux := newMux(offlineStore(t), cfg, (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})

	cases := []struct {
		name          string
		method        string
		path          string
		origin        string
		requestMethod string
		status        int
		allowOrigin   string
	}{
		{"version", http.MethodGet, "/version", listed, "", http.StatusOK, listed},
		{"login preflight", http.MethodOptions, "/api/auth/login", listed, http.MethodPost, http.StatusNoContent, listed},
		{"data preflight", http.MethodOptions, "/api/daily-metrics", listed, http.MethodGet, http.StatusNoContent, listed},
		{"refused token", http.MethodGet, "/api/daily-metrics", listed, "", http.StatusUnauthorized, listed},
		{"unknown path", http.MethodGet, "/nope", listed, "", http.StatusNotFound, listed},
		{"unlisted GET", http.MethodGet, "/version", unlisted, "", http.StatusOK, ""},
		{"unlisted preflight", http.MethodOptions, "/api/daily-metrics", unlisted, http.MethodGet,
			http.StatusMethodNotAllowed, ""},
		{"no origin", http.MethodGet, "/version", "", "", http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.requestMethod != "" {
				req.Header.Set("Access-Control-Request-Method", tc.requestMethod)
				req.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
			}
			recorder := serve(mux, req)
			header := recorder.Header()
			if recorder.Code != tc.status {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if got := header.Get("Access-Control-Allow-Origin"); got != tc.allowOrigin {
				t.Fatalf("allow origin = %q, want %q", got, tc.allowOrigin)
			}
			if header.Get("Vary") != "Origin" || header.Get("Cache-Control") != "no-store" ||
				header.Get("Strict-Transport-Security") == "" {
				t.Fatalf("headers = %v", header)
			}
		})
	}
}

func TestBrowserCanReadRetryAfter(t *testing.T) {
	cfg := testConfig()
	cfg.DashboardOrigins = config.Defaults().DashboardOrigins
	cfg.RateLimitPerDevicePerMin = 1
	mux := newMux(offlineStore(t), cfg, (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	put := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/profile", strings.NewReader(validProfileBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", cfg.DashboardOrigins[0])
		authorize(req, auth.ClientApp)
		return serve(mux, req)
	}
	put()
	recorder := put()
	header := recorder.Header()
	if recorder.Code != http.StatusTooManyRequests || header.Get("Retry-After") == "" ||
		header.Get("Access-Control-Expose-Headers") != "Retry-After" ||
		header.Get("Access-Control-Allow-Origin") != cfg.DashboardOrigins[0] {
		t.Fatalf("status = %d headers = %v", recorder.Code, header)
	}
}
