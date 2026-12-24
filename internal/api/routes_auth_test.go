package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	validProfileBody = `{"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":null}`
	testPassword     = "a long test password"
)

// unreadBody fails the test when a refused request has its body read.
type unreadBody struct{ t *testing.T }

func (b unreadBody) Read([]byte) (int, error) {
	b.t.Error("a refused request read its body")
	return 0, errors.New("unexpected read")
}

type blockingProfile struct {
	entered chan struct{}
	release chan struct{}
}

func (b *blockingProfile) update(context.Context, store.ProfilePatch) error {
	close(b.entered)
	<-b.release
	return nil
}

func authMux(t *testing.T, devices middleware.DeviceStore) (http.Handler, *stubProfile) {
	t.Helper()
	profile := &stubProfile{}
	return newMux(offlineStore(t), testConfig(), (&stubIngest{}).run, profile.update, devices), profile
}

func TestRefusedWritesNeverReadTheBody(t *testing.T) {
	cases := []struct {
		name          string
		authorization string
		devices       fakeDevices
		status        int
		code          string
	}{
		{"missing token", "", fakeDevices{}, http.StatusUnauthorized, "unauthorized"},
		{"malformed token", "Bearer nope", fakeDevices{}, http.StatusUnauthorized, "unauthorized"},
		{"unknown token", "Bearer " + testToken("other"), fakeDevices{}, http.StatusUnauthorized, "unauthorized"},
		{"dashboard write", "Bearer " + testToken(auth.ClientDashboard), fakeDevices{}, http.StatusForbidden, "forbidden"},
		{"database failure", "Bearer " + testToken(auth.ClientApp), fakeDevices{err: errors.New("down")},
			http.StatusInternalServerError, "internal"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux, profile := authMux(t, tc.devices)
			req := httptest.NewRequest(http.MethodPut, "/api/profile", unreadBody{t})
			req.Header.Set("Content-Type", "application/json")
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			recorder := serve(mux, req)
			if recorder.Code != tc.status || errorCode(t, recorder) != tc.code {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if profile.calls != 0 {
				t.Fatal("a refused write reached the handler")
			}
		})
	}
}

func TestEveryDataRouteNeedsAToken(t *testing.T) {
	mux, _ := authMux(t, fakeDevices{})
	for _, target := range []string{"/api/daily-metrics", "/api/profile", "/api/sleep/abc", "/api/metrics/hrv/trend"} {
		recorder := serve(mux, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("%s status = %d", target, recorder.Code)
		}
	}
}

func TestGetWithBodyIsInvalidBody(t *testing.T) {
	mux, _ := authMux(t, fakeDevices{})
	req := httptest.NewRequest(http.MethodGet, "/api/metrics/coverage", strings.NewReader("surprise"))
	authorize(req, auth.ClientApp)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_body" {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestResponsesAreNeverCached(t *testing.T) {
	mux, _ := authMux(t, fakeDevices{})
	for _, target := range []string{"/health", "/api/profile", "/nope"} {
		header := serve(mux, httptest.NewRequest(http.MethodGet, target, nil)).Header()
		if header.Get("Cache-Control") != "no-store" || header.Get("Strict-Transport-Security") == "" {
			t.Fatalf("%s headers = %v", target, header)
		}
	}
}

func TestRateLimitPerDevice(t *testing.T) {
	cfg := testConfig()
	cfg.RateLimitPerDevicePerMin = 1
	mux := newMux(offlineStore(t), cfg, (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	put := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/profile", strings.NewReader(validProfileBody))
		req.Header.Set("Content-Type", "application/json")
		authorize(req, auth.ClientApp)
		return serve(mux, req)
	}
	if recorder := put(); recorder.Code != http.StatusNoContent {
		t.Fatalf("first status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	recorder := put()
	if recorder.Code != http.StatusTooManyRequests || recorder.Header().Get("Retry-After") == "" {
		t.Fatalf("second status = %d headers = %v", recorder.Code, recorder.Header())
	}
}

func TestBodySlotsReturn503WhenFull(t *testing.T) {
	blocking := &blockingProfile{entered: make(chan struct{}), release: make(chan struct{})}
	cfg := testConfig()
	cfg.MaxConcurrentBodyReads = 1
	mux := newMux(offlineStore(t), cfg, (&stubIngest{}).run, blocking.update, fakeDevices{})
	put := func() *http.Request {
		req := httptest.NewRequest(http.MethodPut, "/api/profile", strings.NewReader(validProfileBody))
		req.Header.Set("Content-Type", "application/json")
		authorize(req, auth.ClientApp)
		return req
	}

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- serve(mux, put()) }()
	select {
	case <-blocking.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first request never reached the handler")
	}
	rejected := serve(mux, put())
	if rejected.Code != http.StatusServiceUnavailable || errorCode(t, rejected) != "server_busy" ||
		rejected.Header().Get("Retry-After") != "1" {
		t.Fatalf("second status = %d body = %s", rejected.Code, rejected.Body.String())
	}
	close(blocking.release)
	if recorder := <-done; recorder.Code != http.StatusNoContent {
		t.Fatalf("first status = %d body = %s", recorder.Code, recorder.Body.String())
	}
}

func postLogin(mux http.Handler, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return serve(mux, req)
}

func loginBody(password, client string) string {
	return `{"password":"` + password + `","deviceName":"Pixel 9","client":"` + client + `"}`
}

// realMux uses the store for tokens, as the server does.
func realMux(st *store.Store) http.Handler {
	return NewMux(st, testConfig(), (&stubIngest{}).run, (&stubProfile{}).update)
}

func withToken(method, target, token string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func TestLoginLifecycle(t *testing.T) {
	st := testStore(t)
	mux := realMux(st)
	ctx := t.Context()

	recorder := postLogin(mux, loginBody(testPassword, "app"))
	if recorder.Code != http.StatusServiceUnavailable || errorCode(t, recorder) != "not_set_up" {
		t.Fatalf("before setup: %d %s", recorder.Code, recorder.Body.String())
	}
	if err := st.SetPassword(ctx, auth.HashPassword(testPassword)); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	recorder = postLogin(mux, loginBody("not the password", "app"))
	if recorder.Code != http.StatusUnauthorized || errorCode(t, recorder) != "wrong_password" {
		t.Fatalf("wrong password: %d %s", recorder.Code, recorder.Body.String())
	}

	signIn := func(client string) loginResponse {
		t.Helper()
		recorder := postLogin(mux, loginBody(testPassword, client))
		if recorder.Code != http.StatusOK {
			t.Fatalf("login: %d %s", recorder.Code, recorder.Body.String())
		}
		var body loginResponse
		decodeJSON(t, recorder, &body)
		return body
	}
	app, dashboard := signIn("app"), signIn("dashboard")
	if app.Token == dashboard.Token || app.ServerID == "" || app.ServerID != dashboard.ServerID {
		t.Fatalf("app = %+v dashboard = %+v", app, dashboard)
	}
	for _, token := range []string{app.Token, dashboard.Token} {
		if recorder := serve(mux, withToken(http.MethodGet, "/api/metrics/coverage", token)); recorder.Code != http.StatusOK {
			t.Fatalf("read: %d %s", recorder.Code, recorder.Body.String())
		}
	}

	// A read-only client can still sign itself out.
	if recorder := serve(mux, withToken(http.MethodPost, "/api/auth/logout", dashboard.Token)); recorder.Code != http.StatusNoContent {
		t.Fatalf("logout: %d %s", recorder.Code, recorder.Body.String())
	}
	if recorder := serve(mux, withToken(http.MethodGet, "/api/metrics/coverage", dashboard.Token)); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("read after logout: %d", recorder.Code)
	}

	// A new password signs out the devices that are left, and the server ID stays.
	if err := st.SetPassword(ctx, auth.HashPassword(testPassword)); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	if recorder := serve(mux, withToken(http.MethodGet, "/api/metrics/coverage", app.Token)); recorder.Code != http.StatusUnauthorized {
		t.Fatalf("read after a password change: %d", recorder.Code)
	}
	if again := signIn("app"); again.ServerID != app.ServerID {
		t.Fatalf("server ID changed from %s to %s", app.ServerID, again.ServerID)
	}
}

func TestLoginRejectsInvalidBodies(t *testing.T) {
	for name, body := range map[string]string{
		"empty":            ``,
		"missing client":   `{"password":"x","deviceName":"y"}`,
		"unknown client":   loginBody(testPassword, "admin"),
		"extra field":      `{"password":"x","deviceName":"y","client":"app","role":"admin"}`,
		"empty password":   loginBody("", "app"),
		"blank name":       `{"password":"x","deviceName":"  ","client":"app"}`,
		"terminal escape":  `{"password":"x","deviceName":"\u001b[2J","client":"app"}`,
		"long device name": `{"password":"x","deviceName":"` + strings.Repeat("a", 65) + `","client":"app"}`,
	} {
		t.Run(name, func(t *testing.T) {
			mux, _ := authMux(t, fakeDevices{})
			recorder := postLogin(mux, body)
			if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_body" {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestLoginIsLimitedPerClient(t *testing.T) {
	mux, _ := authMux(t, fakeDevices{})
	for i := range loginLimit {
		if recorder := postLogin(mux, "{}"); recorder.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d: %d", i, recorder.Code)
		}
	}
	recorder := postLogin(mux, "{}")
	if recorder.Code != http.StatusTooManyRequests || errorCode(t, recorder) != "rate_limited" {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if retry := recorder.Header().Get("Retry-After"); retry != "90" {
		t.Fatalf("Retry-After = %q, want 90", retry)
	}
}
