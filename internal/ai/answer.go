package ai

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
)

const maxRounds = 6

const lastTurn = "\n\nYou have used all your lookups. Answer now from what you already have, and say what is missing."

type Question struct {
	System    string
	History   []Message
	Text      string
	Tools     []Tool
	SessionID string
}

// Events reports progress. Reset means the text so far was not the answer and
// must be dropped. A nil field is skipped.
type Events struct {
	Text  func(piece string)
	Reset func()
	Using func(Source)
}

type Answer struct {
	Text    string
	Sources []Source
	Usage   Usage
}

// Ask runs the tool loop until the model answers. On an error the returned
// Answer still holds the text, sources and usage so far.
func Ask(ctx context.Context, model Model, q Question, on Events) (Answer, error) {
	var answer Answer
	messages := append(slices.Clone(q.History), Message{Role: RoleUser, Text: q.Text})
	specs := make([]ToolSpec, len(q.Tools))
	for i, tool := range q.Tools {
		specs[i] = tool.ToolSpec
	}

	for round := 0; ; round++ {
		req := Request{System: q.System, Messages: messages, Tools: specs, SessionID: q.SessionID}
		last := round == maxRounds
		if last {
			req.System += lastTurn
			req.Tools = nil
		}
		var text strings.Builder
		reply, err := model.Stream(ctx, req, func(piece string) {
			text.WriteString(piece)
			if on.Text != nil {
				on.Text(piece)
			}
		})
		answer.Text = text.String()
		answer.Usage.InputTokens += reply.Usage.InputTokens
		answer.Usage.OutputTokens += reply.Usage.OutputTokens
		if err != nil {
			return answer, err
		}
		if len(reply.Calls) == 0 || last {
			if strings.TrimSpace(answer.Text) == "" {
				return answer, &Failure{Code: CodeFailed, Cause: errors.New("empty answer")}
			}
			return answer, nil
		}

		if answer.Text != "" {
			answer.Text = ""
			if on.Reset != nil {
				on.Reset()
			}
		}
		messages = append(messages, Message{Role: RoleAssistant, Text: reply.Text, Calls: reply.Calls, Opaque: reply.Opaque})
		for _, call := range reply.Calls {
			result, source := runTool(ctx, q.Tools, call)
			if err := ctx.Err(); err != nil {
				if errors.Is(err, context.DeadlineExceeded) {
					err = &Failure{Code: CodeTimeout, Cause: err}
				}
				return answer, err
			}
			if source != nil && !slices.Contains(answer.Sources, *source) {
				answer.Sources = append(answer.Sources, *source)
				if on.Using != nil {
					on.Using(*source)
				}
			}
			messages = append(messages, Message{Role: RoleTool, CallID: call.ID, Text: result})
		}
	}
}

// runTool returns the JSON for the model. The source is nil when the call failed.
func runTool(ctx context.Context, tools []Tool, call ToolCall) (string, *Source) {
	i := slices.IndexFunc(tools, func(tool Tool) bool { return tool.Name == call.Name })
	if i < 0 {
		return toolError("there is no tool with this name"), nil
	}
	if !json.Valid(call.Args) {
		return toolError("the arguments are not valid JSON"), nil
	}
	output, err := tools[i].Run(ctx, call.Args)
	var input *InputError
	if errors.As(err, &input) {
		return toolError(input.Reason), nil
	}
	var result []byte
	if err == nil {
		result, err = json.Marshal(output.Value)
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("ai tool=%s error=%s", call.Name, ErrorKind(err))
		}
		return toolError("data not available"), nil
	}
	return string(result), output.Source
}

func toolError(reason string) string {
	body, _ := json.Marshal(map[string]string{"error": reason})
	return string(body)
}
