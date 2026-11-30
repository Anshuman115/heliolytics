package middleware

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"
)

// Reasons recorded on Outcome and written to the access log.
const (
	ReasonAuthMalformed    = "auth_malformed"
	ReasonAuthMissing      = "auth_missing"
	ReasonAuthReplay       = "auth_replay"
	ReasonAuthSignature    = "auth_signature"
	ReasonAuthTime         = "auth_time"
	ReasonAuthUnknownKey   = "auth_unknown_key"
	ReasonBodyBusy         = "body_busy"
	ReasonBodyHash         = "body_hash"
	ReasonBodyInvalid      = "body_invalid"
	ReasonForbiddenWrite   = "forbidden_write"
	ReasonInternal         = "internal"
	ReasonMethodNotAllowed = "method_not_allowed"
	ReasonNonceError       = "nonce_error"
	ReasonNotFound         = "not_found"
	ReasonPanic            = "panic"
	ReasonProxyHeader      = "proxy_header"
	ReasonRateLimitedIP    = "rate_limited_ip"
	ReasonRateLimitedKey   = "rate_limited_key"
	ReasonRequestTimeout   = "request_timeout"
)

type Outcome struct {
	mu     sync.Mutex
	route  string
	kid    string
	reason string
	client string
}

func (o *Outcome) SetRoute(route string) {
	o.mu.Lock()
	o.route = route
	o.mu.Unlock()
}

func (o *Outcome) SetKid(kid string) {
	o.mu.Lock()
	o.kid = kid
	o.mu.Unlock()
}

func (o *Outcome) SetReason(reason string) {
	o.mu.Lock()
	o.reason = reason
	o.mu.Unlock()
}

func (o *Outcome) SetClient(client string) {
	o.mu.Lock()
	o.client = client
	o.mu.Unlock()
}

// snapshot returns route, kid, reason and client, with "-" for unset fields.
func (o *Outcome) snapshot() (route, kid, reason, client string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return orDash(o.route), orDash(o.kid), orDash(o.reason), orDash(o.client)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

type outcomeKey struct{}

func withOutcome(ctx context.Context, o *Outcome) context.Context {
	return context.WithValue(ctx, outcomeKey{}, o)
}

func OutcomeFrom(r *http.Request) *Outcome {
	if o, ok := r.Context().Value(outcomeKey{}).(*Outcome); ok {
		return o
	}
	return &Outcome{}
}

// RequestLog writes exactly one access line per request. It logs the resolved
// route, the final status, the duration and safe identity fields, never the
// query string, headers, body or user agent.
func RequestLog(logger *log.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = log.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			outcome := &Outcome{}
			start := time.Now()
			recorder := &statusWriter{ResponseWriter: w}
			next.ServeHTTP(recorder, r.WithContext(withOutcome(r.Context(), outcome)))

			status, bytes := recorder.State()
			if status == 0 {
				status = http.StatusOK
			}
			route, kid, reason, client := outcome.snapshot()
			logger.Printf(
				"access method=%s route=%s status=%d bytes=%d duration=%s client=%s kid=%s reason=%s",
				r.Method, route, status, bytes, time.Since(start).Round(time.Microsecond), client, kid, reason,
			)
		})
	}
}

type statusWriter struct {
	http.ResponseWriter
	mu      sync.Mutex
	status  int
	bytes   int64
	written bool
}

func (w *statusWriter) HeaderWritten() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.written
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(code int) {
	w.mu.Lock()
	if w.written {
		w.mu.Unlock()
		return
	}
	w.written = true
	w.status = code
	w.mu.Unlock()
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	if !w.written {
		w.written = true
		w.status = http.StatusOK
	}
	w.mu.Unlock()
	n, err := w.ResponseWriter.Write(p)
	w.mu.Lock()
	w.bytes += int64(n)
	w.mu.Unlock()
	return n, err
}

func (w *statusWriter) State() (status int, bytes int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.status, w.bytes
}
