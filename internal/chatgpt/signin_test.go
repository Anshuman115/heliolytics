package chatgpt

import (
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

func TestFirstSignInRegistersAndTheNextOneReusesTheClient(t *testing.T) {
	s := newSetup(t)
	first := s.signIn(t)
	for name, want := range map[string]string{
		"client_id": "dynamic_agent_client", "agent_name_hint": "Heliolytics", "response_type": "code",
		"redirect_uri": "http://127.0.0.1:43123/auth/callback", "code_challenge_method": "S256",
		"scope":    "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct",
		"resource": s.API,
	} {
		if first.Get(name) != want {
			t.Errorf("%s = %q, want %q", name, first.Get(name), want)
		}
	}
	host := first.Get("ext_agent_host_id")
	if !regexp.MustCompile(`^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(host) {
		t.Errorf("host ID = %q", host)
	}
	s.wantToken(t, "access-1")
	row := s.row(t)
	if row.ClientID != issuedClient || row.Subject != testSubject || strings.Contains(string(row.Secret), "access-1") {
		t.Fatalf("stored = %+v", row)
	}

	second := s.signIn(t)
	if second.Get("client_id") != issuedClient || second.Has("agent_name_hint") ||
		second.Get("ext_agent_host_id") != host || second.Get("login_hint") != testEmail {
		t.Fatalf("second sign-in = %v", second)
	}
	for _, name := range []string{"state", "nonce", "code_challenge"} {
		if first.Get(name) == second.Get(name) {
			t.Errorf("%s was used twice", name)
		}
	}
	s.wantToken(t, "access-2")
}

func TestRefusedSignInKeepsTheOldOne(t *testing.T) {
	s := newSetup(t)
	s.signIn(t)
	claim := func(name string, value any) func(*fakeOpenAI) {
		return func(f *fakeOpenAI) { f.claims = map[string]any{name: value} }
	}
	set := func(name string, values ...string) func(url.Values) {
		return func(q url.Values) { q[name] = values }
	}
	cases := []struct {
		name     string
		openAI   func(*fakeOpenAI)
		callback func(url.Values)
		code     string
	}{
		{name: "wrong state", callback: set("state", "other")},
		{name: "no state", callback: func(q url.Values) { q.Del("state") }},
		{name: "two codes", callback: func(q url.Values) { q.Add("code", "other") }},
		{name: "no code", callback: func(q url.Values) { q.Del("code") }},
		{name: "callback issuer", callback: set("iss", "https://other.example")},
		{name: "changed client ID", callback: set("client_id", "oaiapp_other")},
		{name: "refused by the user", callback: set("error", "access_denied")},
		{name: "error at OpenAI", callback: set("error", "server_error"), code: ai.CodeFailed},
		{name: "wrong nonce", openAI: claim("nonce", "other")},
		{name: "wrong audience", openAI: claim("aud", "oaiapp_other")},
		{name: "wrong issuer", openAI: claim("iss", "https://other.example")},
		{name: "expired ID token", openAI: claim("exp", time.Now().Add(-time.Minute).Unix())},
		{name: "another account", openAI: claim("sub", "subject-2")},
		{name: "wrong signature", openAI: func(f *fakeOpenAI) { f.key = foreignKey }},
		{name: "plan scope missing", openAI: func(f *fakeOpenAI) { f.scope = "openid email offline_access" }},
		{name: "code refused", openAI: func(f *fakeOpenAI) { f.refuse = "invalid_grant" }},
		{name: "token service down", openAI: func(f *fakeOpenAI) { f.status = 503 }, code: ai.CodeFailed},
	}
	before := s.row(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := s.openAI
			defer func() { f.key, f.claims, f.scope, f.refuse, f.status = signingKey, nil, scopes, "", 0 }()
			if tc.openAI != nil {
				tc.openAI(f)
			}
			attempt := s.start(t)
			callback := f.approve(t, attempt.AuthorizeURL)
			if tc.callback != nil {
				tc.callback(callback)
			}
			_, err := s.Finish(t.Context(), attempt.ID, callback.Encode())
			if tc.code == "" {
				tc.code = ai.CodeSignInNeeded
			}
			wantCode(t, err, tc.code)
			if after := s.row(t); !reflect.DeepEqual(after, before) {
				t.Fatalf("stored sign-in changed: %+v", after)
			}
		})
	}
	s.wantToken(t, "access-1")
}

func TestRegistrationNeedsAnIssuedClientID(t *testing.T) {
	s := newSetup(t)
	for _, issued := range []string{"", registerClientID} {
		attempt := s.start(t)
		callback := s.openAI.approve(t, attempt.AuthorizeURL)
		callback.Set("client_id", issued)
		_, err := s.Finish(t.Context(), attempt.ID, callback.Encode())
		wantCode(t, err, ai.CodeSignInNeeded)
	}
	if row := s.row(t); row.ClientID != "" || row.Secret != nil {
		t.Fatalf("stored = %+v", row)
	}
	_, err := s.Token(t.Context())
	wantCode(t, err, ai.CodeSignInNeeded)
}

func TestAttemptWorksOnceAndForTenMinutes(t *testing.T) {
	s := newSetup(t)
	replaced := s.start(t)
	replacedCallback := s.openAI.approve(t, replaced.AuthorizeURL)
	attempt := s.start(t)
	callback := s.openAI.approve(t, attempt.AuthorizeURL)
	_, err := s.Finish(t.Context(), replaced.ID, replacedCallback.Encode())
	wantCode(t, err, ai.CodeSignInNeeded)

	// A stray callback must not use up the attempt.
	_, err = s.Finish(t.Context(), attempt.ID, "state=other&code=other")
	wantCode(t, err, ai.CodeSignInNeeded)
	if _, err := s.Finish(t.Context(), attempt.ID, callback.Encode()); err != nil {
		t.Fatal(err)
	}
	_, err = s.Finish(t.Context(), attempt.ID, callback.Encode())
	wantCode(t, err, ai.CodeSignInNeeded)
	s.wantToken(t, "access-1")

	late := s.start(t)
	callback = s.openAI.approve(t, late.AuthorizeURL)
	s.clock.add(attemptLife)
	_, err = s.Finish(t.Context(), late.ID, callback.Encode())
	wantCode(t, err, ai.CodeSignInNeeded)
	s.wantToken(t, "access-1")
}
