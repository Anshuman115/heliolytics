// Package provider talks to OpenAI-compatible services.
package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/openai/openai-go/v4/option"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

const (
	ServiceBifrost     = "bifrost"
	ServiceCommandCode = "commandcode"
	ServiceOpenRouter  = "openrouter"
	ServiceOpenAI      = "openai"
	ServiceOllama      = "ollama"
	ServiceCustom      = "custom"
	ServiceChatGPT     = "chatgpt"
)

// Service is one choice on the settings page. BaseURL is empty when the owner
// must type it.
type Service struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	BaseURL  string `json:"baseUrl"`
	NeedsKey bool   `json:"needsKey"`
}

// Config is one service and model. Token, when set, supplies the bearer value
// for each request instead of Key. An empty BaseURL means the address of the
// service. ChatGPT always uses its own address and no extra headers, so its
// token cannot go anywhere else.
type Config struct {
	Service string
	BaseURL string
	Key     string
	Headers map[string]string
	Model   string
	Format  ai.Format
	Token   func(context.Context) (string, error)
}

type ModelInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Checks is what the settings page shows after a test. Format is the wire
// format that worked. Code is the ai.Code of the first check that failed.
type Checks struct {
	Connected bool      `json:"connected"`
	Model     bool      `json:"model"`
	Streams   bool      `json:"streams"`
	Tools     bool      `json:"tools"`
	Millis    int64     `json:"millis"`
	Code      string    `json:"code,omitempty"`
	Format    ai.Format `json:"-"`
}

func (c Checks) OK() bool { return c.Connected && c.Model && c.Streams && c.Tools }

var services = []Service{
	{ID: ServiceBifrost, Name: "Bifrost", NeedsKey: true},
	{ID: ServiceCommandCode, Name: "Command Code", BaseURL: "https://api.commandcode.ai/provider/v1", NeedsKey: true},
	{ID: ServiceOpenRouter, Name: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", NeedsKey: true},
	{ID: ServiceOpenAI, Name: "OpenAI", BaseURL: "https://api.openai.com/v1", NeedsKey: true},
	{ID: ServiceOllama, Name: "Ollama", BaseURL: "http://host.docker.internal:11434/v1"},
	{ID: ServiceCustom, Name: "Custom"},
}

// ChatGPTURL is where a ChatGPT sign-in is used.
const ChatGPTURL = "https://api.openai.com/v1"

var chatGPTURL = ChatGPTURL

// Services lists the choices in display order, without ChatGPT.
func Services() []Service { return append([]Service(nil), services...) }

// limits are the waits of one client. idle is the longest silence on a stream.
type limits struct {
	idle      time.Duration
	retryWait time.Duration
	models    time.Duration
	check     time.Duration
	checkIdle time.Duration
}

var defaultLimits = limits{
	idle:      60 * time.Second,
	retryWait: 5 * time.Second,
	models:    20 * time.Second,
	check:     45 * time.Second,
	checkIdle: 20 * time.Second,
}

type client struct {
	cfg    Config
	base   string
	limits limits
}

func New(cfg Config) (ai.Model, error) {
	if cfg.Model == "" {
		return nil, errors.New("provider: no model")
	}
	if cfg.Format != ai.FormatResponses && cfg.Format != ai.FormatChat {
		return nil, errors.New("provider: unknown format")
	}
	return newClient(cfg, defaultLimits)
}

func newClient(cfg Config, limits limits) (*client, error) {
	base := cfg.BaseURL
	if cfg.Service == ServiceChatGPT {
		base, cfg.Headers = chatGPTURL, nil
	} else if base == "" {
		for _, service := range services {
			if service.ID == cfg.Service {
				base = service.BaseURL
			}
		}
	}
	base, err := CleanURL(base)
	if err != nil {
		return nil, err
	}
	for name, value := range cfg.Headers {
		if !validHeader(name, value) {
			return nil, errors.New("provider: bad header")
		}
	}
	return &client{cfg: cfg, base: base, limits: limits}, nil
}

func (c *client) Name() string { return c.cfg.Model }

func (c *client) Stream(ctx context.Context, req ai.Request, emit func(string)) (ai.Reply, error) {
	reply, _, err := c.turn(ctx, req, emit)
	return reply, err
}

// turn runs one model turn. accepted reports whether the service took the
// request and began a reply, also when that reply then failed.
func (c *client) turn(parent context.Context, req ai.Request, emit func(string)) (reply ai.Reply, accepted bool, err error) {
	x, ctx, done, err := c.open(parent, req.SessionID, c.limits.idle)
	if err != nil {
		return ai.Reply{}, false, err
	}
	defer done()
	opts := []option.RequestOption{
		option.WithBaseURL(c.base),
		option.WithHTTPClient(x.client()),
		option.WithMaxRetries(1),
		option.WithMaxRetryDelay(c.limits.retryWait),
	}
	text := &answerText{emit: emit}
	if c.cfg.Format == ai.FormatResponses {
		reply, err = c.streamResponses(ctx, opts, req, text)
	} else {
		reply, err = c.streamChat(ctx, opts, req, text)
	}
	text.finish()
	reply.Text = text.String()
	if err != nil || x.err != nil {
		return reply, x.accepted, x.failure(parent, ctx, err)
	}
	return reply, true, nil
}

// open prepares one exchange with the service. The context ends when nothing
// arrives for the idle time.
func (c *client) open(parent context.Context, session string, idle time.Duration) (*exchange, context.Context, func(), error) {
	token := c.cfg.Key
	if c.cfg.Token != nil {
		var err error
		if token, err = c.cfg.Token(parent); err != nil {
			return nil, nil, nil, tokenFailure(parent, err)
		}
	}
	ctx, cancel := context.WithCancelCause(parent)
	timer := time.AfterFunc(idle, func() { cancel(errIdle) })
	x := &exchange{
		setHeaders: func(h http.Header) { c.setHeaders(h, token, session) },
		alive:      func() { timer.Reset(idle) },
		signIn:     c.cfg.Service == ServiceChatGPT,
	}
	return x, ctx, func() {
		timer.Stop()
		cancel(nil)
	}, nil
}

// setHeaders puts the owner's headers last. They may replace a preset, but not
// the key or the body type.
func (c *client) setHeaders(h http.Header, token, session string) {
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	switch c.cfg.Service {
	case ServiceCommandCode:
		setCommandCode(h, "", session)
	case ServiceBifrost:
		h.Set("x-bf-disable-content-logging", "true")
		// Bifrost forwards x-bf-eh-NAME to the provider as NAME.
		setCommandCode(h, "x-bf-eh-", session)
	}
	for name, value := range c.cfg.Headers {
		switch http.CanonicalHeaderKey(name) {
		case "Authorization", "Content-Type":
		default:
			h.Set(name, value)
		}
	}
}

func setCommandCode(h http.Header, prefix, session string) {
	h.Set(prefix+"x-cmd-zdr", "1")
	if session != "" {
		h.Set(prefix+"CommandCode-Session-Id", session)
	}
}

func validHeader(name, value string) bool {
	if name == "" || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	for _, r := range name {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !letter && !strings.ContainsRune("!#$%&'*+-.^_`|~", r) {
			return false
		}
	}
	return true
}

// isDeepSeek reports a model that refuses a tool round when an earlier
// assistant message comes back without its reasoning.
func (c *client) isDeepSeek() bool {
	return strings.Contains(strings.ToLower(c.cfg.Model), "deepseek")
}
