// Package ai answers questions about the owner's data with a model the owner
// chose. It knows nothing about the database, HTTP routes or a vendor.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// Format is the wire format a service speaks.
type Format string

const (
	FormatResponses Format = "responses"
	FormatChat      Format = "chat"
)

// Model is one configured model. Stream calls emit with each new piece of text
// and returns when the model finished its turn.
type Model interface {
	Name() string
	Stream(ctx context.Context, req Request, emit func(text string)) (Reply, error)
}

// ModelSource returns the model in use now, or ErrOff or ErrNotSetUp.
type ModelSource interface {
	Current(ctx context.Context) (Model, error)
}

var (
	ErrOff      = errors.New("ai: turned off")
	ErrNotSetUp = errors.New("ai: not set up")
)

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one item of the conversation sent to a model. Opaque is what the
// model wants back unchanged on the next round, such as its reasoning.
type Message struct {
	Role   Role
	Text   string
	Calls  []ToolCall
	CallID string
	Opaque json.RawMessage
}

type ToolCall struct {
	ID   string
	Name string
	Args json.RawMessage
}

// Request is one model turn. SessionID is one opaque value per conversation.
type Request struct {
	System    string
	Messages  []Message
	Tools     []ToolSpec
	SessionID string
}

type Reply struct {
	Text   string
	Calls  []ToolCall
	Opaque json.RawMessage
	Usage  Usage
}

type Usage struct {
	InputTokens  int64
	OutputTokens int64
}

// ToolSpec describes a tool. Schema is a JSON Schema object.
type ToolSpec struct {
	Name        string
	Description string
	Schema      map[string]any
}

// Tool is read only. Run returns an *InputError for arguments the model can
// correct; any other error is a server fault and its text never leaves.
type Tool struct {
	ToolSpec
	Run func(ctx context.Context, args json.RawMessage) (Output, error)
}

// Output is the JSON-encodable value for the model, and what the user sees as
// its source. Source is nil when there is nothing worth naming.
type Output struct {
	Value  any
	Source *Source
}

// Source names data an answer used. The app opens the matching page from it.
type Source struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Metric string `json:"metric,omitempty"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	ID     string `json:"id,omitempty"`
}

const (
	SourceDay      = "day"
	SourceNight    = "night"
	SourceMetric   = "metric"
	SourceTrend    = "trend"
	SourceWorkouts = "workouts"
	SourceWorkout  = "workout"
	SourceProfile  = "profile"
	SourceJournal  = "journal"
)

type InputError struct{ Reason string }

func (e *InputError) Error() string { return e.Reason }

// Failure is a problem with the owner's AI service that the owner can act on.
// Code is one of the Code constants. Cause is for logs only when it holds no
// request or reply text.
type Failure struct {
	Code  string
	Cause error
}

func (f *Failure) Error() string { return f.Code }
func (f *Failure) Unwrap() error { return f.Cause }

// ErrorKind names an error for a log by its database code or its innermost
// type. The text of an error can quote a question, an argument or health data.
func ErrorKind(err error) string {
	var database interface{ SQLState() string }
	if errors.As(err, &database) {
		return "SQLSTATE:" + database.SQLState()
	}
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return fmt.Sprintf("%T", err)
		}
		err = inner
	}
}

const (
	CodeUnreachable  = "ai_unreachable"
	CodeKeyRejected  = "ai_key_rejected"
	CodeNoModel      = "ai_model_not_found"
	CodeNoTools      = "ai_no_tools"
	CodeRateLimited  = "ai_rate_limited"
	CodeNoCredit     = "ai_no_credit"
	CodeTimeout      = "ai_timeout"
	CodeSignInNeeded = "ai_sign_in_needed"
	CodeInterrupted  = "ai_interrupted"
	CodeFailed       = "ai_failed"
)
