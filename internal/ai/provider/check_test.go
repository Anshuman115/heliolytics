package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

var numberResult = regexp.MustCompile(`number\\":(\d+)`)

// worksOn plays a model that calls the test tool and repeats its number, on one
// route. Any other route is missing.
func worksOn(route string) step {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != route {
			refuse(404, `{"error":"no route"}`)(w, r)
			return
		}
		number := numberResult.FindStringSubmatch(r.Header.Get("test-body"))
		chat := route == "/chat/completions"
		switch {
		case number == nil && chat:
			sse(append([]string{delta(`{"tool_calls":[{"index":0,"id":"a","function":{"name":"read_test_number","arguments":"{}"}}]}`)}, chatEnd("tool_calls")...)...)(w, r)
		case number == nil:
			sse(`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"f","call_id":"a","name":"read_test_number","arguments":"{}"}}`, responsesDone)(w, r)
		case chat:
			chatText("It is ", number[1][:2]+","+number[1][2:])(w, r)
		default:
			responsesText(number[1])(w, r)
		}
	}
}

func checkService(t *testing.T, service, model string, play step) (Checks, *fakeService) {
	t.Helper()
	fake := &fakeService{}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&raw)
		r.Header.Set("test-body", string(raw))
		fake.mu.Lock()
		fake.sent = append(fake.sent, sentRequest{path: r.URL.Path, header: r.Header.Clone(), raw: string(raw)})
		fake.mu.Unlock()
		play(w, r)
	}))
	t.Cleanup(fake.Close)
	return check(context.Background(), Config{Service: service, BaseURL: fake.URL, Model: model, Key: "k"}, quick()), fake
}

func TestCheckPicksTheFormatThatWorks(t *testing.T) {
	cases := []struct {
		service, model, route string
		format                ai.Format
		requests              int
	}{
		{ServiceOpenAI, "m", "/responses", ai.FormatResponses, 2},
		{ServiceOpenAI, "m", "/chat/completions", ai.FormatChat, 4},
		{ServiceOllama, "m", "/chat/completions", ai.FormatChat, 2},
		{ServiceCustom, "m", "/responses", ai.FormatResponses, 4},
		{ServiceBifrost, "deepseek/deepseek-v4.1-flash", "/chat/completions", ai.FormatChat, 2},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.service, tc.route), func(t *testing.T) {
			got, fake := checkService(t, tc.service, tc.model, worksOn(tc.route))
			if !got.OK() || got.Format != tc.format || got.Code != "" {
				t.Fatalf("checks = %+v", got)
			}
			if n := len(fake.requests()); n != tc.requests {
				t.Fatalf("%d requests, want %d", n, tc.requests)
			}
		})
	}
}

func TestCheckFailures(t *testing.T) {
	noTools := func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("test-body"), `"tools"`) {
			refuse(400, `{"error":"m does not support tools"}`)(w, r)
			return
		}
		chatText("ready")(w, r)
	}
	wrongNumber := func(w http.ResponseWriter, r *http.Request) {
		if numberResult.MatchString(r.Header.Get("test-body")) {
			chatText("It is 7")(w, r)
			return
		}
		worksOn("/chat/completions")(w, r)
	}
	refusesResult := func(w http.ResponseWriter, r *http.Request) {
		if numberResult.MatchString(r.Header.Get("test-body")) {
			refuse(400, `{"error":{"code":"invalid_request_error"}}`)(w, r)
			return
		}
		worksOn("/chat/completions")(w, r)
	}
	only := func(route string, answer step) step {
		return func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, route) {
				answer(w, r)
				return
			}
			refuse(404, `page not found`)(w, r)
		}
	}
	cases := []struct {
		name string
		play step
		want Checks
	}{
		{"wrong key", refuse(401, `{}`), Checks{Code: ai.CodeKeyRejected}},
		{"wrong key, chat only", only("/chat/completions", refuse(401, `{}`)), Checks{Code: ai.CodeKeyRejected}},
		{"wrong key, responses only", only("/responses", refuse(401, `{}`)), Checks{Code: ai.CodeKeyRejected}},
		{"no credit, responses only", only("/responses", refuse(402, `{}`)), Checks{Connected: true, Code: ai.CodeNoCredit}},
		{"no model", refuse(404, `{"error":{"code":"model_not_found"}}`), Checks{Connected: true, Code: ai.CodeNoModel}},
		{"no route", refuse(404, `page not found`), Checks{Connected: true, Code: ai.CodeNoModel}},
		{"no credit", refuse(402, `{}`), Checks{Connected: true, Code: ai.CodeNoCredit}},
		{"no tools", noTools, Checks{Connected: true, Model: true, Streams: true, Code: ai.CodeNoTools}},
		{"talks instead", chatText("48213"), Checks{Connected: true, Model: true, Streams: true, Code: ai.CodeNoTools}},
		{"wrong number", wrongNumber, Checks{Connected: true, Model: true, Streams: true, Code: ai.CodeNoTools}},
		{"refuses the result", refusesResult, Checks{Connected: true, Model: true, Streams: true, Code: ai.CodeNoTools}},
		{"does not stream", refuse(200, `{"choices":[]}`), Checks{Connected: true, Model: true, Code: ai.CodeFailed}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := checkService(t, ServiceCustom, "m", tc.play)
			got.Millis, got.Format = 0, ""
			if got != tc.want {
				t.Fatalf("checks = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestCheckEndsInTime(t *testing.T) {
	fake := serve(t, silent())
	limits := quick()
	limits.check = 50 * time.Millisecond
	got := check(context.Background(), Config{Service: ServiceCustom, BaseURL: fake.URL, Model: "m"}, limits)
	if got.Connected || got.Code != ai.CodeTimeout {
		t.Fatalf("checks = %+v", got)
	}
}
