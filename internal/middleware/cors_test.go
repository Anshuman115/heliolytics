package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCORS(t *testing.T) {
	const listed = "https://dash.example.com"
	cases := []struct {
		name          string
		origins       []string
		method        string
		origin        string
		requestMethod string
		allowOrigin   string
		preflight     bool
	}{
		{name: "listed GET", origins: []string{listed}, method: http.MethodGet, origin: listed, allowOrigin: listed},
		{name: "preflight", origins: []string{listed}, method: http.MethodOptions, origin: listed,
			requestMethod: http.MethodPost, allowOrigin: listed, preflight: true},
		{name: "OPTIONS without request method", origins: []string{listed}, method: http.MethodOptions, origin: listed,
			allowOrigin: listed},
		{name: "unlisted GET", origins: []string{listed}, method: http.MethodGet, origin: "https://evil.example.com"},
		{name: "unlisted preflight", origins: []string{listed}, method: http.MethodOptions,
			origin: "https://evil.example.com", requestMethod: http.MethodGet},
		{name: "prefix of a listed origin", origins: []string{listed}, method: http.MethodGet, origin: listed + ".evil.com"},
		{name: "no origin", origins: []string{listed}, method: http.MethodGet},
		{name: "empty list", method: http.MethodOptions, origin: listed, requestMethod: http.MethodGet},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reached := false
			handler := CORS(tc.origins, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				w.WriteHeader(http.StatusTeapot)
			}))
			req := httptest.NewRequest(tc.method, "/api/sleep", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.requestMethod != "" {
				req.Header.Set("Access-Control-Request-Method", tc.requestMethod)
			}
			recorder := httptest.NewRecorder()
			recorder.Header().Set("Vary", "Accept-Encoding")
			handler.ServeHTTP(recorder, req)

			status := http.StatusTeapot
			if tc.preflight {
				status = http.StatusNoContent
			}
			if recorder.Code != status || reached == tc.preflight {
				t.Fatalf("status = %d reached = %v", recorder.Code, reached)
			}
			exposed, methods, allowed, maxAge := "", "", "", ""
			if tc.allowOrigin != "" {
				exposed = "Retry-After"
			}
			if tc.preflight {
				methods, allowed, maxAge = "GET, POST", "Authorization, Content-Type", "7200"
			}
			header := recorder.Header()
			for name, want := range map[string]string{
				"Access-Control-Allow-Origin":      tc.allowOrigin,
				"Access-Control-Expose-Headers":    exposed,
				"Access-Control-Allow-Methods":     methods,
				"Access-Control-Allow-Headers":     allowed,
				"Access-Control-Max-Age":           maxAge,
				"Access-Control-Allow-Credentials": "",
			} {
				if got := header.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
			if vary := header.Values("Vary"); len(vary) != 2 || vary[1] != "Origin" {
				t.Errorf("Vary = %v", vary)
			}
		})
	}
}
