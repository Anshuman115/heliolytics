package provider

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/shared"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

func (c *client) streamChat(ctx context.Context, opts []option.RequestOption, req ai.Request, text *answerText) (ai.Reply, error) {
	messages, err := c.chatMessages(req)
	if err != nil {
		return ai.Reply{}, err
	}
	params := openai.ChatCompletionNewParams{
		Model:         c.cfg.Model,
		Messages:      messages,
		StreamOptions: openai.ChatCompletionStreamOptionsParam{IncludeUsage: openai.Bool(true)},
	}
	for _, spec := range req.Tools {
		params.Tools = append(params.Tools, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        spec.Name,
			Description: openai.String(spec.Description),
			Parameters:  spec.Schema,
		}))
	}

	service := openai.NewChatCompletionService()
	stream := service.NewStreaming(ctx, params, opts...).WithEventsMode()
	defer stream.Close()

	var reply ai.Reply
	var calls chatCalls
	var thoughts reasoning
	finish := ""
	for stream.Next() {
		chunk := stream.Current()
		if fault := chunk.JSON.ExtraFields["error"].Raw(); fault != "" && fault != "null" {
			return reply, refusal(0, []byte(chunk.RawJSON()))
		}
		if chunk.Usage.TotalTokens > 0 {
			reply.Usage = ai.Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		choice := chunk.Choices[0]
		if err := thoughts.add(choice.Delta); err != nil {
			return reply, err
		}
		text.add(choice.Delta.Content)
		text.add(choice.Delta.Refusal)
		for _, part := range choice.Delta.ToolCalls {
			calls.add(part)
		}
		if choice.FinishReason != "" {
			finish = choice.FinishReason
		}
	}
	switch finish {
	case "":
		return reply, errCut
	case "length", "content_filter", "error":
		return reply, &ai.Failure{Code: ai.CodeFailed, Cause: errors.New("reply was cut off by the service")}
	}
	reply.Calls = calls.done()
	reply.Opaque, err = thoughts.opaque()
	return reply, err
}

func (c *client) chatMessages(req ai.Request) ([]openai.ChatCompletionMessageParamUnion, error) {
	messages := make([]openai.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)
	if req.System != "" {
		messages = append(messages, openai.SystemMessage(req.System))
	}
	for _, message := range req.Messages {
		switch message.Role {
		case ai.RoleUser:
			messages = append(messages, openai.UserMessage(message.Text))
		case ai.RoleTool:
			messages = append(messages, openai.ToolMessage(message.Text, message.CallID))
		case ai.RoleAssistant:
			back, err := c.assistantMessage(message)
			if err != nil {
				return nil, err
			}
			messages = append(messages, openai.ChatCompletionMessageParamUnion{OfAssistant: back})
		}
	}
	return messages, nil
}

func (c *client) assistantMessage(message ai.Message) (*openai.ChatCompletionAssistantMessageParam, error) {
	back := &openai.ChatCompletionAssistantMessageParam{}
	back.Content.OfString = openai.String(message.Text)
	for _, call := range message.Calls {
		back.ToolCalls = append(back.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
			OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
				ID: call.ID,
				Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
					Name: call.Name, Arguments: string(call.Args),
				},
			},
		})
	}
	var thoughts reasoning
	if message.Opaque != nil {
		if err := json.Unmarshal(message.Opaque, &thoughts); err != nil {
			return nil, err
		}
	}
	if extra := thoughts.fields(c.cfg.Service == ServiceBifrost, c.isDeepSeek()); len(extra) > 0 {
		back.SetExtraFields(extra)
	}
	return back, nil
}

// chatCalls puts streamed tool calls back together.
type chatCalls struct {
	calls []*chatCall
	at    map[int64]*chatCall
}

type chatCall struct {
	id, name string
	args     strings.Builder
}

// add finds the call by index. A new id on a used index is another call: some
// services number every call 0.
func (c *chatCalls) add(part openai.ChatCompletionChunkChoiceDeltaToolCall) {
	call := c.at[part.Index]
	if call == nil || part.ID != "" && call.id != "" && part.ID != call.id {
		if c.at == nil {
			c.at = map[int64]*chatCall{}
		}
		call = &chatCall{}
		c.at[part.Index] = call
		c.calls = append(c.calls, call)
	}
	if part.ID != "" {
		call.id = part.ID
	}
	if part.Function.Name != "" {
		call.name = part.Function.Name
	}
	call.args.WriteString(part.Function.Arguments)
}

func (c *chatCalls) done() []ai.ToolCall {
	var calls []ai.ToolCall
	for _, call := range c.calls {
		if call.id == "" {
			call.id = "call_" + rand.Text()
		}
		calls = append(calls, ai.ToolCall{ID: call.id, Name: call.name, Args: arguments(call.args.String())})
	}
	return calls
}

// reasoning is what a thinking model wants back with its tool calls. Services
// name it reasoning_content (DeepSeek), or reasoning and reasoning_details
// (OpenRouter, Bifrost).
type reasoning struct {
	Content string           `json:"reasoning_content,omitempty"`
	Plain   string           `json:"reasoning,omitempty"`
	Details []map[string]any `json:"reasoning_details,omitempty"`
}

func (r *reasoning) add(delta openai.ChatCompletionChunkChoiceDelta) error {
	extra := delta.JSON.ExtraFields
	if extra["reasoning_content"].Raw() == "" && extra["reasoning"].Raw() == "" && extra["reasoning_details"].Raw() == "" {
		return nil
	}
	var piece reasoning
	if err := json.Unmarshal([]byte(delta.RawJSON()), &piece); err != nil {
		return err
	}
	r.Content += piece.Content
	r.Plain += piece.Plain
	for _, detail := range piece.Details {
		r.addDetail(detail)
	}
	return nil
}

// addDetail joins the pieces of one block. An encrypted block comes whole.
func (r *reasoning) addDetail(detail map[string]any) {
	if n := len(r.Details); n > 0 {
		last := r.Details[n-1]
		lastIndex, _ := last["index"].(float64)
		index, _ := detail["index"].(float64)
		if lastIndex == index && last["data"] == nil && detail["data"] == nil {
			for name, value := range detail {
				piece, isText := value.(string)
				before, _ := last[name].(string)
				switch {
				case value == nil:
				case isText && (name == "text" || name == "summary"):
					last[name] = before + piece
				default:
					last[name] = value
				}
			}
			return
		}
	}
	r.Details = append(r.Details, detail)
}

func (r *reasoning) opaque() (json.RawMessage, error) {
	if r.Content == "" && r.Plain == "" && len(r.Details) == 0 {
		return nil, nil
	}
	return json.Marshal(r)
}

// fields returns the reasoning under the names it came with. Bifrost releases
// before late 2026 read only reasoning_content. DeepSeek refuses a tool round
// when any earlier answer lacks the field, and Bifrost drops an empty one, so
// an answer without reasoning gets a space.
func (r *reasoning) fields(bifrost, deepSeek bool) map[string]any {
	fields := map[string]any{}
	content := r.Content
	if content == "" && (bifrost || deepSeek) {
		content = r.Plain
	}
	if content == "" && deepSeek {
		content = " "
	}
	if content != "" {
		fields["reasoning_content"] = content
	}
	if r.Plain != "" {
		fields["reasoning"] = r.Plain
	}
	if len(r.Details) > 0 {
		fields["reasoning_details"] = r.Details
	}
	return fields
}
