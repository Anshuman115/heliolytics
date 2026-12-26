package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/ai/provider"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/secret"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	maxAIBody       int64 = 16 << 10
	maxAIModelRunes       = 200
	maxAIHeaders          = 10
	// A shorter key would be mostly revealed by its last characters.
	minHintedKey = 12
	keyHintChars = 4

	aiRoute = "/api/ai"
	// A ChatGPT sign-in uses the public API too, with its token instead of a key.
	chatgptBaseURL = "https://api.openai.com/v1"
)

// chatgptTokens is the owner's ChatGPT sign-in.
type chatgptTokens interface {
	// Token returns a current bearer value. When the owner must sign in, the
	// error is an *ai.Failure with ai.CodeSignInNeeded.
	Token(ctx context.Context) (string, error)
	Status(ctx context.Context) (signedIn, needsSignIn bool, email string, err error)
	Models(ctx context.Context) ([]provider.ModelInfo, error)
	SignOut(ctx context.Context) error
}

type signedOut struct{}

func (signedOut) Token(context.Context) (string, error) {
	return "", &ai.Failure{Code: ai.CodeSignInNeeded}
}
func (signedOut) Status(context.Context) (bool, bool, string, error) { return false, false, "", nil }
func (signedOut) Models(context.Context) ([]provider.ModelInfo, error) {
	return nil, &ai.Failure{Code: ai.CodeSignInNeeded}
}
func (signedOut) SignOut(context.Context) error { return nil }

// aiHandler owns the model settings, the chats and the running answers.
type aiHandler struct {
	st         *store.Store
	tools      []ai.Tool
	secrets    *secret.Box
	chatgpt    chatgptTokens
	now        func() time.Time
	background *background

	// The AI service. Tests replace these.
	services     func() []provider.Service
	cleanURL     func(raw string) (string, error)
	check        func(context.Context, provider.Config) provider.Checks
	listModels   func(context.Context, provider.Config) ([]provider.ModelInfo, error)
	newModel     func(provider.Config) (ai.Model, error)
	askModel     func(context.Context, ai.Model, ai.Question, ai.Events) (ai.Answer, error)
	systemPrompt func(today time.Time) string

	runs      *liveRuns
	runLimit  time.Duration
	saveEvery time.Duration
	keepAlive time.Duration

	settling sync.Mutex
	settled  bool
}

// newAIHandler takes a nil chatgpt for a server without that sign-in.
func newAIHandler(st *store.Store, tools []ai.Tool, secrets *secret.Box, chatgpt chatgptTokens,
	now func() time.Time, background *background) *aiHandler {
	if chatgpt == nil {
		chatgpt = signedOut{}
	}
	return &aiHandler{
		st: st, tools: tools, secrets: secrets, chatgpt: chatgpt, now: now, background: background,
		services: provider.Services, cleanURL: provider.CleanURL, check: provider.Check,
		listModels: provider.Models, newModel: provider.New, askModel: ai.Ask, systemPrompt: basicPrompt,
		runs: newLiveRuns(), runLimit: 5 * time.Minute, saveEvery: 3 * time.Second, keepAlive: 15 * time.Second,
	}
}

// aiSecret is the plain content of ai_settings.secret.
type aiSecret struct {
	Key     string            `json:"key,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

func (h *aiHandler) sealSecret(s aiSecret) []byte {
	if s.Key == "" && len(s.Headers) == 0 {
		return nil
	}
	plain, _ := json.Marshal(s) // strings always encode
	return h.secrets.Seal(plain)
}

// openSecret returns false when the value was sealed with another database
// password, as after a restore on another server.
func (h *aiHandler) openSecret(sealed []byte) (aiSecret, bool) {
	var s aiSecret
	if sealed == nil {
		return s, true
	}
	plain, err := h.secrets.Open(sealed)
	if err != nil || json.Unmarshal(plain, &s) != nil {
		return aiSecret{}, false
	}
	return s, true
}

func keyHint(key string) *string {
	if len(key) < minHintedKey {
		return nil
	}
	return new(key[len(key)-keyHintChars:])
}

// Current implements ai.ModelSource.
func (h *aiHandler) Current(ctx context.Context) (ai.Model, error) {
	saved, cfg, err := h.savedConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !saved.Enabled {
		return nil, ai.ErrOff
	}
	return h.newModel(cfg)
}

// savedConfig returns ai.ErrNotSetUp when there are no settings or they cannot
// be used: an unreadable key, or a ChatGPT service without a sign-in.
func (h *aiHandler) savedConfig(ctx context.Context) (*store.AISettings, provider.Config, error) {
	saved, err := h.st.GetAISettings(ctx)
	if err != nil {
		return nil, provider.Config{}, err
	}
	if saved == nil {
		return nil, provider.Config{}, ai.ErrNotSetUp
	}
	cfg := provider.Config{
		Service: saved.Service, BaseURL: saved.BaseURL, Model: saved.Model, Format: ai.Format(saved.Format),
	}
	if saved.Service == provider.ServiceChatGPT {
		signedIn, needsSignIn, _, err := h.chatgpt.Status(ctx)
		if err != nil {
			return nil, provider.Config{}, err
		}
		if !signedIn && !needsSignIn {
			return nil, provider.Config{}, ai.ErrNotSetUp
		}
		cfg.Token = h.chatgpt.Token
		return saved, cfg, nil
	}
	s, ok := h.openSecret(saved.Secret)
	if !ok {
		return nil, provider.Config{}, ai.ErrNotSetUp
	}
	cfg.Key, cfg.Headers = s.Key, s.Headers
	return saved, cfg, nil
}

type aiSettingsResponse struct {
	Enabled     bool               `json:"enabled"`
	Configured  bool               `json:"configured"`
	Briefs      bool               `json:"briefs"`
	Service     *string            `json:"service"`
	BaseURL     *string            `json:"baseUrl"`
	Host        *string            `json:"host"`
	Model       *string            `json:"model"`
	KeyHint     *string            `json:"keyHint"`
	KeyReadable bool               `json:"keyReadable"`
	HeaderNames []string           `json:"headerNames"`
	TestedAt    *string            `json:"testedAt"`
	ChatGPT     chatgptResponse    `json:"chatgpt"`
	Services    []provider.Service `json:"services"`
}

type chatgptResponse struct {
	SignedIn    bool    `json:"signedIn"`
	Email       *string `json:"email"`
	NeedsSignIn bool    `json:"needsSignIn"`
}

type aiChecksResponse struct {
	Checks provider.Checks `json:"checks"`
}

type aiSavedResponse struct {
	Saved bool `json:"saved"`
	aiChecksResponse
	Settings aiSettingsResponse `json:"settings"`
}

type aiModelsResponse struct {
	Models []provider.ModelInfo `json:"models"`
}

func (h *aiHandler) settings(ctx context.Context) (aiSettingsResponse, error) {
	out := aiSettingsResponse{Briefs: true, KeyReadable: true, HeaderNames: []string{}, Services: h.services()}
	if out.Services == nil {
		out.Services = []provider.Service{}
	}
	signedIn, needsSignIn, email, err := h.chatgpt.Status(ctx)
	if err != nil {
		return out, err
	}
	out.ChatGPT = chatgptResponse{SignedIn: signedIn, Email: optionalString(email), NeedsSignIn: needsSignIn}

	saved, err := h.st.GetAISettings(ctx)
	if err != nil || saved == nil {
		return out, err
	}
	s, readable := h.openSecret(saved.Secret)
	out.Configured, out.Enabled, out.Briefs = true, saved.Enabled, saved.Briefs
	out.Service, out.Model = &saved.Service, &saved.Model
	out.KeyHint, out.KeyReadable = saved.KeyHint, readable
	out.HeaderNames = slices.AppendSeq(out.HeaderNames, maps.Keys(s.Headers))
	slices.Sort(out.HeaderNames)
	out.TestedAt = new(formatInstant(saved.TestedAt))
	address, err := url.Parse(saved.BaseURL)
	if err != nil {
		return out, err
	}
	out.BaseURL, out.Host = &saved.BaseURL, &address.Host
	return out, nil
}

func (h *aiHandler) getSettings(w http.ResponseWriter, r *http.Request) {
	out, err := h.settings(r.Context())
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// aiServiceRequest is a service the owner typed. A nil key or nil headers means
// the saved ones, if they belong to the same service and address.
type aiServiceRequest struct {
	service string
	baseURL string
	model   string
	key     *string
	headers map[string]string
}

func prepareAISettings(_ *http.Request, body []byte) (any, error) { return parseAIService(body, true) }

func prepareAIModels(_ *http.Request, body []byte) (any, error) { return parseAIService(body, false) }

func parseAIService(body []byte, withModel bool) (any, error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	if _, hasModel := fields["model"]; hasModel != withModel {
		return nil, invalid
	}
	var in aiServiceRequest
	for name, raw := range fields {
		var target any
		switch name {
		case "service":
			target = &in.service
		case "baseUrl":
			target = &in.baseURL
		case "model":
			target = &in.model
		case "key":
			target = &in.key
		case "headers":
			target = &in.headers
		default:
			return nil, invalid
		}
		if json.Unmarshal(raw, target) != nil {
			return nil, invalid
		}
	}
	in.model = strings.TrimSpace(in.model)
	if withModel && (in.model == "" || utf8.RuneCountInString(in.model) > maxAIModelRunes ||
		strings.ContainsFunc(in.model, isControl)) {
		return nil, invalid
	}
	if in.key != nil {
		in.key = new(strings.TrimSpace(*in.key))
		if !headerValue(*in.key) {
			return nil, invalid
		}
	}
	if len(in.headers) > maxAIHeaders {
		return nil, invalid
	}
	for name, value := range in.headers {
		if !headerName(name) || !headerValue(value) {
			return nil, invalid
		}
	}
	return in, nil
}

// headerValue reports whether s is printable ASCII. A key travels in a header.
func headerValue(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' })
}

// headerName reports whether s is an HTTP token (RFC 9110).
func headerName(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r > '~' || strings.ContainsRune(`"(),/:;<=>?@[\]{}`, r)
	})
}

// config joins the request with the saved key. A new service or address never
// gets that key, so a stolen token cannot send it somewhere else.
func (h *aiHandler) config(ctx context.Context, in aiServiceRequest) (provider.Config, error) {
	if in.service == provider.ServiceChatGPT {
		return provider.Config{
			Service: in.service, BaseURL: chatgptBaseURL, Model: in.model, Token: h.chatgpt.Token,
		}, nil
	}
	if !slices.ContainsFunc(h.services(), func(s provider.Service) bool { return s.ID == in.service }) {
		return provider.Config{}, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	address, err := h.cleanURL(in.baseURL)
	if err != nil {
		return provider.Config{}, middleware.Fail(http.StatusUnprocessableEntity, middleware.CodeAIBadAddress)
	}
	saved, err := h.st.GetAISettings(ctx)
	if err != nil {
		return provider.Config{}, err
	}
	var s aiSecret
	if saved != nil && saved.Service == in.service && saved.BaseURL == address {
		s, _ = h.openSecret(saved.Secret)
	}
	if in.key != nil {
		s.Key = *in.key
	}
	if in.headers != nil {
		s.Headers = in.headers
	}
	return provider.Config{
		Service: in.service, BaseURL: address, Model: in.model, Key: s.Key, Headers: s.Headers,
	}, nil
}

// putSettings saves only a model that passed every check.
func (h *aiHandler) putSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := h.background.replyTime(r)
	defer cancel()
	cfg, err := h.config(ctx, middleware.Payload(r).(aiServiceRequest))
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	checks := h.check(ctx, cfg)
	if checks.OK() {
		err := h.st.PutAISettings(r.Context(), store.AISettings{
			Service: cfg.Service, BaseURL: cfg.BaseURL, Model: cfg.Model, Format: string(checks.Format),
			Secret: h.sealSecret(aiSecret{Key: cfg.Key, Headers: cfg.Headers}), KeyHint: keyHint(cfg.Key),
			TestedAt: h.now(),
		})
		if err != nil {
			writeAIFailure(w, err)
			return
		}
	}
	settings, err := h.settings(r.Context())
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	writeJSON(w, http.StatusOK, aiSavedResponse{
		Saved: checks.OK(), aiChecksResponse: aiChecksResponse{Checks: checks}, Settings: settings,
	})
}

func (h *aiHandler) testSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := h.background.replyTime(r)
	defer cancel()
	saved, cfg, err := h.savedConfig(ctx)
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	checks := h.check(ctx, cfg)
	if checks.OK() {
		if err := h.st.SetAITested(r.Context(), saved.SavedAt, string(checks.Format), h.now()); err != nil {
			writeAIFailure(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, aiChecksResponse{Checks: checks})
}

func (h *aiHandler) serviceModels(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := h.background.replyTime(r)
	defer cancel()
	in := middleware.Payload(r).(aiServiceRequest)
	cfg, err := h.config(ctx, in)
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	var models []provider.ModelInfo
	if in.service == provider.ServiceChatGPT {
		models, err = h.chatgpt.Models(ctx)
	} else {
		models, err = h.listModels(ctx, cfg)
	}
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	if models == nil {
		models = []provider.ModelInfo{}
	}
	writeJSON(w, http.StatusOK, aiModelsResponse{Models: models})
}

type aiSwitches struct {
	enabled *bool
	briefs  *bool
}

func prepareAISwitches(_ *http.Request, body []byte) (any, error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	var in aiSwitches
	for name, target := range map[string]**bool{"enabled": &in.enabled, "briefs": &in.briefs} {
		raw, ok := fields[name]
		if !ok {
			continue
		}
		if json.Unmarshal(raw, target) != nil || *target == nil {
			return nil, invalid
		}
		delete(fields, name)
	}
	if len(fields) != 0 || in == (aiSwitches{}) {
		return nil, invalid
	}
	return in, nil
}

func (h *aiHandler) patchSettings(w http.ResponseWriter, r *http.Request) {
	in := middleware.Payload(r).(aiSwitches)
	if in.enabled != nil && *in.enabled {
		if _, _, err := h.savedConfig(r.Context()); err != nil {
			writeAIFailure(w, err)
			return
		}
	}
	found, err := h.st.SetAISwitches(r.Context(), in.enabled, in.briefs)
	if err == nil && !found {
		err = ai.ErrNotSetUp
	}
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	if in.enabled != nil && !*in.enabled {
		h.runs.stop(everyRun)
	}
	h.getSettings(w, r)
}

func (h *aiHandler) deleteSettings(w http.ResponseWriter, r *http.Request) {
	err := h.st.DeleteAISettings(r.Context())
	if err == nil {
		h.runs.stop(everyRun)
		err = h.chatgpt.SignOut(r.Context())
	}
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeAIFailure answers any error of the AI routes.
func writeAIFailure(w http.ResponseWriter, err error) {
	var controlled *middleware.Error
	var failure *ai.Failure
	switch {
	case errors.As(err, &controlled):
		middleware.WriteError(w, controlled)
	case errors.As(err, &failure):
		middleware.WriteCode(w, http.StatusUnprocessableEntity, failure.Code)
	case errors.Is(err, ai.ErrOff):
		middleware.WriteCode(w, http.StatusConflict, middleware.CodeAIOff)
	case errors.Is(err, ai.ErrNotSetUp):
		middleware.WriteCode(w, http.StatusConflict, middleware.CodeAINotSetUp)
	case errors.Is(err, store.ErrAIBusy):
		middleware.WriteCode(w, http.StatusConflict, middleware.CodeAIBusy)
	case errors.Is(err, store.ErrAIDailyLimit):
		middleware.WriteCode(w, http.StatusTooManyRequests, middleware.CodeAIDailyLimit)
	case errors.Is(err, store.ErrAINotFound):
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
	default:
		writeStoreFailure(w, aiRoute, err, "")
	}
}
