package middleware

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

type NonceStore interface {
	ConsumeNonce(ctx context.Context, kid, nonce string, expiresAt time.Time) (bool, error)
}

// PrepareFunc runs after the bounded body read and hash comparison but before
// the nonce is consumed. It may parse the body and return a value for the
// handler.
type PrepareFunc func(r *http.Request, body []byte) (any, error)

type Guard struct {
	Keys     auth.KeySet
	Policy   IPPolicy
	IPLimit  *Limiter
	KeyLimit *Limiter
	Slots    *Semaphore
	Nonces   NonceStore
	Clock    func() time.Time
	Logger   *log.Logger
}

// NewGuard fills the optional Clock and Logger. It panics on a nil nonce store.
func NewGuard(g Guard) *Guard {
	if g.Nonces == nil {
		panic("middleware.NewGuard: nil nonce store")
	}
	if g.Clock == nil {
		g.Clock = time.Now
	}
	if g.Logger == nil {
		g.Logger = log.Default()
	}
	return &g
}

func (g *Guard) Protect(maxBody int64, prepare PrepareFunc, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outcome := OutcomeFrom(r)

		header, declaredHash, contentType, reason, failure := cheapHeaders(r)
		if failure != nil {
			outcome.reject(w, reason, failure)
			return
		}

		client, err := g.Policy.ClientKey(r)
		if err != nil {
			outcome.reject(w, ReasonProxyHeader, Fail(http.StatusBadRequest, CodeInvalidProxyHeader))
			return
		}
		outcome.SetClient(client)
		if allowed, retry := g.IPLimit.Allow(client); !allowed {
			outcome.SetReason(ReasonRateLimitedIP)
			WriteRetryAfter(w, retry)
			return
		}

		key, err := g.Keys.Lookup(header.Kid)
		if err != nil {
			outcome.deny(w, ReasonAuthUnknownKey)
			return
		}
		if !auth.WindowOK(g.Clock(), header.Timestamp) {
			outcome.deny(w, ReasonAuthTime)
			return
		}
		if err := key.Verify(header, r.Method, r.URL.EscapedPath(), r.URL.RawQuery, declaredHash, contentType); err != nil {
			outcome.deny(w, ReasonAuthSignature)
			return
		}
		outcome.SetKid(header.Kid)

		if !key.CanWrite() && r.Method != http.MethodGet {
			outcome.reject(w, ReasonForbiddenWrite, Fail(http.StatusForbidden, CodeForbidden))
			return
		}
		if allowed, retry := g.KeyLimit.Allow(header.Kid); !allowed {
			outcome.SetReason(ReasonRateLimitedKey)
			WriteRetryAfter(w, retry)
			return
		}

		if maxBody > 0 {
			if !g.Slots.Acquire() {
				w.Header().Set("Retry-After", "1")
				outcome.reject(w, ReasonBodyBusy, Fail(http.StatusServiceUnavailable, CodeServerBusy))
				return
			}
			defer g.Slots.Release()
		}

		body, failure := readBody(w, r, maxBody)
		if failure != nil {
			reason = ReasonBodyInvalid
			if failure.Status == http.StatusServiceUnavailable {
				reason = ReasonRequestTimeout
			}
			outcome.reject(w, reason, failure)
			return
		}
		if !bodyDigestMatches(body, declaredHash) {
			outcome.deny(w, ReasonBodyHash)
			return
		}

		var value any
		if prepare != nil {
			parsed, err := prepare(r, body)
			if err != nil {
				var controlled *Error
				if errors.As(err, &controlled) {
					outcome.reject(w, ReasonBodyInvalid, controlled)
					return
				}
				g.Logger.Printf("route preparation failed method=%s route=%s: %v", r.Method, r.URL.Path, err)
				outcome.reject(w, ReasonInternal, Fail(http.StatusInternalServerError, CodeInternal))
				return
			}
			value = parsed
		}

		if !auth.WindowOK(g.Clock(), header.Timestamp) {
			outcome.deny(w, ReasonAuthTime)
			return
		}

		expiresAt := time.Unix(header.Timestamp, 0).Add(auth.NonceValidity)
		consumed, err := g.Nonces.ConsumeNonce(r.Context(), header.Kid, header.Nonce, expiresAt)
		if err != nil {
			g.Logger.Printf("nonce store failed kid=%s: %v", header.Kid, err)
			outcome.reject(w, ReasonNonceError, Fail(http.StatusInternalServerError, CodeInternal))
			return
		}
		if !consumed {
			outcome.deny(w, ReasonAuthReplay)
			return
		}

		if prepare != nil {
			r = r.WithContext(context.WithValue(r.Context(), payloadKey{}, value))
		}
		next.ServeHTTP(w, r)
	})
}

// reject records why a request was refused and writes the error.
func (o *Outcome) reject(w http.ResponseWriter, reason string, e *Error) {
	o.SetReason(reason)
	WriteError(w, e)
}

// deny is the uniform 401.
func (o *Outcome) deny(w http.ResponseWriter, reason string) {
	o.reject(w, reason, Fail(http.StatusUnauthorized, CodeUnauthorized))
}

func cheapHeaders(r *http.Request) (auth.Header, string, string, string, *Error) {
	values := r.Header.Values(auth.HeaderAuth)
	if len(values) != 1 {
		return auth.Header{}, "", "", ReasonAuthMissing, Fail(http.StatusUnauthorized, CodeUnauthorized)
	}
	header, err := auth.ParseHeader(values[0])
	if err != nil {
		return auth.Header{}, "", "", ReasonAuthMalformed, Fail(http.StatusUnauthorized, CodeUnauthorized)
	}
	hashes := r.Header.Values(auth.HeaderBodySHA256)
	if len(hashes) != 1 || !auth.IsSHA256Hex(hashes[0]) {
		return auth.Header{}, "", "", ReasonAuthMalformed, Fail(http.StatusUnauthorized, CodeUnauthorized)
	}
	contentType, failure := requestContentType(r)
	if failure != nil {
		return auth.Header{}, "", "", ReasonBodyInvalid, failure
	}
	return header, hashes[0], contentType, "", nil
}

func requestContentType(r *http.Request) (string, *Error) {
	values := r.Header.Values("Content-Type")
	if len(values) > 1 {
		return "", Fail(http.StatusBadRequest, CodeInvalidBody)
	}
	value := ""
	if len(values) == 1 {
		value = values[0]
	}
	if strings.Contains(value, ",") {
		return "", Fail(http.StatusBadRequest, CodeInvalidBody)
	}
	if encodings := r.Header.Values("Content-Encoding"); len(encodings) > 0 {
		if len(encodings) != 1 || !strings.EqualFold(encodings[0], "identity") {
			return "", Fail(http.StatusBadRequest, CodeInvalidBody)
		}
	}
	switch r.Method {
	case http.MethodGet, http.MethodDelete:
		if value != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			return "", Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		return "", nil
	case http.MethodPut, http.MethodPatch:
		if value != "application/json" {
			return "", Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		return value, nil
	case http.MethodPost:
		if value == "" && r.ContentLength == 0 && len(r.TransferEncoding) == 0 {
			return "", nil
		}
		if value == "application/json" {
			return value, nil
		}
		mediaType, params, err := mime.ParseMediaType(value)
		if err != nil || mediaType != "multipart/form-data" {
			return "", Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		if len(params) != 1 || params["boundary"] == "" {
			return "", Fail(http.StatusBadRequest, CodeInvalidBody)
		}
		return value, nil
	default:
		return "", Fail(http.StatusBadRequest, CodeInvalidBody)
	}
}

func readBody(w http.ResponseWriter, r *http.Request, maxBody int64) ([]byte, *Error) {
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

func bodyDigestMatches(body []byte, declaredHash string) bool {
	sum := sha256.Sum256(body)
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(declaredHash)) == 1
}

type payloadKey struct{}

func Payload(r *http.Request) any { return r.Context().Value(payloadKey{}) }
