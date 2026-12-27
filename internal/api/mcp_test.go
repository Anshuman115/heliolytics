package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// tunnelTransport signs requests in and sends the Host a tunnel would.
type tunnelTransport struct{ token string }

func (tt tunnelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = "health.example.ts.net"
	r.Header.Set("Authorization", "Bearer "+tt.token)
	r.Header.Set("Origin", "https://claude.ai")
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	return http.DefaultTransport.RoundTrip(r)
}

func mcpSession(t *testing.T, handler http.Handler, token string) *mcp.ClientSession {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: tunnelTransport{token}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callText(t *testing.T, session *mcp.ClientSession, name string, args any) (string, bool) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result.Content[0].(*mcp.TextContent).Text, result.IsError
}

func TestMCPSession(t *testing.T) {
	session := mcpSession(t, newMux(testStore(t), testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{}),
		testToken(auth.ClientMCP))
	if text := session.InitializeResult().Instructions; !strings.Contains(text, "IST") || !strings.Contains(text, "not diagnose") {
		t.Errorf("instructions = %q", text)
	}
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s has no read-only hint", tool.Name)
		}
	}
	for _, name := range []string{"get_profile", "get_day", "get_night", "get_temperature", "get_days", "compare_periods", "get_trend",
		"find_unusual_days", "list_workouts", "get_workout", "get_journal", "get_journal_effects"} {
		if !names[name] {
			t.Errorf("%s is not listed", name)
		}
	}
	text, failed := callText(t, session, "get_day", nil)
	if failed || !strings.Contains(text, `"todayIsPartial":true`) || !strings.Contains(text, `"recovery":null`) {
		t.Errorf("get_day = %s failed=%v", text, failed)
	}
	text, failed = callText(t, session, "get_day", map[string]any{"date": "yesterday"})
	if !failed || !strings.Contains(text, "YYYY-MM-DD") {
		t.Errorf("a bad date gave %q failed=%v", text, failed)
	}
}

func TestMCPHidesInternalErrors(t *testing.T) {
	var logs strings.Builder
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	tool := ai.Tool{ToolSpec: ai.ToolSpec{Name: "broken", Schema: map[string]any{"type": "object"}},
		Run: func(context.Context, json.RawMessage) (ai.Output, error) { return ai.Output{}, errors.New("db secret") }}
	text, failed := callText(t, mcpSession(t, mcpBehindGuard(tool), testToken(auth.ClientMCP)), "broken",
		map[string]any{"question": "private"})
	if !failed || strings.Contains(text, "secret") {
		t.Errorf("answer = %q failed=%v", text, failed)
	}
	if got := logs.String(); !strings.Contains(got, "tool=broken") || strings.Contains(got, "private") || strings.Contains(got, "secret") {
		t.Errorf("log = %q", logs.String())
	}
}

func mcpBehindGuard(tool ai.Tool) http.Handler {
	guard := middleware.NewGuard(middleware.Guard{
		Devices: fakeDevices{}, Slots: middleware.NewSemaphore(1),
		IPLimit:     middleware.NewLimiter(1000, time.Minute, 10, nil),
		DeviceLimit: middleware.NewLimiter(1000, time.Minute, 10, nil),
	})
	return guard.Protect(middleware.Rule{MaxBody: maxMCPBody, Charset: true, QuickBody: true, Only: auth.ClientMCP, Prepare: prepareMCP},
		newMCPHandler([]ai.Tool{tool}, ""))
}

func TestMCPToolStopsWithTheRequest(t *testing.T) {
	entered, stopped := make(chan struct{}), make(chan struct{})
	tool := ai.Tool{ToolSpec: ai.ToolSpec{Name: "slow", Schema: map[string]any{"type": "object"}},
		Run: func(ctx context.Context, _ json.RawMessage) (ai.Output, error) {
			close(entered)
			<-ctx.Done()
			close(stopped)
			return ai.Output{}, ctx.Err()
		}}
	ctx, cancel := context.WithCancel(t.Context())
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp",
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slow","arguments":{}}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	authorize(req, auth.ClientMCP)
	go mcpBehindGuard(tool).ServeHTTP(httptest.NewRecorder(), req)
	<-entered
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the tool went on after the request ended")
	}
}

func TestMCPAccess(t *testing.T) {
	st := testStore(t)
	token, hash := auth.NewToken()
	if err := st.AddDevice(t.Context(), "Claude", auth.ClientMCP, hash); err != nil {
		t.Fatal(err)
	}
	mux := realMux(st)
	post := func(handler http.Handler, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, req)
		return recorder
	}
	ok := post(mux, token)
	if ok.Code != http.StatusOK || ok.Header().Get("Cache-Control") != "no-store" ||
		ok.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("a valid token got %d %v: %s", ok.Code, ok.Header(), ok.Body)
	}
	device, _, err := st.FindDevice(t.Context(), hash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RemoveDevice(t.Context(), device.ID); err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"no": "", "a revoked": token} {
		got := post(mux, token)
		if got.Code != http.StatusUnauthorized || got.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s token got %d, WWW-Authenticate %q", name, got.Code, got.Header().Get("WWW-Authenticate"))
		}
	}
	fake := newMux(offlineStore(t), testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	for _, client := range []auth.Client{auth.ClientApp, auth.ClientDashboard} {
		if got := post(fake, testToken(client)); got.Code != http.StatusForbidden {
			t.Errorf("%s got %d on /mcp, want 403", client, got.Code)
		}
	}
}

func TestMCPTokenOpensNothingElse(t *testing.T) {
	mux := newMux(offlineStore(t), testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	checked := 0
	for path, methods := range mux.routes {
		for method, entry := range methods {
			if !entry.protected || path == "/mcp" {
				continue
			}
			req := httptest.NewRequest(method, strings.NewReplacer("{", "", "}", "").Replace(path), nil)
			authorize(req, auth.ClientMCP)
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, req)
			if recorder.Code != http.StatusForbidden {
				t.Errorf("%s %s = %d, want 403", method, path, recorder.Code)
			}
			checked++
		}
	}
	if checked < 50 {
		t.Fatalf("only %d routes checked", checked)
	}
}

func TestMCPToolPanicIsAFailedCall(t *testing.T) {
	var logs strings.Builder
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	tool := ai.Tool{ToolSpec: ai.ToolSpec{Name: "broken", Schema: map[string]any{"type": "object"}},
		Run: func(context.Context, json.RawMessage) (ai.Output, error) { panic("hrv 41") }}
	text, failed := callText(t, mcpSession(t, mcpBehindGuard(tool), testToken(auth.ClientMCP)), "broken", nil)
	if !failed || strings.Contains(text, "hrv") {
		t.Errorf("answer = %q failed=%v", text, failed)
	}
	if !strings.Contains(logs.String(), "tool=broken") || strings.Contains(logs.String(), "hrv 41") {
		t.Errorf("log = %q", logs.String())
	}
}
