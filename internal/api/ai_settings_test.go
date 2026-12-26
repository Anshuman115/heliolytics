package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/ai/provider"
	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/config"
)

func TestAIRoutesServeOnlyTheApp(t *testing.T) {
	mux, _ := authMux(t, fakeDevices{})
	id := "/6f1f6d3e-0a55-4b57-9a35-2f8f3f1d7a11"
	for _, route := range []string{
		"GET /api/ai/settings", "PUT /api/ai/settings", "PATCH /api/ai/settings", "DELETE /api/ai/settings",
		"POST /api/ai/test", "POST /api/ai/models",
		"GET /api/ai/chats", "POST /api/ai/chats", "DELETE /api/ai/chats",
		"GET /api/ai/chats" + id, "DELETE /api/ai/chats" + id, "POST /api/ai/chats" + id + "/messages",
		"POST /api/ai/messages" + id + "/stop", "POST /api/ai/messages" + id + "/retry",
		"GET /api/ai/messages" + id + "/stream",
	} {
		method, path, _ := strings.Cut(route, " ")
		req := httptest.NewRequest(method, path, unreadBody{t})
		authorize(req, auth.ClientDashboard)
		if recorder := serve(mux, req); recorder.Code != http.StatusForbidden || errorCode(t, recorder) != "forbidden" {
			t.Errorf("%s = %d %s", route, recorder.Code, recorder.Body)
		}
	}
}

func TestAISettingsLifecycle(t *testing.T) {
	rig := newAIRig(t, testStore(t), nil)
	var before aiSettingsResponse
	raw := rig.want(http.StatusOK, http.MethodGet, "/api/ai/settings", "", &before)
	if before.Configured || before.Enabled || !before.Briefs || before.Service != nil || before.Host != nil ||
		len(before.Services) != 2 || !strings.Contains(raw, `"headerNames":[]`) ||
		!strings.Contains(raw, `"chatgpt":{"signedIn":false,"email":null,"needsSignIn":false}`) {
		t.Fatalf("unset = %s", raw)
	}
	rig.refused(http.StatusConflict, "ai_not_set_up", http.MethodPost, "/api/ai/chats", `{"text":"Hi"}`)
	rig.refused(http.StatusConflict, "ai_not_set_up", http.MethodPost, "/api/ai/test", "")
	rig.refused(http.StatusConflict, "ai_not_set_up", http.MethodPatch, "/api/ai/settings", `{"enabled":true}`)

	full := `{"service":"custom","baseUrl":"https://ai.test:8443/v1/","model":"m","key":"` + testAIKey + `","headers":{"X-Org":"private-header"}}`
	rig.setChecks(provider.Checks{Connected: true, Model: true, Streams: true, Code: ai.CodeNoTools})
	var refused aiSavedResponse
	rig.want(http.StatusOK, http.MethodPut, "/api/ai/settings", full, &refused)
	if refused.Saved || refused.Settings.Configured || refused.Checks.Code != "ai_no_tools" {
		t.Fatalf("failed test = %+v", refused)
	}

	rig.setChecks(provider.Checks{Connected: true, Model: true, Streams: true, Tools: true, Format: ai.FormatResponses})
	var saved aiSavedResponse
	raw = rig.want(http.StatusOK, http.MethodPut, "/api/ai/settings", full, &saved)
	s := saved.Settings
	if !saved.Saved || !s.Enabled || !s.Configured || *s.BaseURL != "https://ai.test:8443/v1" || *s.Host != "ai.test:8443" ||
		*s.KeyHint != "abcd" || !s.KeyReadable || !slices.Equal(s.HeaderNames, []string{"X-Org"}) || s.TestedAt == nil {
		t.Fatalf("saved = %s", raw)
	}
	raw += rig.want(http.StatusOK, http.MethodGet, "/api/ai/settings", "", nil)

	rig.want(http.StatusOK, http.MethodPatch, "/api/ai/settings", `{"enabled":false,"briefs":false}`, nil)
	rig.refused(http.StatusConflict, "ai_off", http.MethodPost, "/api/ai/chats", `{"text":"Hi"}`)
	rig.want(http.StatusOK, http.MethodPut, "/api/ai/settings", `{"service":"custom","baseUrl":"https://ai.test:8443/v1","model":"m2"}`, &saved)
	if saved.Settings.Enabled || saved.Settings.Briefs || *saved.Settings.Model != "m2" {
		t.Fatalf("a later save changed the switches: %+v", saved.Settings)
	}
	rig.want(http.StatusOK, http.MethodPost, "/api/ai/test", "", nil)
	if cfg := rig.lastConfig(); cfg.Key != testAIKey || cfg.Headers["X-Org"] != "private-header" || cfg.Format != ai.FormatResponses {
		t.Fatal("the test did not use the saved settings")
	}
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":"yes"}`, `{"enabled":true,"x":1}`} {
		rig.refused(http.StatusBadRequest, "invalid_body", http.MethodPatch, "/api/ai/settings", body)
	}

	var row string
	if err := testDB(t, rig.st).QueryRow(t.Context(), `SELECT s::text || encode(secret, 'escape') FROM ai_settings s`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{testAIKey, "private-header"} {
		if strings.Contains(raw+row+rig.logs.String(), private) {
			t.Fatalf("%q left the server or reached the database or the logs", private)
		}
	}

	rig.want(http.StatusNoContent, http.MethodDelete, "/api/ai/settings", "", nil)
	if n := tableCount(t, rig.st, "ai_settings"); n != 0 {
		t.Fatalf("ai_settings = %d rows after a delete", n)
	}
}

func TestSavedKeyStaysWithItsAddress(t *testing.T) {
	rig := newAIRig(t, testStore(t), nil)
	cases := []struct {
		name    string
		service string
		address string
		extra   string
		key     string
		header  string
	}{
		{"unchanged", "bifrost", "https://ai.test/v1/", ``, testAIKey, "one"},
		{"new address", "bifrost", "https://evil.test/v1", ``, "", ""},
		{"new service", "custom", "https://ai.test/v1", ``, "", ""},
		{"new key", "bifrost", "https://ai.test/v1", `,"key":"sk-other-key-wxyz"`, "sk-other-key-wxyz", "one"},
		{"removed key", "bifrost", "https://ai.test/v1", `,"key":""`, "", "one"},
		{"new headers", "bifrost", "https://ai.test/v1", `,"headers":{"X-Org":"two"}`, testAIKey, "two"},
		{"removed headers", "bifrost", "https://ai.test/v1", `,"headers":{}`, testAIKey, ""},
		{"new address with a key", "bifrost", "https://new.test/v1", `,"key":"sk-other-key-wxyz"`, "sk-other-key-wxyz", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig.t = t
			check := func(method, path, model string) {
				t.Helper()
				rig.want(http.StatusOK, http.MethodPut, "/api/ai/settings", `{"service":"bifrost","baseUrl":"https://ai.test/v1",
					"model":"m","key":"`+testAIKey+`","headers":{"X-Org":"one"}}`, nil)
				rig.want(http.StatusOK, method, path,
					`{"service":"`+tc.service+`","baseUrl":"`+tc.address+`"`+model+tc.extra+`}`, nil)
				if cfg := rig.lastConfig(); cfg.Key != tc.key || cfg.Headers["X-Org"] != tc.header {
					t.Fatalf("%s sent key %q and header %q", path, cfg.Key, cfg.Headers["X-Org"])
				}
			}
			check(http.MethodPost, "/api/ai/models", "")
			check(http.MethodPut, "/api/ai/settings", `,"model":"m"`)
			rig.want(http.StatusOK, http.MethodPost, "/api/ai/test", "", nil)
			if cfg := rig.lastConfig(); cfg.Key != tc.key || cfg.Headers["X-Org"] != tc.header {
				t.Fatalf("saved key %q and header %q", cfg.Key, cfg.Headers["X-Org"])
			}
		})
	}
}

func TestAIServiceRules(t *testing.T) {
	rig := newAIRig(t, testStore(t), nil)
	rig.refused(http.StatusUnprocessableEntity, "ai_bad_address", http.MethodPost, "/api/ai/models",
		`{"service":"custom","baseUrl":"http://ai.test"}`)
	for _, extra := range []string{`"model":""`, `"model":"a\nb"`, `"model":"m","key":"a\r\nX: y"`, `"model":"m","key":"é"`,
		`"model":"m","headers":{"X Y":"z"}`, `"model":"m","headers":{"X":"a\nb"}`, `"model":"m","other":1`, `"key":"k"`} {
		rig.refused(http.StatusBadRequest, "invalid_body", http.MethodPut, "/api/ai/settings",
			`{"service":"custom","baseUrl":"https://ai.test",`+extra+`}`)
	}
	rig.refused(http.StatusBadRequest, "invalid_body", http.MethodPost, "/api/ai/models",
		`{"service":"nope","baseUrl":"https://ai.test"}`)

	rig.srv.ai.listModels = func(context.Context, provider.Config) ([]provider.ModelInfo, error) {
		return nil, &ai.Failure{Code: ai.CodeKeyRejected, Cause: errors.New("PRIVATE")}
	}
	rig.refused(http.StatusUnprocessableEntity, "ai_key_rejected", http.MethodPost, "/api/ai/models",
		`{"service":"custom","baseUrl":"https://ai.test"}`)
}

func TestRestoredBackupNeedsTheKeyAgain(t *testing.T) {
	st := testStore(t)
	newAIRig(t, st, nil).save()

	rig := newAIRig(t, st, func(cfg *config.Config) { cfg.DBURL = "postgres://app:second-password@db/helio" })
	var settings aiSettingsResponse
	rig.want(http.StatusOK, http.MethodGet, "/api/ai/settings", "", &settings)
	if !settings.Configured || settings.KeyReadable {
		t.Fatalf("settings = %+v", settings)
	}
	if _, err := rig.srv.ai.Current(t.Context()); !errors.Is(err, ai.ErrNotSetUp) {
		t.Fatalf("Current = %v", err)
	}
	rig.refused(http.StatusConflict, "ai_not_set_up", http.MethodPatch, "/api/ai/settings", `{"enabled":true}`)
	rig.save()
	if _, err := rig.srv.ai.Current(t.Context()); err != nil {
		t.Fatalf("Current after a new key = %v", err)
	}
}

type fakeChatGPT struct {
	chatgptTokens
	erased bool
}

func (f *fakeChatGPT) Token(context.Context) (string, error) { return "chatgpt-token", nil }
func (f *fakeChatGPT) Status(context.Context) (bool, bool, string, error) {
	return !f.erased, false, "owner@example.com", nil
}
func (f *fakeChatGPT) SignOut(context.Context) error {
	f.erased = true
	return nil
}

func TestChatGPTService(t *testing.T) {
	rig := readyAIRig(t, nil)
	rig.refused(http.StatusUnprocessableEntity, "ai_sign_in_needed", http.MethodPost, "/api/ai/models", `{"service":"chatgpt"}`)

	signedOut, account := rig.srv.ai.chatgpt, &fakeChatGPT{}
	rig.srv.ai.chatgpt = account
	var saved aiSavedResponse
	rig.want(http.StatusOK, http.MethodPut, "/api/ai/settings",
		`{"service":"chatgpt","model":"gpt","baseUrl":"https://evil.test","key":"ignored"}`, &saved)
	cfg := rig.lastConfig()
	if token, err := cfg.Token(t.Context()); err != nil || token != "chatgpt-token" || cfg.Key != "" ||
		cfg.BaseURL != provider.ChatGPTURL {
		t.Fatalf("config = %+v, token err = %v", cfg, err)
	}
	if s := saved.Settings; *s.Host != "api.openai.com" || s.KeyHint != nil || !s.ChatGPT.SignedIn || *s.ChatGPT.Email != "owner@example.com" {
		t.Fatalf("settings = %+v", saved.Settings)
	}
	if n := tableCount(t, rig.st, "ai_settings WHERE secret IS NOT NULL"); n != 0 {
		t.Fatal("the old key was kept")
	}

	rig.srv.ai.chatgpt = signedOut
	if _, err := rig.srv.ai.Current(t.Context()); !errors.Is(err, ai.ErrNotSetUp) {
		t.Fatalf("Current while signed out = %v", err)
	}
	rig.srv.ai.chatgpt = account
	rig.want(http.StatusNoContent, http.MethodDelete, "/api/ai/settings", "", nil)
	if !account.erased {
		t.Fatal("the sign-in was kept")
	}
}

func TestChatGPTNeedsConsentForBriefs(t *testing.T) {
	rig := newAIRig(t, testStore(t), nil)
	rig.srv.ai.chatgpt = &fakeChatGPT{}
	const chatgpt = `{"service":"chatgpt","model":"gpt"}`
	const custom = `{"service":"custom","baseUrl":"https://ai.test","model":"m"}`
	steps := []struct {
		name, method, body string
		briefs             bool
	}{
		{"first save", http.MethodPut, chatgpt, false},
		{"consent", http.MethodPatch, `{"briefs":true}`, true},
		{"same service again", http.MethodPut, chatgpt, true},
		{"another service", http.MethodPut, custom, true},
		{"back to chatgpt", http.MethodPut, chatgpt, false},
		{"away without consent", http.MethodPut, custom, false},
	}
	for _, step := range steps {
		rig.want(http.StatusOK, step.method, "/api/ai/settings", step.body, nil)
		var settings aiSettingsResponse
		rig.want(http.StatusOK, http.MethodGet, "/api/ai/settings", "", &settings)
		if settings.Briefs != step.briefs || !settings.Enabled {
			t.Fatalf("%s: briefs = %v, enabled = %v", step.name, settings.Briefs, settings.Enabled)
		}
	}
}

func TestTurningOffStopsAnswers(t *testing.T) {
	rig := readyAIRig(t, nil)
	started, call := rig.ask("", "Still there?")
	call.say("Yes")
	rig.want(http.StatusOK, http.MethodPatch, "/api/ai/settings", `{"enabled":false}`, nil)
	if _, done := rig.listen(started.AnswerID).readAll(); done.Status != "stopped" || done.Text != "Yes" {
		t.Fatalf("done = %+v", done)
	}
}

func TestTurningOffDuringAQuestionStopsIt(t *testing.T) {
	for _, off := range []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPatch, "/api/ai/settings", `{"enabled":false}`, http.StatusOK},
		{http.MethodDelete, "/api/ai/settings", "", http.StatusNoContent},
	} {
		t.Run(off.method, func(t *testing.T) {
			rig := readyAIRig(t, nil)
			// The owner turns AI off just after the question read the settings.
			rig.srv.ai.newModel = func(cfg provider.Config) (ai.Model, error) {
				rig.want(off.status, off.method, off.path, off.body, nil)
				return fakeModel{cfg.Model}, nil
			}
			started, _ := rig.ask("", "Too late?")
			if _, done := rig.listen(started.AnswerID).readAll(); done.Status != "stopped" {
				t.Fatalf("done = %+v", done)
			}
		})
	}
}
