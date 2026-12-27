package provider

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	mathrand "math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

const checkTurns = 3

// Check tries the configured model with made-up data only.
func Check(ctx context.Context, cfg Config) Checks {
	return check(ctx, cfg, defaultLimits)
}

func check(ctx context.Context, cfg Config, limits limits) Checks {
	started := time.Now()
	ctx, stop := context.WithTimeout(ctx, limits.check)
	defer stop()
	limits.idle = limits.checkIdle

	best := Checks{Code: ai.CodeFailed}
	c, err := newClient(cfg, limits)
	if err == nil && cfg.Model != "" {
		for _, format := range c.formats() {
			c.cfg.Format = format
			got := c.try(ctx)
			got.Format = format
			if best.Format == "" || got.further(best) {
				best = got
			}
			if got.OK() || got.Code == ai.CodeUnreachable || ctx.Err() != nil {
				break
			}
		}
	}
	best.Millis = time.Since(started).Milliseconds()
	return best
}

// formats is the order to try. Bifrost turns a DeepSeek Responses request into
// Chat Completions, and only a direct one can carry what DeepSeek wants back.
func (c *client) formats() []ai.Format {
	switch c.cfg.Service {
	case ServiceChatGPT:
		return []ai.Format{ai.FormatResponses}
	case ServiceOpenRouter, ServiceOllama, ServiceCustom:
		return []ai.Format{ai.FormatChat, ai.FormatResponses}
	}
	if c.isDeepSeek() {
		return []ai.Format{ai.FormatChat, ai.FormatResponses}
	}
	return []ai.Format{ai.FormatResponses, ai.FormatChat}
}

// further prefers a refused account to a format the service does not have, then
// the format that passed more checks, then the clearer reason.
func (c Checks) further(than Checks) bool {
	if a, b := c.accountRefused(), than.accountRefused(); a != b && !c.Model && !than.Model {
		return a
	}
	passed := func(c Checks) (n int) {
		for _, ok := range []bool{c.Connected, c.Model, c.Streams, c.Tools} {
			if ok {
				n++
			}
		}
		return n
	}
	if a, b := passed(c), passed(than); a != b {
		return a > b
	}
	return than.Code == ai.CodeFailed && c.Code != ai.CodeFailed
}

func (c Checks) accountRefused() bool {
	switch c.Code {
	case ai.CodeKeyRejected, ai.CodeSignInNeeded, ai.CodeNoCredit, ai.CodeRateLimited:
		return true
	}
	return false
}

// try runs one conversation that needs a tool. It starts with an earlier
// answer, because a real chat sends those back too.
func (c *client) try(ctx context.Context) Checks {
	number := strconv.Itoa(10000 + mathrand.IntN(90000))
	req := ai.Request{
		System: "This is a connection test. Do exactly what the user asks.",
		Messages: []ai.Message{
			{Role: ai.RoleUser, Text: "Say ready."},
			{Role: ai.RoleAssistant, Text: "Ready."},
			{Role: ai.RoleUser, Text: "Call the tool read_test_number once. Then reply with the number it returns and nothing else."},
		},
		Tools: []ai.ToolSpec{{
			Name:        "read_test_number",
			Description: "Returns the test number.",
			Schema:      map[string]any{"type": "object", "properties": map[string]any{}},
		}},
		SessionID: rand.Text(),
	}

	var got Checks
	for turn := range checkTurns {
		reply, accepted, err := c.turn(ctx, req, func(string) {})
		if err != nil {
			got.Code = failureCode(err)
			if turn > 0 {
				if got.Code == ai.CodeFailed {
					got.Code = ai.CodeNoTools
				}
				return got
			}
			return c.explain(ctx, req, got.Code, accepted)
		}
		got.Connected, got.Model, got.Streams = true, true, true
		if len(reply.Calls) == 0 {
			if turn > 0 && strings.Contains(digits(reply.Text), number) {
				got.Tools = true
				return got
			}
			break
		}
		req.Messages = append(req.Messages, ai.Message{Role: ai.RoleAssistant, Text: reply.Text, Calls: reply.Calls, Opaque: reply.Opaque})
		for _, call := range reply.Calls {
			result := `{"number":` + number + `}`
			if call.Name != req.Tools[0].Name || !json.Valid(call.Args) {
				result = `{"error":"wrong call"}`
			}
			req.Messages = append(req.Messages, ai.Message{Role: ai.RoleTool, CallID: call.ID, Text: result})
		}
	}
	got.Code = ai.CodeNoTools
	return got
}

// explain says how far a failed first turn got. Services refuse tools with many
// statuses, so a refused request is sent again without them to tell a model
// that has no tools from one that does not exist.
func (c *client) explain(ctx context.Context, req ai.Request, code string, accepted bool) Checks {
	switch code {
	case ai.CodeUnreachable, ai.CodeKeyRejected, ai.CodeSignInNeeded, ai.CodeTimeout:
		return Checks{Connected: accepted, Model: accepted, Code: code}
	case ai.CodeFailed, ai.CodeNoModel:
		req.Tools = nil
		req.Messages = req.Messages[:1]
		if _, _, err := c.turn(ctx, req, func(string) {}); err == nil {
			return Checks{Connected: true, Model: true, Streams: true, Code: ai.CodeNoTools}
		}
	}
	return Checks{Connected: true, Model: accepted && code != ai.CodeNoModel, Code: code}
}

func failureCode(err error) string {
	var failure *ai.Failure
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ai.CodeInterrupted
}

// digits drops what models put inside a number, such as 48,213 or **48213**.
func digits(text string) string {
	return strings.Map(func(r rune) rune {
		if r == ',' || r == ' ' || r == '\u00a0' || r == '\u202f' {
			return -1
		}
		return r
	}, text)
}
