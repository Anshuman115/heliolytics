package middleware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

type DeviceStore interface {
	FindDevice(ctx context.Context, token auth.TokenHash) (auth.Device, bool, error)
}

// PrepareFunc runs after the bounded body read. It may parse the body and
// return a value for the handler.
type PrepareFunc func(r *http.Request, body []byte) (any, error)

// Rule is what one route asks of the guard.
type Rule struct {
	MaxBody int64
	Prepare PrepareFunc
	// AnyClient lets a read-only client use a method other than GET.
	AnyClient bool
	// Only, when set, is the one kind of client the route serves.
	Only auth.Client
	// QuickBody frees the body slot once the body is parsed. It is for small
	// bodies on routes that go on working, so they cannot block an upload.
	QuickBody bool
	// Charset accepts application/json with a UTF-8 charset, as some outside
	// clients send it.
	Charset bool
}

func (r Rule) allows(client auth.Client, method string) bool {
	if r.Only != "" {
		return client == r.Only
	}
	if client == auth.ClientMCP {
		return false
	}
	return method == http.MethodGet || r.AnyClient || client.CanWrite()
}

type Guard struct {
	Devices     DeviceStore
	Policy      IPPolicy
	IPLimit     *Limiter
	DeviceLimit *Limiter
	Slots       *Semaphore
	Logger      *log.Logger
}

// NewGuard fills the optional Logger. It panics on a nil device store.
func NewGuard(g Guard) *Guard {
	if g.Devices == nil {
		panic("middleware.NewGuard: nil device store")
	}
	if g.Logger == nil {
		g.Logger = log.Default()
	}
	return &g
}

func (g *Guard) Protect(rule Rule, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outcome := OutcomeFrom(r)
		if !g.Policy.Admit(w, r, g.IPLimit) {
			return
		}
		token, ok := auth.RequestToken(r)
		if !ok {
			outcome.deny(w, ReasonAuthMissing)
			return
		}
		device, found, err := g.Devices.FindDevice(r.Context(), token)
		if err != nil {
			g.Logger.Printf("device lookup failed: %v", err)
			outcome.Reject(w, ReasonInternal, Fail(http.StatusInternalServerError, CodeInternal))
			return
		}
		if !found {
			outcome.deny(w, ReasonAuthUnknownToken)
			return
		}
		id := strconv.FormatInt(device.ID, 10)
		outcome.SetDevice(id)

		if !rule.allows(device.Client, r.Method) {
			outcome.Reject(w, ReasonForbiddenWrite, Fail(http.StatusForbidden, CodeForbidden))
			return
		}
		if allowed, retry := g.DeviceLimit.Allow(id); !allowed {
			outcome.SetReason(ReasonRateLimitedDevice)
			WriteRetryAfter(w, retry)
			return
		}
		freeSlot := func() {}
		if rule.MaxBody > 0 {
			if !g.Slots.Acquire() {
				w.Header().Set("Retry-After", "1")
				outcome.Reject(w, ReasonBodyBusy, Fail(http.StatusServiceUnavailable, CodeServerBusy))
				return
			}
			release := sync.OnceFunc(g.Slots.Release)
			defer release()
			if rule.QuickBody {
				freeSlot = release
			}
		}

		if rule.Charset {
			dropCharset(r)
		}
		body, failure := ReadBody(w, r, rule.MaxBody)
		if failure != nil {
			reason := ReasonBodyInvalid
			if failure.Status == http.StatusServiceUnavailable {
				reason = ReasonRequestTimeout
			}
			outcome.Reject(w, reason, failure)
			return
		}

		ctx := context.WithValue(r.Context(), deviceKey{}, device)
		if rule.Prepare != nil {
			value, err := rule.Prepare(r, body)
			if err != nil {
				var controlled *Error
				if errors.As(err, &controlled) {
					outcome.Reject(w, ReasonBodyInvalid, controlled)
					return
				}
				g.Logger.Printf("route preparation failed method=%s route=%s: %v", r.Method, r.URL.Path, err)
				outcome.Reject(w, ReasonInternal, Fail(http.StatusInternalServerError, CodeInternal))
				return
			}
			ctx = context.WithValue(ctx, payloadKey{}, value)
		}
		freeSlot()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// Reject records why a request was refused and writes the error.
func (o *Outcome) Reject(w http.ResponseWriter, reason string, e *Error) {
	o.SetReason(reason)
	WriteError(w, e)
}

// deny is the uniform 401.
func (o *Outcome) deny(w http.ResponseWriter, reason string) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	o.Reject(w, reason, Fail(http.StatusUnauthorized, CodeUnauthorized))
}

// dropCharset turns application/json with a UTF-8 charset into the plain type.
func dropCharset(r *http.Request) {
	values := r.Header.Values("Content-Type")
	if len(values) != 1 {
		return
	}
	mediaType, params, err := mime.ParseMediaType(values[0])
	if err != nil || mediaType != "application/json" {
		return
	}
	if len(params) == 0 || len(params) == 1 && strings.EqualFold(params["charset"], "utf-8") {
		r.Header.Set("Content-Type", mediaType)
	}
}

func checkContentType(r *http.Request) *Error {
	values := r.Header.Values("Content-Type")
	if len(values) > 1 {
		return Fail(http.StatusBadRequest, CodeInvalidBody)
	}
	value := ""
	if len(values) == 1 {
		value = values[0]
	}
	if strings.Contains(value, ",") {
		return Fail(http.StatusBadRequest, CodeInvalidBody)
	}
	if encodings := r.Header.Values("Content-Encoding"); len(encodings) > 0 {
		if len(encodings) != 1 || !strings.EqualFold(encodings[0], "identity") {
			return Fail(http.StatusBadRequest, CodeInvalidBody)
		}
	}
	switch r.Method {
	case http.MethodGet, http.MethodDelete:
		if value != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			return Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		return nil
	case http.MethodPut, http.MethodPatch:
		if value != "application/json" {
			return Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		return nil
	case http.MethodPost:
		if value == "" && r.ContentLength == 0 && len(r.TransferEncoding) == 0 {
			return nil
		}
		if value == "application/json" {
			return nil
		}
		mediaType, params, err := mime.ParseMediaType(value)
		if err != nil || mediaType != "multipart/form-data" {
			return Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		if len(params) != 1 || params["boundary"] == "" {
			return Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		return nil
	default:
		return Fail(http.StatusBadRequest, CodeInvalidBody)
	}
}

// ReadBody checks the content headers and reads at most maxBody bytes.
func ReadBody(w http.ResponseWriter, r *http.Request, maxBody int64) ([]byte, *Error) {
	if failure := checkContentType(r); failure != nil {
		return nil, failure
	}
	if maxBody <= 0 {
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			return nil, Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		return nil, nil
	}
	if r.ContentLength > maxBody {
		return nil, Fail(http.StatusRequestEntityTooLarge, CodePayloadTooLarge)
	}
	controller := http.NewResponseController(w)
	if deadline, ok := r.Context().Deadline(); ok {
		_ = controller.SetReadDeadline(deadline)
		defer func() { _ = controller.SetReadDeadline(time.Time{}) }()
	}
	var buf bytes.Buffer
	if r.ContentLength > 0 {
		buf.Grow(int(r.ContentLength) + bytes.MinRead)
	}
	_, err := buf.ReadFrom(io.LimitReader(r.Body, maxBody+1))
	data := buf.Bytes()
	if err != nil {
		if r.Context().Err() != nil {
			return nil, Fail(http.StatusServiceUnavailable, CodeRequestTimeout)
		}
		return nil, Fail(http.StatusBadRequest, CodeInvalidBody)
	}
	if int64(len(data)) > maxBody {
		return nil, Fail(http.StatusRequestEntityTooLarge, CodePayloadTooLarge)
	}
	return data, nil
}

type payloadKey struct{}

func Payload(r *http.Request) any { return r.Context().Value(payloadKey{}) }

type deviceKey struct{}

// DeviceFrom returns the device that made a protected request.
func DeviceFrom(r *http.Request) auth.Device {
	device, _ := r.Context().Value(deviceKey{}).(auth.Device)
	return device
}
