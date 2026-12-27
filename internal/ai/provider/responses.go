package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

func (c *client) streamResponses(ctx context.Context, opts []option.RequestOption, req ai.Request, text *answerText) (ai.Reply, error) {
	input, err := responsesInput(req.Messages)
	if err != nil {
		return ai.Reply{}, err
	}
	params := responses.ResponseNewParams{
		Model:   c.cfg.Model,
		Store:   openai.Bool(false),
		Include: []responses.ResponseIncludable{responses.ResponseIncludableReasoningEncryptedContent},
	}
	if req.System != "" {
		params.Instructions = openai.String(req.System)
	}
	if tools := responsesTools(req.Tools); c.cfg.Service != ServiceChatGPT {
		params.Tools = tools
	} else if len(tools) > 0 {
		// A ChatGPT plan refuses plain functions in the tools field.
		input = slices.Insert(input, 0, responses.ResponseInputItemParamOfAdditionalTools(tools))
	}
	params.Input.OfInputItemList = input

	service := responses.NewResponseService()
	stream := service.NewStreaming(ctx, params, opts...).WithEventsMode()
	defer stream.Close()

	var reply ai.Reply
	var items []responses.ResponseStreamEventUnion
	aside := map[int64]bool{}
	for stream.Next() {
		event := stream.Current()
		switch event.Type {
		case "response.output_item.added":
			aside[event.OutputIndex] = event.Item.Phase == responses.ResponseOutputMessagePhaseCommentary
		case "response.output_text.delta", "response.refusal.delta":
			if !aside[event.OutputIndex] {
				text.add(event.Delta)
			}
		case "response.output_item.done":
			items = append(items, event)
		case "response.completed":
			reply.Usage = ai.Usage{InputTokens: event.Response.Usage.InputTokens, OutputTokens: event.Response.Usage.OutputTokens}
			slices.SortStableFunc(items, func(a, b responses.ResponseStreamEventUnion) int {
				return cmp.Compare(a.OutputIndex, b.OutputIndex)
			})
			output := event.Response.Output
			if len(items) > 0 {
				output = nil
				for _, item := range items {
					output = append(output, item.Item)
				}
			}
			reply.Calls, reply.Opaque, err = readOutput(output)
			return reply, err
		case "response.failed":
			return reply, refusal(0, []byte(event.Response.RawJSON()))
		case "response.incomplete":
			return reply, &ai.Failure{Code: ai.CodeFailed, Cause: errors.New("reply was cut off by the service")}
		case "error", "":
			return reply, refusal(0, []byte(event.RawJSON()))
		}
	}
	return reply, errCut
}

// readOutput keeps every item as it came, because the model wants its reasoning
// back before the calls it led to. Reasoning without content is only a pointer
// to a stored item, and nothing is stored.
func readOutput(output []responses.ResponseOutputItemUnion) ([]ai.ToolCall, json.RawMessage, error) {
	var calls []ai.ToolCall
	var keep []json.RawMessage
	for _, item := range output {
		switch item.Type {
		case "function_call":
			call := item.AsFunctionCall()
			calls = append(calls, ai.ToolCall{ID: call.CallID, Name: call.Name, Args: arguments(call.Arguments)})
		case "reasoning":
			if thought := item.AsReasoning(); thought.EncryptedContent == "" && len(thought.Content) == 0 {
				continue
			}
		case "message":
		default:
			continue
		}
		keep = append(keep, json.RawMessage(item.RawJSON()))
	}
	if keep == nil {
		return calls, nil, nil
	}
	opaque, err := json.Marshal(keep)
	return calls, opaque, err
}

func responsesInput(messages []ai.Message) (responses.ResponseInputParam, error) {
	input := make(responses.ResponseInputParam, 0, len(messages)+1)
	for _, message := range messages {
		switch message.Role {
		case ai.RoleUser:
			input = append(input, responses.ResponseInputItemParamOfMessage(message.Text, responses.EasyInputMessageRoleUser))
		case ai.RoleTool:
			output := responses.ResponseInputItemParamOfFunctionCallOutput(message.Text)
			output.OfFunctionCallOutput.CallID = openai.String(message.CallID)
			input = append(input, output)
		case ai.RoleAssistant:
			if message.Opaque != nil {
				var items []json.RawMessage
				if err := json.Unmarshal(message.Opaque, &items); err != nil {
					return nil, err
				}
				for _, item := range items {
					input = append(input, param.Override[responses.ResponseInputItemUnionParam](item))
				}
				continue
			}
			if message.Text != "" {
				input = append(input, responses.ResponseInputItemParamOfMessage(message.Text, responses.EasyInputMessageRoleAssistant))
			}
			for _, call := range message.Calls {
				input = append(input, responses.ResponseInputItemParamOfFunctionCall(string(call.Args), call.ID, call.Name))
			}
		}
	}
	return input, nil
}

func responsesTools(specs []ai.ToolSpec) []responses.ToolUnionParam {
	var tools []responses.ToolUnionParam
	for _, spec := range specs {
		tools = append(tools, responses.ToolUnionParam{OfFunction: &responses.FunctionToolParam{
			Name:        spec.Name,
			Description: openai.String(spec.Description),
			Parameters:  spec.Schema,
			Strict:      openai.Bool(false),
		}})
	}
	return tools
}

// arguments gives a call without any an empty object.
func arguments(raw string) json.RawMessage {
	if raw == "" {
		return json.RawMessage("{}")
	}
	return json.RawMessage(raw)
}
