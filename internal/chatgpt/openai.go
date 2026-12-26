package chatgpt

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

// maxReply is generous: the model list carries long texts for each model.
const maxReply = 8 << 20

// refused holds OpenAI's codes for a sign-in that cannot be renewed any more.
var refused = map[string]bool{
	"invalid_grant":             true,
	"invalid_refresh_token":     true,
	"token_expired":             true,
	"refresh_token_expired":     true,
	"refresh_token_invalidated": true,
	"refresh_token_reused":      true,
	"invalid_client":            true,
}

type tokenReply struct {
	tokens    tokens
	expiresAt time.Time
	idToken   string
	scope     string
}

// requestTokens posts one grant. The failure has CodeSignInNeeded only when
// OpenAI refused the grant for good.
func (c *Client) requestTokens(ctx context.Context, grant map[string]string) (tokenReply, error) {
	form := url.Values{"resource": {c.API}}
	for name, value := range grant {
		form.Set(name, value)
	}
	sentAt := c.now()
	status, body, err := c.post(ctx, c.Issuer+"/api/accounts/oauth/token", form)
	if err != nil {
		return tokenReply{}, err
	}
	if status != http.StatusOK {
		if code := errorCode(body); status/100 == 4 && refused[code] {
			return tokenReply{}, signInNeeded("token: " + code)
		}
		return tokenReply{}, statusFailure("token", status)
	}
	var reply struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if json.Unmarshal(body, &reply) != nil || reply.AccessToken == "" || reply.RefreshToken == "" ||
		!strings.EqualFold(reply.TokenType, "bearer") || reply.ExpiresIn <= 0 {
		return tokenReply{}, badReply("token")
	}
	return tokenReply{
		tokens:    tokens{Access: reply.AccessToken, Refresh: reply.RefreshToken},
		expiresAt: sentAt.Add(time.Duration(reply.ExpiresIn) * time.Second),
		idToken:   reply.IDToken,
		scope:     reply.Scope,
	}, nil
}

// errorCode reads both error shapes: "error": "code" and "error": {"code": ...}.
func errorCode(body []byte) string {
	var reply struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return ""
	}
	var code string
	if json.Unmarshal(reply.Error, &code) == nil {
		return code
	}
	var detail struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(reply.Error, &detail)
	return detail.Code
}

// revoke ends the session at OpenAI. A failure is only logged: the owner can
// still disconnect the app in the ChatGPT settings.
func (c *Client) revoke(ctx context.Context, held signIn) {
	ctx, cancel := context.WithTimeout(ctx, revokeTimeout)
	defer cancel()
	var found struct {
		Revocation string `json:"revocation_endpoint"`
	}
	openID, err := oidc.NewProvider(oidc.ClientContext(ctx, c.http), c.Issuer)
	if err != nil || openID.Claims(&found) != nil || found.Revocation == "" {
		log.Print("chatgpt: sign-out not confirmed by OpenAI: no revocation address")
		return
	}
	status, _, err := c.post(ctx, found.Revocation, url.Values{
		"token":           {held.tokens.Refresh},
		"token_type_hint": {"refresh_token"},
		"client_id":       {held.ClientID},
	})
	if err != nil || status != http.StatusOK {
		log.Printf("chatgpt: sign-out not confirmed by OpenAI: status %d", status)
	}
}

func (c *Client) post(ctx context.Context, address string, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return c.do(req)
}

func (c *Client) do(req *http.Request) (int, []byte, error) {
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, callFailure(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	if err != nil {
		return 0, nil, callFailure(err)
	}
	return resp.StatusCode, body, nil
}

// callFailure keeps only error types whose text cannot hold a request or reply.
func callFailure(err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &ai.Failure{Code: ai.CodeTimeout, Cause: context.DeadlineExceeded}
	}
	cause := errors.New("no valid reply")
	if network, ok := errors.AsType[*net.OpError](err); ok {
		cause = network
	} else if certificate, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		cause = certificate
	}
	return &ai.Failure{Code: ai.CodeUnreachable, Cause: cause}
}

func signInNeeded(reason string) error {
	return &ai.Failure{Code: ai.CodeSignInNeeded, Cause: errors.New(reason)}
}

func statusFailure(call string, status int) error {
	code := ai.CodeFailed
	if status == http.StatusTooManyRequests {
		code = ai.CodeRateLimited
	}
	return &ai.Failure{Code: code, Cause: fmt.Errorf("%s: status %d", call, status)}
}

func badReply(call string) error {
	return &ai.Failure{Code: ai.CodeFailed, Cause: errors.New(call + ": unusable reply")}
}
