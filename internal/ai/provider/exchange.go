package provider

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"syscall"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

const maxErrorBody = 64 << 10

var (
	errIdle    = errors.New("no data from the service")
	errCut     = errors.New("reply ended early")
	errNotSent = errors.New("request not sent")
)

var transport http.RoundTripper = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return t
}()

// exchange carries one request and its retry. It adds the key below the SDK,
// which refuses to send one over private http, and it keeps the reason of a
// refusal so that no error text of the service gets further than this file.
type exchange struct {
	setHeaders func(http.Header)
	alive      func()
	signIn     bool
	accepted   bool
	err        *ai.Failure
}

func (x *exchange) client() *http.Client {
	return &http.Client{Transport: x, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func (x *exchange) RoundTrip(req *http.Request) (*http.Response, error) {
	x.err = nil
	req = req.Clone(req.Context())
	x.setHeaders(req.Header)
	res, err := transport.RoundTrip(req)
	if err != nil {
		x.err = &ai.Failure{Code: ai.CodeUnreachable, Cause: connectionCause(err)}
		return nil, err
	}
	x.alive()
	res.Body = &watchedBody{ReadCloser: res.Body, alive: x.alive}
	if res.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, maxErrorBody))
		res.Body.Close()
		res.Body = http.NoBody
		x.err = refusal(res.StatusCode, body)
		if x.signIn && res.StatusCode == http.StatusUnauthorized {
			x.err.Code = ai.CodeSignInNeeded
		}
		return res, nil
	}
	x.accepted = true
	return res, nil
}

// failure picks the reason the caller can act on. Only a stop by the caller is
// not an *ai.Failure.
func (x *exchange) failure(parent, ctx context.Context, err error) error {
	switch {
	case errors.Is(parent.Err(), context.Canceled):
		return context.Canceled
	case parent.Err() != nil:
		return &ai.Failure{Code: ai.CodeTimeout, Cause: context.DeadlineExceeded}
	case errors.Is(context.Cause(ctx), errIdle):
		return &ai.Failure{Code: ai.CodeTimeout, Cause: errIdle}
	case x.err != nil:
		return x.err
	}
	var failure *ai.Failure
	if errors.As(err, &failure) {
		return failure
	}
	if x.accepted {
		return &ai.Failure{Code: ai.CodeFailed, Cause: errCut}
	}
	return &ai.Failure{Code: ai.CodeFailed, Cause: errNotSent}
}

func tokenFailure(ctx context.Context, err error) error {
	var failure *ai.Failure
	switch {
	case errors.As(err, &failure):
		return failure
	case errors.Is(ctx.Err(), context.Canceled):
		return context.Canceled
	case ctx.Err() != nil:
		return &ai.Failure{Code: ai.CodeTimeout, Cause: context.DeadlineExceeded}
	}
	return &ai.Failure{Code: ai.CodeFailed, Cause: errors.New("no access token")}
}

type watchedBody struct {
	io.ReadCloser
	alive func()
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.alive()
	}
	return n, err
}

// connectionCause names the kind of fault. The original text can hold bytes
// the service sent.
func connectionCause(err error) error {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	switch {
	case errors.As(err, &dns):
		return errors.New("address not found")
	case errors.As(err, &cert), errors.As(err, &record), errors.As(err, &alert):
		return errors.New("TLS failed")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("connection refused")
	}
	return errors.New("connection failed")
}

var failureCodes = map[string]string{
	"insufficient_quota":                        ai.CodeNoCredit,
	"insufficient_credits":                      ai.CodeNoCredit,
	"insufficient_balance":                      ai.CodeNoCredit,
	"budget_exceeded":                           ai.CodeNoCredit,
	"billing_hard_limit_reached":                ai.CodeNoCredit,
	"billing_not_active":                        ai.CodeNoCredit,
	"subscription_sharing_usage_limit_exceeded": ai.CodeNoCredit,

	"model_not_found":          ai.CodeNoModel,
	"unsupported_model":        ai.CodeNoModel,
	"invalid_model":            ai.CodeNoModel,
	"model_blocked":            ai.CodeNoModel,
	"provider_blocked":         ai.CodeNoModel,
	"model_region_unavailable": ai.CodeNoModel,

	"invalid_api_key":      ai.CodeKeyRejected,
	"authentication_error": ai.CodeKeyRejected,

	"rate_limit_exceeded": ai.CodeRateLimited,
	"rate_limit_error":    ai.CodeRateLimited,

	"cmd_zdr_no_providers":   ai.CodeFailed,
	"content_policy_refused": ai.CodeFailed,
	"upstream_refused":       ai.CodeFailed,
}

var plainCode = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// refusal reads an error reply, or an error inside a stream when status is 0.
// Services put their code in error.code, error.type or, as Bifrost does, in a
// type beside error.
func refusal(status int, body []byte) *ai.Failure {
	type labels struct {
		Code any `json:"code"`
		Type any `json:"type"`
	}
	var outer struct {
		labels
		Error json.RawMessage `json:"error"`
	}
	var inner labels
	_ = json.Unmarshal(body, &outer)
	_ = json.Unmarshal(outer.Error, &inner)

	code, label := "", ""
	for _, value := range []any{inner.Code, inner.Type, outer.Code, outer.Type} {
		switch value := value.(type) {
		case float64:
			if status == 0 {
				status = int(value)
			}
		case string:
			if !plainCode.MatchString(value) {
				continue
			}
			if label == "" {
				label = value
			}
			if known := failureCodes[value]; known != "" && code == "" {
				code, label = known, value
			}
		}
	}
	if code == "" {
		code = statusCode(status)
	}
	return &ai.Failure{Code: code, Cause: fmt.Errorf("status %d %s", status, label)}
}

func statusCode(status int) string {
	switch {
	case status >= 300 && status < 400:
		return ai.CodeUnreachable
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return ai.CodeKeyRejected
	case status == http.StatusPaymentRequired:
		return ai.CodeNoCredit
	case status == http.StatusNotFound:
		return ai.CodeNoModel
	case status == http.StatusTooManyRequests:
		return ai.CodeRateLimited
	case status == http.StatusRequestTimeout, status == http.StatusGatewayTimeout:
		return ai.CodeTimeout
	}
	return ai.CodeFailed
}
