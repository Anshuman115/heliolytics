package testutil

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const aiCheckTool = "read_test_number"

// AIMessage is one message a model was sent.
type AIMessage struct {
	Role    string
	Content any
}

func (m AIMessage) Text() string { return fmt.Sprint(m.Content) }

// AIReply is one turn of a fake model: a call of Tool with the JSON in Args, or
// Text. With Hang it says nothing more until the caller hangs up.
type AIReply struct {
	Text string
	Tool string
	Args string
	Hang bool
}

// NewAIService serves a model with the Chat Completions format and returns its
// address. It passes the connection test by itself. answer replies to the rest.
func NewAIService(t testing.TB, answer func(messages []AIMessage) AIReply) string {
	t.Helper()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []AIMessage
			Tools    []struct{ Function struct{ Name string } }
		}
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") || json.NewDecoder(r.Body).Decode(&body) != nil ||
			len(body.Messages) == 0 {
			http.NotFound(w, r)
			return
		}
		var reply AIReply
		last := body.Messages[len(body.Messages)-1]
		switch {
		case len(body.Tools) != 1 || body.Tools[0].Function.Name != aiCheckTool:
			reply = answer(body.Messages)
		case last.Role == "tool":
			reply.Text = last.Text()
		default:
			reply = AIReply{Tool: aiCheckTool, Args: "{}"}
		}

		w.Header().Set("Content-Type", "text/event-stream")
		send := func(delta map[string]any, finish any) {
			chunk, _ := json.Marshal(map[string]any{
				"id": "1", "object": "chat.completion.chunk", "created": 1, "model": "test",
				"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
			})
			_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk)
			w.(http.Flusher).Flush()
		}
		finish := "stop"
		if reply.Tool != "" {
			finish = "tool_calls"
			send(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": reply.Tool, "arguments": reply.Args},
			}}}, nil)
		} else {
			send(map[string]any{"role": "assistant", "content": reply.Text}, nil)
		}
		if reply.Hang {
			<-r.Context().Done()
			return
		}
		send(map[string]any{}, finish)
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(service.Close)
	return service.URL + "/v1"
}
