// Package provider talks to OpenAI-compatible services.
package provider

import (
	"context"
	"errors"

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
// for each request instead of Key.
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

var errNotBuilt = errors.New("provider: not built")

// Services lists the choices in display order, without ChatGPT.
func Services() []Service { return nil }

// CleanURL checks an address the owner typed and returns its stored form.
// Plain http is allowed only for a private or local host.
func CleanURL(raw string) (string, error) { return "", errNotBuilt }

func New(cfg Config) (ai.Model, error) { return nil, errNotBuilt }

// Models lists the models of a service. An error is an *ai.Failure.
func Models(ctx context.Context, cfg Config) ([]ModelInfo, error) { return nil, errNotBuilt }

// Check tries the configured model with made-up data only.
func Check(ctx context.Context, cfg Config) Checks { return Checks{Code: ai.CodeFailed} }
