// Package chatgpt signs the owner in with ChatGPT, so that questions can use the
// owner's ChatGPT plan. It keeps one sign-in. The tokens never leave the server.
package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/ai/provider"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	refreshBefore = 5 * time.Minute
	callTimeout   = 15 * time.Second
	storeTimeout  = 10 * time.Second
	revokeTimeout = 10 * time.Second
)

// Box encrypts what is stored. Open fails after a restore on another server.
type Box interface {
	Seal(plain []byte) []byte
	Open(sealed []byte) ([]byte, error)
}

// Client holds the sign-in. Issuer and API are OpenAI's addresses; a test
// replaces them before the first call.
type Client struct {
	Issuer string
	API    string

	st   *store.Store
	box  Box
	now  func() time.Time
	http *http.Client

	// refreshes shares one result, so waiting callers do not each retry a failure.
	refreshes singleflight.Group

	// mu guards attempt and every change of the stored sign-in. It is held
	// during calls to OpenAI, so a sign-out cannot be undone by a refresh.
	mu      sync.Mutex
	attempt *attempt
}

func New(st *store.Store, box Box, now func() time.Time) *Client {
	return &Client{
		Issuer: "https://auth.openai.com",
		API:    "https://api.openai.com/v1",
		st:     st,
		box:    box,
		now:    now,
		http: &http.Client{
			Timeout:       callTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Status is what the settings page shows. The email is "" when unknown. It stays
// while needsSignIn is set, so the owner knows which account to use.
func (c *Client) Status(ctx context.Context) (signedIn, needsSignIn bool, email string, err error) {
	held, err := c.load(ctx)
	return held.tokens.Access != "", held.NeedsSignIn, held.Email, err
}

// tokens is the sealed part of the sign-in.
type tokens struct {
	Access  string `json:"access"`
	Refresh string `json:"refresh"`
}

type signIn struct {
	store.ChatGPT
	tokens tokens
}

// load reads the sign-in. One that cannot be decrypted counts as ended.
func (c *Client) load(ctx context.Context) (signIn, error) {
	row, err := c.st.ChatGPT(ctx)
	if err != nil || row.Secret == nil {
		return signIn{ChatGPT: row}, err
	}
	held := signIn{ChatGPT: row}
	plain, err := c.box.Open(row.Secret)
	if err == nil {
		err = json.Unmarshal(plain, &held.tokens)
	}
	if err != nil {
		held.tokens, held.NeedsSignIn = tokens{}, true
	}
	return held, nil
}

// save stores the tokens and their expiry in one write. It finishes even when
// the caller has gone, because OpenAI has already replaced the old tokens.
func (c *Client) save(ctx context.Context, held signIn) error {
	held.Secret = nil
	if held.tokens.Access != "" {
		plain, err := json.Marshal(held.tokens)
		if err != nil {
			return err
		}
		held.Secret = c.box.Seal(plain)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	return c.st.SaveChatGPT(ctx, held.ChatGPT)
}

// Token returns a valid access token and refreshes it when it is about to end.
// Once a refresh started, the call waits for it even if ctx ends: a refresh
// token works once, and its replacement must be stored before shutdown.
func (c *Client) Token(ctx context.Context) (string, error) {
	held, err := c.load(ctx)
	if err != nil {
		return "", err
	}
	if token, done, err := c.usable(held); done {
		return token, err
	}
	token, err, _ := c.refreshes.Do("", func() (any, error) {
		return c.refresh(context.WithoutCancel(ctx))
	})
	if err != nil {
		return "", err
	}
	return token.(string), nil
}

// usable reports done when no refresh is needed or possible.
func (c *Client) usable(held signIn) (token string, done bool, err error) {
	if held.tokens.Access == "" {
		return "", true, signInNeeded("not signed in")
	}
	if held.ExpiresAt.Sub(c.now()) >= refreshBefore {
		return held.tokens.Access, true, nil
	}
	return "", false, nil
}

func (c *Client) refresh(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	held, err := c.load(readCtx)
	cancel()
	if err != nil {
		return "", err
	}
	if token, done, err := c.usable(held); done {
		return token, err
	}
	reply, err := c.requestTokens(ctx, map[string]string{
		"grant_type":    "refresh_token",
		"client_id":     held.ClientID,
		"refresh_token": held.tokens.Refresh,
	})
	if err != nil {
		if failure, ok := errors.AsType[*ai.Failure](err); ok && failure.Code == ai.CodeSignInNeeded {
			held.tokens, held.ExpiresAt, held.NeedsSignIn = tokens{}, time.Time{}, true
			if err := c.save(ctx, held); err != nil {
				return "", err
			}
		}
		return "", err
	}
	held.tokens, held.ExpiresAt = reply.tokens, reply.expiresAt
	if err := c.save(ctx, held); err != nil {
		return "", err
	}
	return held.tokens.Access, nil
}

// Models lists the models of the owner's plan in OpenAI's order.
func (c *Client) Models(ctx context.Context) ([]provider.ModelInfo, error) {
	token, err := c.Token(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.API+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	status, body, err := c.do(req)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, signInNeeded("models: status 401")
	default:
		return nil, statusFailure("models", status)
	}
	var list struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
		} `json:"models"`
	}
	if json.Unmarshal(body, &list) != nil {
		return nil, badReply("models")
	}
	models := make([]provider.ModelInfo, 0, len(list.Models))
	for _, model := range list.Models {
		if model.Visibility == "list" {
			models = append(models, provider.ModelInfo{ID: model.Slug, Name: model.DisplayName})
		}
	}
	return models, nil
}

// SignOut ends the session at OpenAI when it can, then forgets everything but
// the host ID. The next sign-in may use another account or workspace.
func (c *Client) SignOut(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.attempt = nil
	held, err := c.load(ctx)
	if err != nil {
		return err
	}
	if held.tokens.Refresh != "" {
		c.revoke(context.WithoutCancel(ctx), held)
	}
	return c.save(ctx, signIn{})
}

func hasScope(granted, want string) bool {
	return slices.Contains(strings.Fields(granted), want)
}
