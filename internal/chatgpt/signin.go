package chatgpt

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	// registerClientID asks OpenAI to issue a client ID. It is never saved.
	registerClientID = "dynamic_agent_client"
	agentName        = "Heliolytics"
	redirectPath     = "/auth/callback"
	planScope        = "chatgpt.tokens.use.direct"
	scopes           = "openid profile email offline_access resource.invoke " + planScope
	attemptLife      = 10 * time.Minute
)

// attempt is one sign-in that waits for its callback. saved is the sign-in it
// renews; its ClientID is empty for a first registration.
type attempt struct {
	id          string
	state       string
	nonce       string
	verifier    string
	redirectURI string
	saved       store.ChatGPT
	expires     time.Time
}

// Attempt is what the phone needs: the page to open and the path to listen on.
type Attempt struct {
	ID           string `json:"attemptId"`
	AuthorizeURL string `json:"authorizeUrl"`
	RedirectPath string `json:"redirectPath"`
}

// Start begins a sign-in whose callback goes to the given port of the phone. It
// replaces an attempt that was not finished.
func (c *Client) Start(ctx context.Context, port int) (Attempt, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	saved, err := c.st.ChatGPTHost(ctx)
	if err != nil {
		return Attempt{}, err
	}
	a := &attempt{
		id: rand.Text(), state: rand.Text(), nonce: rand.Text(),
		verifier:    rand.Text() + rand.Text(),
		redirectURI: fmt.Sprintf("http://127.0.0.1:%d%s", port, redirectPath),
		saved:       saved,
		expires:     c.now().Add(attemptLife),
	}
	challenge := sha256.Sum256([]byte(a.verifier))
	query := url.Values{
		"client_id":             {saved.ClientID},
		"ext_agent_host_id":     {saved.HostID},
		"response_type":         {"code"},
		"redirect_uri":          {a.redirectURI},
		"scope":                 {scopes},
		"resource":              {c.API},
		"state":                 {a.state},
		"nonce":                 {a.nonce},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	if saved.ClientID == "" {
		query.Set("client_id", registerClientID)
		query.Set("agent_name_hint", agentName)
	} else if saved.Email != "" {
		query.Set("login_hint", saved.Email)
	}
	c.attempt = a
	return Attempt{
		ID:           a.id,
		AuthorizeURL: c.Issuer + "/api/accounts/authorize?" + query.Encode(),
		RedirectPath: redirectPath,
	}, nil
}

// Finish checks the callback query, gets the tokens and returns the email of
// the account, or "" when OpenAI sent none. The old sign-in stays until the new
// one passed every check. A refusal is an *ai.Failure.
func (c *Client) Finish(ctx context.Context, attemptID, rawQuery string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	a := c.attempt
	if a == nil || !same(a.id, attemptID) {
		return "", signInNeeded("no such attempt")
	}
	if !c.now().Before(a.expires) {
		c.attempt = nil
		return "", signInNeeded("attempt expired")
	}
	callback, err := parseCallback(rawQuery)
	if err != nil {
		return "", err
	}
	if !same(a.state, callback["state"]) {
		return "", signInNeeded("wrong state")
	}
	// The callback belongs to this attempt, so the attempt is used up now.
	c.attempt = nil

	clientID, err := c.checkCallback(a, callback)
	if err != nil {
		return "", err
	}
	// The code works once. Go on even if the phone lost the connection.
	ctx = context.WithoutCancel(ctx)
	reply, err := c.requestTokens(ctx, map[string]string{
		"grant_type":    "authorization_code",
		"client_id":     clientID,
		"code":          callback["code"],
		"code_verifier": a.verifier,
		"redirect_uri":  a.redirectURI,
	})
	if err != nil {
		return "", err
	}
	identity, err := c.identify(ctx, reply.idToken, clientID, a.nonce)
	if err != nil {
		return "", err
	}
	if a.saved.ClientID != "" && identity.subject != a.saved.Subject {
		return "", signInNeeded("another account")
	}
	if !hasScope(reply.scope, planScope) {
		return "", signInNeeded("plan use not granted")
	}
	err = c.save(ctx, signIn{
		ChatGPT: store.ChatGPT{ClientID: clientID, Subject: identity.subject, Email: identity.email, ExpiresAt: reply.expiresAt},
		tokens:  reply.tokens,
	})
	return identity.email, err
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// parseCallback refuses a repeated parameter, so no check can read another
// value than the one that is used.
func parseCallback(rawQuery string) (map[string]string, error) {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, signInNeeded("unreadable callback")
	}
	callback := make(map[string]string, len(values))
	for name, value := range values {
		if len(value) != 1 {
			return nil, signInNeeded("repeated callback parameter")
		}
		callback[name] = value[0]
	}
	return callback, nil
}

// checkCallback returns the client ID to use for the code. A registration must
// bring one; a renewal may leave it out but not change it.
func (c *Client) checkCallback(a *attempt, callback map[string]string) (string, error) {
	if issuer, sent := callback["iss"]; sent && issuer != c.Issuer {
		return "", signInNeeded("callback from another issuer")
	}
	if reason, refused := callback["error"]; refused {
		if reason == "access_denied" {
			return "", signInNeeded("refused by the user")
		}
		return "", &ai.Failure{Code: ai.CodeFailed, Cause: errors.New("authorize: OpenAI returned an error")}
	}
	if callback["code"] == "" {
		return "", signInNeeded("callback without a code")
	}
	issued := callback["client_id"]
	if a.saved.ClientID != "" {
		if issued != "" && issued != a.saved.ClientID {
			return "", signInNeeded("client ID changed")
		}
		return a.saved.ClientID, nil
	}
	if issued == "" || issued == registerClientID {
		return "", signInNeeded("no client ID issued")
	}
	return issued, nil
}

type identity struct {
	subject string
	email   string
}

// identify checks the ID token. Its errors can quote claims, so they are
// replaced by a fixed text.
func (c *Client) identify(ctx context.Context, idToken, clientID, nonce string) (identity, error) {
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(ctx, c.http), c.Issuer+"/.well-known/jwks.json")
	token, err := oidc.NewVerifier(c.Issuer, keys, &oidc.Config{ClientID: clientID, Now: c.now}).Verify(ctx, idToken)
	if err != nil {
		return identity{}, signInNeeded("ID token refused")
	}
	if !same(token.Nonce, nonce) {
		return identity{}, signInNeeded("wrong nonce")
	}
	var claims struct {
		Email string `json:"email"`
	}
	if token.Subject == "" || token.Claims(&claims) != nil {
		return identity{}, signInNeeded("ID token incomplete")
	}
	return identity{subject: token.Subject, email: claims.Email}, nil
}
