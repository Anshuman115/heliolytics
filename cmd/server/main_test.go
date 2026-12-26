package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
)

type syncBuffer struct {
	mu   sync.Mutex
	text string
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.text += string(p)
	return len(p), nil
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text
}

func newLogger(w io.Writer) *log.Logger {
	return log.New(w, "", log.LstdFlags)
}

func awaitText(t *testing.T, buffer *syncBuffer, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buffer.String(), want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("log never contained %q: %q", want, buffer.String())
}

func serveHealth(t *testing.T, status int, body string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return "http://" + listener.Addr().String() + "/health"
}

func healthAddr(t *testing.T, target string) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatalf("parse %q: %v", target, err)
	}
	return u.Host
}

func TestCheckHealthAcceptsDocumentedBody(t *testing.T) {
	for _, body := range []string{"ok", "ok\n"} {
		target := serveHealth(t, http.StatusOK, body)
		if err := checkHealth(context.Background(), target); err != nil {
			t.Fatalf("body %q: %v", body, err)
		}
	}
}

func TestCheckHealthRejectsFailures(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"server error", http.StatusInternalServerError, "ok"},
		{"empty body", http.StatusOK, ""},
		{"wrong body", http.StatusOK, "ready"},
		{"second newline", http.StatusOK, "ok\n\n"},
		{"trailing space", http.StatusOK, "ok "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := serveHealth(t, tc.status, tc.body)
			if err := checkHealth(context.Background(), target); err == nil {
				t.Fatalf("status %d body %q was accepted", tc.status, tc.body)
			}
		})
	}

	t.Run("refused", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		target := "http://" + listener.Addr().String() + "/health"
		if err := listener.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		if err := checkHealth(context.Background(), target); err == nil {
			t.Fatal("a closed listener was accepted")
		}
	})

	t.Run("deadline", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		blocked := make(chan struct{})
		server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-blocked
		})}
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(func() {
			close(blocked)
			_ = server.Close()
		})

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		target := "http://" + listener.Addr().String() + "/health"
		if err := checkHealth(ctx, target); err == nil {
			t.Fatal("a stalled handler was accepted")
		}
	})
}

func TestNewHandlerRejectsNilStore(t *testing.T) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("newHandler accepted a nil store")
		}
		if text := fmt.Sprint(recovered); text != "api.NewMux: nil dependency" {
			t.Fatalf("panic = %q", text)
		}
	}()
	_ = newHandler(nil, config.Defaults())
}

func TestRunRejectsInvalidConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	var stderr syncBuffer
	if code := run(nil, nil, io.Discard, &stderr); code == 0 {
		t.Fatal("run accepted an empty DATABASE_URL")
	}
	if !strings.Contains(stderr.String(), "DATABASE_URL") {
		t.Fatalf("error did not name the variable: %q", stderr.String())
	}
}

func TestAdminRejectsUnknownCommands(t *testing.T) {
	for _, args := range [][]string{{"unexpected"}, {"revoke"}, {"connect"}, {"devices", "extra"}, {"migrate", "now"}} {
		var stderr syncBuffer
		if code := run(args, nil, io.Discard, &stderr); code != 2 || !strings.Contains(stderr.String(), "set-password") {
			t.Fatalf("%v: exit = %d, stderr = %q", args, code, stderr.String())
		}
	}
}

// TestAdminLifecycle runs the owner commands the way setup does.
func TestAdminLifecycle(t *testing.T) {
	t.Setenv("DATABASE_URL", testutil.NewDB(t))
	t.Setenv("APP_DB_PASSWORD", "it's a ' quoted \\ password")
	command := func(want int, input string, args ...string) string {
		t.Helper()
		var stdout, stderr syncBuffer
		if code := run(args, strings.NewReader(input), &stdout, &stderr); code != want {
			t.Fatalf("%v: exit = %d, want %d: %s", args, code, want, stderr.String())
		}
		return stdout.String() + stderr.String()
	}

	if out := command(0, "", "migrate"); !strings.Contains(out, "(0 changes applied)") {
		t.Fatalf("second migrate = %q", out)
	}
	if out := command(1, "short\n", "set-password"); !strings.Contains(out, "12 characters") {
		t.Fatalf("short password = %q", out)
	}
	command(0, "a long test password\n", "set-password")
	if out := command(0, "", "devices"); !strings.Contains(out, "no devices") {
		t.Fatalf("devices = %q", out)
	}

	st, err := store.New(t.Context(), os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	login, err := st.ServerLogin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := auth.CheckPassword(login.PasswordHash, "a long test password"); err != nil || !ok {
		t.Fatalf("the stored password does not match: ok=%v err=%v", ok, err)
	}
	_, token := auth.NewToken()
	if err := st.AddDevice(t.Context(), "Pixel 9", auth.ClientApp, token); err != nil {
		t.Fatal(err)
	}
	if out := command(0, "", "devices"); !strings.Contains(out, "Pixel 9") {
		t.Fatalf("devices = %q", out)
	}
	command(0, "", "revoke", "1")
	command(1, "", "revoke", "1")
	command(1, "", "revoke", "x")

	command(1, "", "connect", " ")
	out := command(0, "", "connect", "Claude", "https://health.example")
	mcpToken := regexp.MustCompile(`hlt_[A-Za-z0-9_-]{43}`).FindString(out)
	if mcpToken == "" || !strings.Contains(out, "https://health.example/mcp") {
		t.Fatalf("connect = %q", out)
	}
	device, found, err := st.FindDevice(t.Context(), sha256.Sum256([]byte(mcpToken)))
	if err != nil || !found || device.Client != auth.ClientMCP {
		t.Fatalf("connected device = %+v found=%v err=%v", device, found, err)
	}
	if out := command(0, "", "devices"); !strings.Contains(out, "Claude") || !strings.Contains(out, "mcp") {
		t.Fatalf("devices = %q", out)
	}
	command(0, "", "revoke", strconv.FormatInt(device.ID, 10))
}

func TestRunHealthcheckUsesProbeWithoutConfig(t *testing.T) {
	t.Setenv("DATABASE_URL", "")

	t.Setenv("ADDR", healthAddr(t, serveHealth(t, http.StatusOK, "ok")))

	var stderr syncBuffer
	if code := run([]string{"-healthcheck"}, nil, io.Discard, &stderr); code != 0 {
		t.Fatalf("healthcheck exit = %d, stderr = %q", code, stderr.String())
	}
}

func TestRunHealthcheckFailsWithoutAPI(t *testing.T) {
	t.Setenv("ADDR", healthAddr(t, serveHealth(t, http.StatusServiceUnavailable, "ok")))

	var stderr syncBuffer
	if code := run([]string{"-healthcheck"}, nil, io.Discard, &stderr); code == 0 {
		t.Fatal("healthcheck accepted a non-200 response")
	}
}

func TestServeStartsAndStopsBoundedly(t *testing.T) {
	t.Setenv("ADDR", "127.0.0.1:0")
	t.Setenv("DATABASE_URL", "postgres://nobody:nobody@127.0.0.1:1/heliolytics_test?sslmode=disable")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var stderr syncBuffer
	exited := make(chan int, 1)
	go func() { exited <- serve(ctx, cfg, newLogger(&stderr)) }()

	awaitText(t, &stderr, "api listening on")
	cancel()

	select {
	case code := <-exited:
		if code != 0 {
			t.Fatalf("serve exit = %d, log = %q", code, stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve did not stop after cancellation")
	}
}
