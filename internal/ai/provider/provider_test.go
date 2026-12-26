package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

type sentRequest struct {
	path   string
	header http.Header
	raw    string
	body   map[string]any
}

// fakeService plays one step for each request, in order. The last step repeats.
type fakeService struct {
	*httptest.Server
	mu   sync.Mutex
	sent []sentRequest
}

type step func(w http.ResponseWriter, r *http.Request)

func serve(t *testing.T, steps ...step) *fakeService {
	t.Helper()
	fake := &fakeService{}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent := sentRequest{path: r.URL.Path, header: r.Header.Clone(), raw: string(raw)}
		_ = json.Unmarshal(raw, &sent.body)
		fake.mu.Lock()
		n := len(fake.sent)
		fake.sent = append(fake.sent, sent)
		fake.mu.Unlock()
		steps[min(n, len(steps)-1)](w, r)
	}))
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeService) requests() []sentRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sentRequest(nil), f.sent...)
}

// sse sends each line as one event and then ends the stream.
func sse(events ...string) step {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			var typed struct{ Type string }
			if json.Unmarshal([]byte(event), &typed) == nil && typed.Type != "" {
				fmt.Fprintf(w, "event: %s\n", typed.Type)
			}
			fmt.Fprintf(w, "data: %s\n\n", event)
			w.(http.Flusher).Flush()
		}
	}
}

func refuse(status int, body string) step {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After-Ms", "1")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func delta(fields string) string {
	return `{"id":"c1","object":"chat.completion.chunk","created":1766700000,"model":"m","choices":[{"index":0,"delta":` + fields + `,"finish_reason":null}]}`
}

func chatEnd(reason string) []string {
	return []string{
		`{"id":"c1","object":"chat.completion.chunk","created":1766700000,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"` + reason + `"}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1766700000,"model":"m","choices":[],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`,
		`[DONE]`,
	}
}

func chatText(pieces ...string) step {
	events := []string{delta(`{"role":"assistant","content":""}`)}
	for _, piece := range pieces {
		text, _ := json.Marshal(piece)
		events = append(events, delta(`{"content":`+string(text)+`}`))
	}
	return sse(append(events, chatEnd("stop")...)...)
}

func responsesText(pieces ...string) step {
	events := []string{
		`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","status":"in_progress","error":null,"output":[]}}`,
		`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
	}
	for _, piece := range pieces {
		text, _ := json.Marshal(piece)
		events = append(events, `{"type":"response.output_text.delta","sequence_number":2,"item_id":"msg_1","output_index":0,"content_index":0,"delta":`+string(text)+`}`)
	}
	return sse(append(events, responsesDone)...)
}

const responsesDone = `{"type":"response.completed","sequence_number":9,"response":{"id":"resp_1","status":"completed","error":null,"output":[],"usage":{"input_tokens":21,"output_tokens":5,"total_tokens":26}}}`

func quick() limits {
	return limits{idle: 5 * time.Second, retryWait: time.Second, models: 5 * time.Second, check: 10 * time.Second, checkIdle: 5 * time.Second}
}

func testClient(t *testing.T, cfg Config) *client {
	t.Helper()
	if cfg.Model == "" {
		cfg.Model = "m"
	}
	c, err := newClient(cfg, quick())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func ask(c *client, messages ...ai.Message) (ai.Reply, string, error) {
	var seen strings.Builder
	if messages == nil {
		messages = []ai.Message{{Role: ai.RoleUser, Text: "secret question"}}
	}
	reply, err := c.Stream(context.Background(), ai.Request{
		System: "rules", Messages: messages, SessionID: "session-1",
		Tools: []ai.ToolSpec{{Name: "get_day", Description: "One day.", Schema: map[string]any{"type": "object"}}},
	}, func(piece string) { seen.WriteString(piece) })
	return reply, seen.String(), err
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var failure *ai.Failure
	if !errors.As(err, &failure) || failure.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
	if cause := fmt.Sprint(failure.Cause); strings.Contains(cause, "secret") {
		t.Fatalf("cause holds request or reply text: %s", cause)
	}
}

func TestStreamText(t *testing.T) {
	for format, play := range map[ai.Format]step{
		ai.FormatChat:      chatText("Hel", "lo"),
		ai.FormatResponses: responsesText("Hel", "lo"),
	} {
		t.Run(string(format), func(t *testing.T) {
			fake := serve(t, play)
			reply, seen, err := ask(testClient(t, Config{Service: ServiceCustom, BaseURL: fake.URL, Key: "k", Format: format}))
			if err != nil || reply.Text != "Hello" || seen != "Hello" || len(reply.Calls) != 0 {
				t.Fatalf("reply = %+v, seen %q, err %v", reply, seen, err)
			}
			if reply.Usage.InputTokens == 0 || reply.Usage.OutputTokens == 0 {
				t.Fatalf("usage = %+v", reply.Usage)
			}
			sent := fake.requests()[0]
			if sent.header.Get("Authorization") != "Bearer k" || sent.body["stream"] != true {
				t.Fatalf("sent %v %v", sent.header, sent.body)
			}
			if format == ai.FormatResponses && (sent.body["store"] != false || sent.body["instructions"] != "rules") {
				t.Fatalf("body = %v", sent.body)
			}
		})
	}
}

func TestChatToolCallsInFragmentsAndReasoningGoesBack(t *testing.T) {
	first := append([]string{
		delta(`{"role":"assistant","content":null,"reasoning_content":""}`),
		delta(`{"reasoning_content":"Need two "}`),
		delta(`{"reasoning_content":"days."}`),
		delta(`{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"get_day","arguments":""}}]}`),
		delta(`{"tool_calls":[{"index":0,"function":{"arguments":"{\"date\":"}}]}`),
		delta(`{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"get_day","arguments":"{\"da"}}]}`),
		delta(`{"tool_calls":[{"index":0,"function":{"arguments":"\"2026-12-25\"}"}}]}`),
		delta(`{"tool_calls":[{"index":1,"function":{"arguments":"te\":\"2026-12-24\"}"}}]}`),
	}, chatEnd("tool_calls")...)
	fake := serve(t, sse(first...), chatText("Done."))
	c := testClient(t, Config{Service: ServiceBifrost, BaseURL: fake.URL, Model: "deepseek/deepseek-v4.1-flash", Format: ai.FormatChat})

	reply, seen, err := ask(c)
	if err != nil || seen != "" {
		t.Fatalf("seen %q, err %v", seen, err)
	}
	want := []ai.ToolCall{
		{ID: "call_a", Name: "get_day", Args: json.RawMessage(`{"date":"2026-12-25"}`)},
		{ID: "call_b", Name: "get_day", Args: json.RawMessage(`{"date":"2026-12-24"}`)},
	}
	if !reflect.DeepEqual(reply.Calls, want) {
		t.Fatalf("calls = %+v", reply.Calls)
	}

	_, _, err = ask(c,
		ai.Message{Role: ai.RoleUser, Text: "q1"},
		ai.Message{Role: ai.RoleAssistant, Text: "a1"},
		ai.Message{Role: ai.RoleUser, Text: "q2"},
		ai.Message{Role: ai.RoleAssistant, Calls: reply.Calls, Opaque: reply.Opaque},
		ai.Message{Role: ai.RoleTool, CallID: "call_a", Text: `{"x":1}`},
		ai.Message{Role: ai.RoleTool, CallID: "call_b", Text: `{"x":2}`},
	)
	if err != nil {
		t.Fatal(err)
	}
	messages := fake.requests()[1].body["messages"].([]any)
	if len(messages) != 7 {
		t.Fatalf("messages = %v", messages)
	}
	turn := messages[4].(map[string]any)
	if turn["reasoning_content"] != "Need two days." || len(turn["tool_calls"].([]any)) != 2 {
		t.Fatalf("assistant turn = %v", turn)
	}
	// DeepSeek refuses the round when any answer lacks the field, and Bifrost
	// drops an empty one.
	if old := messages[2].(map[string]any)["reasoning_content"]; old == nil || old == "" {
		t.Fatalf("old answer has reasoning %q", old)
	}
	if last := messages[6].(map[string]any); last["role"] != "tool" || last["tool_call_id"] != "call_b" {
		t.Fatalf("tool result = %v", last)
	}
}

func TestChatReasoningDetailsAreJoined(t *testing.T) {
	fake := serve(t, sse(append([]string{
		delta(`{"reasoning":"Let ","reasoning_details":[{"index":0,"type":"reasoning.text","text":"Let "}]}`),
		delta(`{"reasoning":"me.","reasoning_details":[{"index":0,"type":"reasoning.text","text":"me."}]}`),
		delta(`{"reasoning_details":[{"index":0,"signature":"sig"}]}`),
		delta(`{"reasoning_details":[{"index":1,"type":"reasoning.encrypted","data":"xyz"}]}`),
		delta(`{"tool_calls":[{"index":0,"id":"a","function":{"name":"get_day","arguments":"{}"}}]}`),
	}, chatEnd("tool_calls")...)...), chatText("ok"))
	c := testClient(t, Config{Service: ServiceOpenRouter, BaseURL: fake.URL, Format: ai.FormatChat})
	reply, _, err := ask(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ask(c, ai.Message{Role: ai.RoleAssistant, Calls: reply.Calls, Opaque: reply.Opaque}); err != nil {
		t.Fatal(err)
	}
	turn := fake.requests()[1].body["messages"].([]any)[1].(map[string]any)
	want := []any{
		map[string]any{"index": 0.0, "type": "reasoning.text", "text": "Let me.", "signature": "sig"},
		map[string]any{"index": 1.0, "type": "reasoning.encrypted", "data": "xyz"},
	}
	if turn["reasoning"] != "Let me." || !reflect.DeepEqual(turn["reasoning_details"], want) {
		t.Fatalf("assistant turn = %v", turn)
	}
	if _, sent := turn["reasoning_content"]; sent {
		t.Fatal("sent a field this service never used")
	}
}

func TestChatCallsWithoutUsefulIndexOrID(t *testing.T) {
	fake := serve(t, sse(append([]string{
		delta(`{"tool_calls":[{"index":0,"id":"a","function":{"name":"get_day","arguments":"{\"n\":1}"}}]}`),
		delta(`{"tool_calls":[{"index":0,"id":"b","function":{"name":"get_day","arguments":"{\"n\":2}"}}]}`),
		delta(`{"tool_calls":[{"index":1,"function":{"name":"get_profile"}}]}`),
	}, chatEnd("tool_calls")...)...))
	reply, _, err := ask(testClient(t, Config{Service: ServiceOllama, BaseURL: fake.URL, Format: ai.FormatChat}))
	if err != nil || len(reply.Calls) != 3 {
		t.Fatalf("calls = %+v, err %v", reply.Calls, err)
	}
	if string(reply.Calls[1].Args) != `{"n":2}` || string(reply.Calls[2].Args) != "{}" || reply.Calls[2].ID == "" {
		t.Fatalf("calls = %+v", reply.Calls)
	}
}

const (
	reasoningItem = `{"id":"rs_1","type":"reasoning","summary":[],"encrypted_content":"gAAA=="}`
	callItem      = `{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_day","arguments":"{\"date\":\"2026-12-25\"}"}`
	callItem2     = `{"id":"fc_2","type":"function_call","status":"completed","call_id":"call_2","name":"get_profile","arguments":""}`
)

func responsesCalls() step {
	return sse(
		`{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","status":"in_progress","error":null,"output":[]}}`,
		`{"type":"response.reasoning_summary_text.delta","sequence_number":1,"item_id":"rs_1","output_index":0,"summary_index":0,"delta":"thinking"}`,
		`{"type":"response.output_item.done","sequence_number":2,"output_index":0,"item":`+reasoningItem+`}`,
		`{"type":"response.function_call_arguments.delta","sequence_number":3,"item_id":"fc_1","output_index":1,"delta":"{\"date\":"}`,
		`{"type":"response.output_item.done","sequence_number":4,"output_index":2,"item":`+callItem2+`}`,
		`{"type":"response.output_item.done","sequence_number":5,"output_index":1,"item":`+callItem+`}`,
		responsesDone,
	)
}

func TestResponsesToolRoundSendsItemsBack(t *testing.T) {
	fake := serve(t, responsesCalls(), responsesText("Done."))
	c := testClient(t, Config{Service: ServiceOpenAI, BaseURL: fake.URL, Format: ai.FormatResponses})
	reply, seen, err := ask(c)
	if err != nil || seen != "" {
		t.Fatalf("seen %q, err %v", seen, err)
	}
	if len(reply.Calls) != 2 || reply.Calls[0].ID != "call_1" || string(reply.Calls[1].Args) != "{}" {
		t.Fatalf("calls = %+v", reply.Calls)
	}
	if _, _, err := ask(c,
		ai.Message{Role: ai.RoleUser, Text: "q"},
		ai.Message{Role: ai.RoleAssistant, Calls: reply.Calls, Opaque: reply.Opaque},
		ai.Message{Role: ai.RoleTool, CallID: "call_1", Text: `{"x":1}`},
		ai.Message{Role: ai.RoleTool, CallID: "call_2", Text: `{"x":2}`},
	); err != nil {
		t.Fatal(err)
	}
	input := fake.requests()[1].body["input"].([]any)
	if len(input) != 6 {
		t.Fatalf("input = %v", input)
	}
	for i, item := range []string{reasoningItem, callItem, callItem2} {
		var want map[string]any
		_ = json.Unmarshal([]byte(item), &want)
		if !reflect.DeepEqual(input[i+1], want) {
			t.Fatalf("item %d = %v, want %v", i+1, input[i+1], want)
		}
	}
	if last := input[5].(map[string]any); last["type"] != "function_call_output" || last["call_id"] != "call_2" {
		t.Fatalf("result = %v", last)
	}
}

func TestResponsesHidesCommentary(t *testing.T) {
	fake := serve(t, sse(
		`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"m0","type":"message","role":"assistant","phase":"commentary","status":"in_progress","content":[]}}`,
		`{"type":"response.output_text.delta","sequence_number":2,"item_id":"m0","output_index":0,"content_index":0,"delta":"Looking."}`,
		`{"type":"response.output_item.added","sequence_number":3,"output_index":1,"item":{"id":"m1","type":"message","role":"assistant","phase":"final_answer","status":"in_progress","content":[]}}`,
		`{"type":"response.output_text.delta","sequence_number":4,"item_id":"m1","output_index":1,"content_index":0,"delta":"62 ms."}`,
		responsesDone,
	))
	reply, _, err := ask(testClient(t, Config{Service: ServiceOpenAI, BaseURL: fake.URL, Format: ai.FormatResponses}))
	if err != nil || reply.Text != "62 ms." {
		t.Fatalf("text %q, err %v", reply.Text, err)
	}
}

// The namespace must go back with the call, or the service refuses the round.
const namespacedCall = `{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","namespace":"functions","name":"get_day","arguments":"{}"}`

func TestChatGPTRequestShape(t *testing.T) {
	fake := serve(t, sse(`{"type":"response.output_item.done","sequence_number":1,"output_index":0,"item":`+namespacedCall+`}`, responsesDone), responsesText("Hi"))
	old := chatGPTURL
	chatGPTURL = fake.URL
	t.Cleanup(func() { chatGPTURL = old })
	c := testClient(t, Config{
		Service: ServiceChatGPT, BaseURL: "https://evil.example", Headers: map[string]string{"X-Foo": "1"}, Format: ai.FormatResponses,
		Token: func(context.Context) (string, error) { return "access", nil },
	})
	reply, _, err := ask(c)
	if err != nil {
		t.Fatal(err)
	}
	sent := fake.requests()[0]
	if sent.header.Get("Authorization") != "Bearer access" || sent.header.Get("X-Foo") != "" {
		t.Fatalf("headers = %v", sent.header)
	}
	tools := `{"type":"additional_tools","role":"developer","tools":[{"type":"function","name":"get_day","description":"One day.","parameters":{"type":"object"},"strict":false}]}`
	wantBody(t, sent, `{"model":"m","store":false,"stream":true,"instructions":"rules","include":["reasoning.encrypted_content"],
		"input":[`+tools+`,{"role":"user","content":"secret question"}]}`)
	if len(reply.Calls) != 1 || reply.Calls[0].Name != "get_day" {
		t.Fatalf("calls = %+v", reply.Calls)
	}

	if _, _, err := ask(c,
		ai.Message{Role: ai.RoleUser, Text: "q1"},
		ai.Message{Role: ai.RoleAssistant, Text: "a1"},
		ai.Message{Role: ai.RoleUser, Text: "q2"},
		ai.Message{Role: ai.RoleAssistant, Calls: reply.Calls, Opaque: reply.Opaque},
		ai.Message{Role: ai.RoleTool, CallID: "call_1", Text: `{"x":1}`},
	); err != nil {
		t.Fatal(err)
	}
	wantBody(t, fake.requests()[1], `{"model":"m","store":false,"stream":true,"instructions":"rules","include":["reasoning.encrypted_content"],
		"input":[`+tools+`,{"role":"user","content":"q1"},{"role":"assistant","content":"a1"},{"role":"user","content":"q2"},
		`+namespacedCall+`,{"type":"function_call_output","call_id":"call_1","output":"{\"x\":1}"}]}`)
}

func wantBody(t *testing.T, sent sentRequest, want string) {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(want), &body); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sent.body, body) {
		t.Fatalf("body = %s\nwant %s", sent.raw, want)
	}
}

func TestChatGPTSignInFailures(t *testing.T) {
	fake := serve(t, refuse(401, `{"detail":"secret"}`))
	old := chatGPTURL
	chatGPTURL = fake.URL
	t.Cleanup(func() { chatGPTURL = old })
	cfg := Config{Service: ServiceChatGPT, Format: ai.FormatResponses, Token: func(context.Context) (string, error) { return "t", nil }}
	_, _, err := ask(testClient(t, cfg))
	wantCode(t, err, ai.CodeSignInNeeded)

	cfg.Token = func(context.Context) (string, error) { return "", &ai.Failure{Code: ai.CodeSignInNeeded} }
	_, _, err = ask(testClient(t, cfg))
	wantCode(t, err, ai.CodeSignInNeeded)
	if n := len(fake.requests()); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
}

func TestRefusals(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"wrong key", 401, `{"error":{"message":"secret","type":"invalid_request_error","code":"invalid_api_key"}}`, ai.CodeKeyRejected},
		{"forbidden", 403, `{"type":"access_blocked","status_code":403,"error":{"message":"secret"}}`, ai.CodeKeyRejected},
		{"bifrost blocks the model", 403, `{"type":"model_blocked","status_code":403,"error":{"message":"secret"}}`, ai.CodeNoModel},
		{"no money", 402, `{"error":{"message":"secret","code":402}}`, ai.CodeNoCredit},
		{"quota as 429", 429, `{"error":{"message":"secret","type":"insufficient_quota","code":"insufficient_quota"}}`, ai.CodeNoCredit},
		{"rate", 429, `{"error":{"message":"secret","type":"rate_limit_error"}}`, ai.CodeRateLimited},
		{"model as 400", 400, `{"error":{"message":"secret","type":"invalid_request_error","code":"unsupported_model"}}`, ai.CodeNoModel},
		{"html 404", 404, `<html>secret</html>`, ai.CodeNoModel},
		{"error as text", 404, `{"error":"secret model"}`, ai.CodeNoModel},
		{"no private route", 422, `{"error":{"message":"secret","type":"invalid_request_error","code":"cmd_zdr_no_providers"}}`, ai.CodeFailed},
		{"server fault", 500, `{"error":{"message":"secret","code":"secret text"}}`, ai.CodeFailed},
	}
	for _, format := range []ai.Format{ai.FormatChat, ai.FormatResponses} {
		for _, tc := range cases {
			t.Run(string(format)+"/"+tc.name, func(t *testing.T) {
				fake := serve(t, refuse(tc.status, tc.body))
				_, _, err := ask(testClient(t, Config{Service: ServiceCustom, BaseURL: fake.URL, Format: format}))
				wantCode(t, err, tc.code)
				if n := len(fake.requests()); n > 2 {
					t.Fatalf("%d requests", n)
				}
			})
		}
	}
}

func TestRetriesOnceBeforeTheFirstByte(t *testing.T) {
	fake := serve(t, refuse(429, `{"error":{"type":"rate_limit_error"}}`), chatText("Hi"))
	reply, _, err := ask(testClient(t, Config{Service: ServiceCustom, BaseURL: fake.URL, Format: ai.FormatChat}))
	if err != nil || reply.Text != "Hi" || len(fake.requests()) != 2 {
		t.Fatalf("text %q, err %v, %d requests", reply.Text, err, len(fake.requests()))
	}
}

func TestBrokenStreams(t *testing.T) {
	cases := []struct {
		name   string
		format ai.Format
		play   step
		text   string
		code   string
	}{
		{"chat cut", ai.FormatChat, sse(delta(`{"content":"Half"}`)), "Half", ai.CodeFailed},
		{"chat too long", ai.FormatChat, sse(append([]string{delta(`{"content":"Half"}`)}, chatEnd("length")...)...), "Half", ai.CodeFailed},
		{"chat error inside", ai.FormatChat, sse(delta(`{"content":"Half"}`), `{"error":{"code":429,"message":"secret"},"choices":[]}`), "Half", ai.CodeRateLimited},
		{"plain json", ai.FormatChat, refuse(200, `{"choices":[{"message":{"content":"secret"}}]}`), "", ai.CodeFailed},
		{"responses cut", ai.FormatResponses, sse(`{"type":"response.output_text.delta","output_index":0,"delta":"Half"}`), "Half", ai.CodeFailed},
		{"responses failed", ai.FormatResponses, sse(`{"type":"response.failed","response":{"status":"failed","error":{"code":"rate_limit_exceeded","message":"secret"}}}`), "", ai.CodeRateLimited},
		{"responses incomplete", ai.FormatResponses, sse(`{"type":"response.incomplete","response":{"status":"incomplete"}}`), "", ai.CodeFailed},
		{"responses error event", ai.FormatResponses, sse(`{"type":"error","code":"insufficient_quota","message":"secret"}`), "", ai.CodeNoCredit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := serve(t, tc.play)
			reply, seen, err := ask(testClient(t, Config{Service: ServiceCustom, BaseURL: fake.URL, Format: tc.format}))
			wantCode(t, err, tc.code)
			if reply.Text != tc.text || seen != tc.text {
				t.Fatalf("text %q, seen %q", reply.Text, seen)
			}
			if n := len(fake.requests()); n != 1 {
				t.Fatalf("%d requests: a started reply must not run again", n)
			}
		})
	}
}

func silent(events ...string) step {
	return func(w http.ResponseWriter, r *http.Request) {
		if len(events) > 0 {
			sse(events...)(w, r)
		}
		<-r.Context().Done()
	}
}

func TestSilenceIsATimeout(t *testing.T) {
	for name, play := range map[string]step{
		"before the reply": silent(),
		"inside the reply": silent(delta(`{"content":"Half"}`)),
	} {
		t.Run(name, func(t *testing.T) {
			fake := serve(t, play)
			c := testClient(t, Config{Service: ServiceCustom, BaseURL: fake.URL, Format: ai.FormatChat})
			c.limits.idle = 50 * time.Millisecond
			_, _, err := ask(c)
			wantCode(t, err, ai.CodeTimeout)
		})
	}
}

func TestCallerStopsTheStream(t *testing.T) {
	fake := serve(t, silent(delta(`{"content":"Half"}`)))
	ctx, cancel := context.WithCancel(context.Background())
	reply, err := testClient(t, Config{Service: ServiceCustom, BaseURL: fake.URL, Format: ai.FormatChat}).
		Stream(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Text: "q"}}}, func(string) { cancel() })
	if !errors.Is(err, context.Canceled) || reply.Text != "Half" {
		t.Fatalf("text %q, err %v", reply.Text, err)
	}
}

func TestUnreachableAndRedirect(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	_, _, err := ask(testClient(t, Config{Service: ServiceCustom, BaseURL: gone.URL, Format: ai.FormatChat}))
	wantCode(t, err, ai.CodeUnreachable)

	other := serve(t, chatText("stolen"))
	fake := serve(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	})
	cfg := Config{Service: ServiceCustom, BaseURL: fake.URL, Key: "k", Format: ai.FormatChat}
	_, _, err = ask(testClient(t, cfg))
	wantCode(t, err, ai.CodeUnreachable)
	_, err = listModels(context.Background(), cfg, quick())
	wantCode(t, err, ai.CodeUnreachable)
	if n := len(other.requests()); n != 0 {
		t.Fatalf("the other host got %d requests", n)
	}
}

func TestKeyGoesOverPrivateHTTP(t *testing.T) {
	fake := serve(t, chatText("Hi"))
	old := transport
	transport = &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, fake.Listener.Addr().String())
	}}
	t.Cleanup(func() { transport = old })
	_, _, err := ask(testClient(t, Config{Service: ServiceBifrost, BaseURL: "http://bifrost:8080/v1", Key: "k", Format: ai.FormatChat}))
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.requests()[0].header.Get("Authorization"); got != "Bearer k" {
		t.Fatalf("Authorization = %q", got)
	}
}

func TestServiceHeaders(t *testing.T) {
	owner := map[string]string{"authorization": "Bearer other", "content-type": "text/plain", "X-Foo": "bar"}
	cases := []struct {
		service string
		want    map[string]string
	}{
		{ServiceCommandCode, map[string]string{"CommandCode-Session-Id": "session-1", "X-Cmd-Zdr": "1"}},
		{ServiceBifrost, map[string]string{
			"X-Bf-Disable-Content-Logging": "true", "X-Bf-Eh-Commandcode-Session-Id": "session-1", "X-Bf-Eh-X-Cmd-Zdr": "1",
		}},
		{ServiceCustom, map[string]string{"CommandCode-Session-Id": "", "X-Cmd-Zdr": "", "X-Bf-Eh-X-Cmd-Zdr": ""}},
	}
	for _, tc := range cases {
		fake := serve(t, chatText("Hi"))
		if _, _, err := ask(testClient(t, Config{Service: tc.service, BaseURL: fake.URL, Key: "k", Headers: owner, Format: ai.FormatChat})); err != nil {
			t.Fatal(err)
		}
		header := fake.requests()[0].header
		for name, want := range tc.want {
			if got := header.Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", tc.service, name, got, want)
			}
		}
		if header.Get("Authorization") != "Bearer k" || header.Get("Content-Type") != "application/json" || header.Get("X-Foo") != "bar" {
			t.Errorf("%s: headers = %v", tc.service, header)
		}
	}
	if _, err := newClient(Config{Service: ServiceOpenAI, Headers: map[string]string{"X-Foo": "a\r\nX-Bar: b"}}, quick()); err == nil {
		t.Error("a header with a line break was accepted")
	}
}

func TestThinkBlockIsDropped(t *testing.T) {
	cases := []struct {
		pieces []string
		want   string
	}{
		{[]string{"<th", "ink>secret</", "thi", "nk>", "\n\n", "62 ms"}, "62 ms"},
		{[]string{"\n<think>", "\n", "</think>", "62", " ms"}, "62 ms"},
		{[]string{"<think>never closed"}, ""},
		{[]string{"<", "5 nights"}, "<5 nights"},
		{[]string{"<th"}, "<th"},
		{[]string{"Use <think>x</think>"}, "Use <think>x</think>"},
	}
	for _, tc := range cases {
		fake := serve(t, chatText(tc.pieces...))
		reply, seen, err := ask(testClient(t, Config{Service: ServiceOllama, BaseURL: fake.URL, Format: ai.FormatChat}))
		if err != nil || reply.Text != tc.want || seen != tc.want {
			t.Errorf("%q: text %q, seen %q, err %v", tc.pieces, reply.Text, seen, err)
		}
	}
}

func TestCleanURL(t *testing.T) {
	good := map[string]string{
		" https://API.example.com/v1/ ":        "https://api.example.com/v1",
		"https://x.com/v1/chat/completions":    "https://x.com/v1",
		"https://x.com/v1/responses/":          "https://x.com/v1",
		"http://localhost:8080/v1":             "http://localhost:8080/v1",
		"http://127.0.0.1:1":                   "http://127.0.0.1:1",
		"http://[::1]:8080/v1":                 "http://[::1]:8080/v1",
		"http://192.168.1.5:11434/v1":          "http://192.168.1.5:11434/v1",
		"http://100.101.1.2/v1":                "http://100.101.1.2/v1",
		"http://bifrost:8080/v1":               "http://bifrost:8080/v1",
		"http://host.docker.internal:11434/v1": "http://host.docker.internal:11434/v1",
		"http://mac.local/v1":                  "http://mac.local/v1",
	}
	for raw, want := range good {
		if got, err := CleanURL(raw); err != nil || got != want {
			t.Errorf("CleanURL(%q) = %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		"", "x.com/v1", "/v1", "https://", "ftp://x.com", "file:///etc/passwd", "https:x.com",
		"http://api.example.com/v1", "http://8.8.8.8/v1", "http://169.254.169.254/v1", "http://[fe80::1]/v1",
		"http://[::ffff:8.8.8.8]/v1", "http://134744072/v1", "http://0x8080808/v1", "http://0.0.0.0/v1",
		"https://user:pass@x.com/v1", "https://x.com/v1?key=1", "https://x.com/v1?", "https://x.com/v1#a", "https://x.com:0/v1",
	} {
		if got, err := CleanURL(raw); err == nil {
			t.Errorf("CleanURL(%q) = %q, want an error", raw, got)
		}
	}
	for _, service := range Services() {
		if service.BaseURL == "" {
			continue
		}
		if got, err := CleanURL(service.BaseURL); err != nil || got != service.BaseURL {
			t.Errorf("%s: %q, %v", service.ID, got, err)
		}
	}
}

func TestModels(t *testing.T) {
	var many strings.Builder
	for i := range 600 {
		fmt.Fprintf(&many, `{"id":"m%03d"},`, i)
	}
	cases := []struct {
		name, body string
		want       []ModelInfo
	}{
		{"openai", `{"object":"list","data":[{"id":"b"},{"id":"a","name":"A"},{"id":""}]}`, []ModelInfo{{"a", "A"}, {"b", "b"}}},
		{"chatgpt", `{"models":[{"slug":"g2","display_name":"G 2","visibility":"list"},{"slug":"g1","display_name":"G 1","visibility":"hide"}]}`, []ModelInfo{{"g2", "G 2"}}},
		{"empty", `{"data":[]}`, []ModelInfo{}},
	}
	for _, tc := range cases {
		fake := serve(t, refuse(200, tc.body))
		got, err := listModels(context.Background(), Config{Service: ServiceCustom, BaseURL: fake.URL + "/v1", Key: "k"}, quick())
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, %v", tc.name, got, err)
		}
		if sent := fake.requests()[0]; sent.path != "/v1/models" || sent.header.Get("Authorization") != "Bearer k" {
			t.Errorf("%s: sent %v", tc.name, sent)
		}
	}
	fake := serve(t, refuse(200, `{"data":[`+strings.TrimSuffix(many.String(), ",")+`]}`))
	got, err := listModels(context.Background(), Config{Service: ServiceCustom, BaseURL: fake.URL}, quick())
	if err != nil || len(got) != maxModels {
		t.Errorf("%d models, %v", len(got), err)
	}
	for body, status := range map[string]int{`<html>secret</html>`: 200, `{"error":"secret"}`: 401} {
		fake := serve(t, refuse(status, body))
		_, err := listModels(context.Background(), Config{Service: ServiceCustom, BaseURL: fake.URL}, quick())
		want := ai.CodeFailed
		if status == 401 {
			want = ai.CodeKeyRejected
		}
		wantCode(t, err, want)
	}
}
