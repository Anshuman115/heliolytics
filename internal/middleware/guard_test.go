package middleware

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

type clientDevices struct{}

func guardToken(client auth.Client) string {
	return "hlt_" + (string(client) + strings.Repeat("-", 43))[:43]
}

func (clientDevices) FindDevice(_ context.Context, token auth.TokenHash) (auth.Device, bool, error) {
	for id, client := range []auth.Client{auth.ClientApp, auth.ClientDashboard, auth.ClientMCP} {
		if token == sha256.Sum256([]byte(guardToken(client))) {
			return auth.Device{ID: int64(id + 1), Client: client}, true, nil
		}
	}
	return auth.Device{}, false, nil
}

func testGuard(slots int) *Guard {
	return NewGuard(Guard{
		Devices: clientDevices{}, Slots: NewSemaphore(slots),
		IPLimit: NewLimiter(1000, time.Minute, 10, nil), DeviceLimit: NewLimiter(1000, time.Minute, 10, nil),
	})
}

func guardStatus(handler http.Handler, client auth.Client, method, contentType, body string) int {
	req := httptest.NewRequest(method, "/x", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+guardToken(client))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	return recorder.Code
}

func noContent(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }

func TestGuardClientRules(t *testing.T) {
	const ok, refused = http.StatusNoContent, http.StatusForbidden
	for _, tc := range []struct {
		name                string
		rule                Rule
		method              string
		app, dashboard, mcp int
	}{
		{"read", Rule{}, http.MethodGet, ok, ok, refused},
		{"write", Rule{}, http.MethodPost, ok, refused, refused},
		{"write for any client", Rule{AnyClient: true}, http.MethodPost, ok, ok, refused},
		{"only mcp", Rule{Only: auth.ClientMCP}, http.MethodPost, refused, refused, ok},
		{"only the app", Rule{Only: auth.ClientApp}, http.MethodGet, ok, refused, refused},
	} {
		handler := testGuard(1).Protect(tc.rule, http.HandlerFunc(noContent))
		for client, want := range map[auth.Client]int{
			auth.ClientApp: tc.app, auth.ClientDashboard: tc.dashboard, auth.ClientMCP: tc.mcp,
		} {
			if got := guardStatus(handler, client, tc.method, "", ""); got != want {
				t.Errorf("%s: %s got %d, want %d", tc.name, client, got, want)
			}
		}
	}
}

func TestQuickBodyFreesTheSlotBeforeTheHandler(t *testing.T) {
	for quick, want := range map[bool]int{true: http.StatusNoContent, false: http.StatusServiceUnavailable} {
		guard := testGuard(1)
		entered, release, done := make(chan string), make(chan struct{}), make(chan struct{})
		slow := guard.Protect(Rule{
			MaxBody: 64, QuickBody: quick,
			Prepare: func(_ *http.Request, body []byte) (any, error) { return body, nil },
		}, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			entered <- string(Payload(r).([]byte))
			<-release
		}))
		upload := guard.Protect(Rule{MaxBody: 64}, http.HandlerFunc(noContent))
		go func() {
			defer close(done)
			guardStatus(slow, auth.ClientApp, http.MethodPost, "application/json", `{"q":1}`)
		}()
		if body := <-entered; body != `{"q":1}` {
			t.Errorf("quick=%v: payload = %q", quick, body)
		}
		if got := guardStatus(upload, auth.ClientApp, http.MethodPost, "application/json", "{}"); got != want {
			t.Errorf("quick=%v: a second body got %d, want %d", quick, got, want)
		}
		close(release)
		<-done
		// The slot must be given back once, whoever freed it.
		if !guard.Slots.Acquire() || guard.Slots.Acquire() {
			t.Errorf("quick=%v: the guard did not leave exactly one free slot", quick)
		}
	}
}

func TestCharsetIsOptIn(t *testing.T) {
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Header.Get("Content-Type"))
	})
	strict := testGuard(1).Protect(Rule{MaxBody: 64}, echo)
	relaxed := testGuard(1).Protect(Rule{MaxBody: 64, Charset: true}, echo)
	for _, tc := range []struct {
		contentType     string
		strict, relaxed int
	}{
		{"application/json", 200, 200},
		{"application/json; charset=utf-8", 400, 200},
		{`application/json;charset="UTF-8"`, 400, 200},
		{"application/json; charset=latin1", 400, 400},
		{"application/json; charset=utf-8; x=1", 400, 400},
		{"text/plain; charset=utf-8", 400, 400},
	} {
		if got := guardStatus(strict, auth.ClientApp, http.MethodPost, tc.contentType, "{}"); got != tc.strict {
			t.Errorf("strict %q = %d, want %d", tc.contentType, got, tc.strict)
		}
		if got := guardStatus(relaxed, auth.ClientApp, http.MethodPost, tc.contentType, "{}"); got != tc.relaxed {
			t.Errorf("relaxed %q = %d, want %d", tc.contentType, got, tc.relaxed)
		}
	}
}
