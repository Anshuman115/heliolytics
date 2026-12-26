package chatgpt

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/secret"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
)

const (
	issuedClient = "oaiapp_issued"
	testSubject  = "subject-1"
	testEmail    = "owner@example.com"
)

var signingKey, foreignKey = newKey(), newKey()

func newKey() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
}

// fakeOpenAI issues real signed ID tokens, checks PKCE and rotates refresh
// tokens. Fields are set between calls only.
type fakeOpenAI struct {
	*httptest.Server
	now func() time.Time

	key      *rsa.PrivateKey
	claims   map[string]any
	scope    string
	refuse   string
	status   int
	hold     chan struct{}
	entered  chan struct{}
	noRevoke bool

	mu        sync.Mutex
	authorize url.Values
	code      string
	issued    int
	refresh   string
	refreshes int
	revoked   []url.Values
}

func newFakeOpenAI(t *testing.T, now func() time.Time) *fakeOpenAI {
	t.Helper()
	f := &fakeOpenAI{now: now, key: signingKey, scope: scopes}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/accounts/oauth/token", f.token)
	mux.HandleFunc("POST /api/accounts/oauth/revoke", f.revoke)
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": f.URL, "jwks_uri": f.URL + "/.well-known/jwks.json",
			"revocation_endpoint": f.URL + "/api/accounts/oauth/revoke",
		})
	})
	mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": encode(signingKey.N.Bytes()), "e": encode(big.NewInt(int64(signingKey.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != fmt.Sprintf("Bearer access-%d", f.issued) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"models":[
			{"slug":"zeta","display_name":"Zeta","visibility":"list"},
			{"slug":"inner","display_name":"Inner","visibility":"hide"},
			{"slug":"alpha","display_name":"Alpha","visibility":"list"}]}`))
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func encode(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

// approve plays the browser: it reads the page address and returns the query
// that OpenAI sends to the callback.
func (f *fakeOpenAI) approve(t *testing.T, address string) url.Values {
	t.Helper()
	page, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	query := page.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.authorize, f.code = query, rand.Text()
	callback := url.Values{"code": {f.code}, "state": {query.Get("state")}, "scope": {f.scope}, "iss": {f.URL}}
	if query.Get("client_id") == registerClientID {
		callback.Set("client_id", issuedClient)
	}
	return callback
}

func (f *fakeOpenAI) idToken() string {
	claims := map[string]any{
		"iss": f.URL, "sub": testSubject, "aud": []string{issuedClient}, "email": testEmail,
		"nonce": f.authorize.Get("nonce"), "iat": f.now().Unix(), "exp": f.now().Add(time.Hour).Unix(),
	}
	maps.Copy(claims, f.claims)
	payload, _ := json.Marshal(claims)
	signed := encode([]byte(`{"alg":"RS256","kid":"k1"}`)) + "." + encode(payload)
	digest := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(nil, f.key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return signed + "." + encode(signature)
}

func (f *fakeOpenAI) token(w http.ResponseWriter, r *http.Request) {
	if f.entered != nil {
		f.entered <- struct{}{}
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	if f.status != 0 {
		fail(f.status, "temporarily_unavailable")
		return
	}
	if f.refuse != "" {
		fail(http.StatusBadRequest, f.refuse)
		return
	}
	_ = r.ParseForm()
	if r.Form.Get("client_id") != issuedClient || r.Form.Get("resource") != f.URL+"/v1" {
		fail(http.StatusUnauthorized, "invalid_client")
		return
	}
	reply := map[string]any{"token_type": "Bearer", "expires_in": 3600, "scope": f.scope}
	switch r.Form.Get("grant_type") {
	case "authorization_code":
		challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if f.code == "" || r.Form.Get("code") != f.code || encode(challenge[:]) != f.authorize.Get("code_challenge") ||
			r.Form.Get("redirect_uri") != f.authorize.Get("redirect_uri") {
			fail(http.StatusBadRequest, "invalid_grant")
			return
		}
		f.code = ""
		reply["id_token"] = f.idToken()
	case "refresh_token":
		if r.Form.Get("refresh_token") != f.refresh {
			fail(http.StatusBadRequest, "refresh_token_reused")
			return
		}
		f.refreshes++
	}
	f.issued++
	f.refresh = fmt.Sprintf("refresh-%d", f.issued)
	reply["access_token"], reply["refresh_token"] = fmt.Sprintf("access-%d", f.issued), f.refresh
	_ = json.NewEncoder(w).Encode(reply)
}

func (f *fakeOpenAI) revoke(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noRevoke {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	_ = r.ParseForm()
	f.revoked = append(f.revoked, r.PostForm)
}

type clock struct{ offset atomic.Int64 }

func (c *clock) now() time.Time { return time.Now().Add(time.Duration(c.offset.Load())) }

func (c *clock) add(d time.Duration) { c.offset.Add(int64(d)) }

type setup struct {
	*Client
	st     *store.Store
	openAI *fakeOpenAI
	clock  *clock
}

func newBox(t *testing.T, password string) Box {
	t.Helper()
	box, err := secret.New("postgres://heliolytics:" + password + "@127.0.0.1/heliolytics")
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func newSetup(t *testing.T) *setup {
	t.Helper()
	st, err := store.New(t.Context(), testutil.NewDB(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	c := &clock{}
	openAI := newFakeOpenAI(t, c.now)
	client := New(st, newBox(t, "one"), c.now)
	client.Issuer, client.API = openAI.URL, openAI.URL+"/v1"
	return &setup{Client: client, st: st, openAI: openAI, clock: c}
}

// signIn runs one whole sign-in and returns the page parameters it used.
func (s *setup) signIn(t *testing.T) url.Values {
	t.Helper()
	attempt := s.start(t)
	email, err := s.Finish(t.Context(), attempt.ID, s.openAI.approve(t, attempt.AuthorizeURL).Encode())
	if err != nil || email != testEmail {
		t.Fatalf("Finish = %q, %v (%v)", email, err, errors.Unwrap(err))
	}
	return s.openAI.authorize
}

func (s *setup) start(t *testing.T) Attempt {
	t.Helper()
	attempt, err := s.Start(t.Context(), 43123)
	if err != nil {
		t.Fatal(err)
	}
	return attempt
}

func (s *setup) row(t *testing.T) store.ChatGPT {
	t.Helper()
	row, err := s.st.ChatGPT(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func (s *setup) wantToken(t *testing.T, want string) {
	t.Helper()
	if token, err := s.Token(t.Context()); err != nil || token != want {
		t.Fatalf("Token = %q, %v (%v), want %q", token, err, errors.Unwrap(err), want)
	}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	failure, ok := errors.AsType[*ai.Failure](err)
	if !ok || failure.Code != code {
		t.Fatalf("error = %v (%v), want %s", err, errors.Unwrap(err), code)
	}
	text := fmt.Sprintf("%v %v", failure, failure.Cause)
	for _, private := range []string{testEmail, testSubject, issuedClient, "access-", "refresh-", "http"} {
		if strings.Contains(text, private) {
			t.Fatalf("error text %q holds %q", text, private)
		}
	}
}
