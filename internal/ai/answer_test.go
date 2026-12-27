package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type fakeModel struct {
	turns []func(emit func(string)) (Reply, error)
	sent  []Request
}

func (f *fakeModel) Name() string { return "fake" }

func (f *fakeModel) Stream(_ context.Context, req Request, emit func(string)) (Reply, error) {
	turn := f.turns[min(len(f.sent), len(f.turns)-1)]
	f.sent = append(f.sent, req)
	reply, err := turn(emit)
	reply.Usage = Usage{InputTokens: 10, OutputTokens: 1}
	return reply, err
}

func says(text string, calls ...ToolCall) func(func(string)) (Reply, error) {
	return func(emit func(string)) (Reply, error) {
		if text != "" {
			emit(text)
		}
		return Reply{Text: text, Calls: calls, Opaque: json.RawMessage(`"kept"`)}, nil
	}
}

func call(id, name, args string) ToolCall {
	return ToolCall{ID: id, Name: name, Args: json.RawMessage(args)}
}

func testTools() []Tool {
	tool := func(name string, run func(json.RawMessage) (Output, error)) Tool {
		return Tool{ToolSpec: ToolSpec{Name: name}, Run: func(_ context.Context, args json.RawMessage) (Output, error) { return run(args) }}
	}
	return []Tool{
		tool("day", func(args json.RawMessage) (Output, error) {
			var in struct{ Date string }
			if err := json.Unmarshal(args, &in); err != nil {
				return Output{}, err
			}
			return Output{Value: map[string]int{"hrv": 62}, Source: &Source{Kind: SourceDay, From: in.Date}}, nil
		}),
		tool("picky", func(json.RawMessage) (Output, error) {
			return Output{Source: &Source{Kind: SourceProfile}}, &InputError{Reason: "date must be YYYY-MM-DD"}
		}),
		tool("broken", func(json.RawMessage) (Output, error) { return Output{}, errors.New("secret database text") }),
	}
}

func TestAskRunsToolsAndDropsTextBeforeThem(t *testing.T) {
	model := &fakeModel{turns: []func(func(string)) (Reply, error){
		says("Let me look.",
			call("1", "day", `{"date":"2026-12-26"}`), call("2", "day", `{"date":"2026-12-25"}`), call("3", "day", `{"date":"2026-12-26"}`),
			call("4", "picky", `{}`), call("5", "broken", `{}`), call("6", "nothing", `{}`), call("7", "day", `{"date":`)),
		says("HRV was 62 ms."),
	}}
	shown, using := "", 0
	answer, err := Ask(context.Background(), model, Question{
		System: "rules", Text: "q2", Tools: testTools(), SessionID: "s",
		History: []Message{{Role: RoleUser, Text: "q1"}, {Role: RoleAssistant, Text: "a1"}},
	}, Events{
		Text:  func(piece string) { shown += piece },
		Reset: func() { shown = "" },
		Using: func(Source) { using++ },
	})
	if err != nil || answer.Text != "HRV was 62 ms." || shown != answer.Text {
		t.Fatalf("answer %+v, shown %q, err %v", answer, shown, err)
	}
	want := []Source{{Kind: SourceDay, From: "2026-12-26"}, {Kind: SourceDay, From: "2026-12-25"}}
	if !reflect.DeepEqual(answer.Sources, want) || using != 2 {
		t.Fatalf("sources = %+v, using %d", answer.Sources, using)
	}
	if answer.Usage != (Usage{InputTokens: 20, OutputTokens: 2}) {
		t.Fatalf("usage = %+v", answer.Usage)
	}

	second := model.sent[1].Messages
	if len(second) != 11 || second[2].Text != "q2" || string(second[3].Opaque) != `"kept"` || len(second[3].Calls) != 7 {
		t.Fatalf("messages = %+v", second)
	}
	results := []string{`{"hrv":62}`, `{"hrv":62}`, `{"hrv":62}`, "YYYY-MM-DD", "data not available", "no tool", "not valid JSON"}
	for i, want := range results {
		got := second[4+i]
		if got.Role != RoleTool || got.CallID != second[3].Calls[i].ID || !strings.Contains(got.Text, want) || strings.Contains(got.Text, "secret") {
			t.Errorf("result %d = %+v, want %q", i, got, want)
		}
	}
}

func TestAskStopsAfterSixRounds(t *testing.T) {
	rounds := make([]func(func(string)) (Reply, error), 0, 7)
	for range maxRounds {
		rounds = append(rounds, says("", call("1", "day", `{"date":"2026-12-26"}`)))
	}
	model := &fakeModel{turns: append(rounds, says("This is what I have.", call("1", "day", `{}`)))}
	answer, err := Ask(context.Background(), model, Question{Text: "q", Tools: testTools()}, Events{})
	if err != nil || answer.Text != "This is what I have." {
		t.Fatalf("answer %+v, err %v", answer, err)
	}
	if len(model.sent) != 7 || len(model.sent[5].Tools) == 0 || len(model.sent[6].Tools) != 0 {
		t.Fatalf("%d turns", len(model.sent))
	}
}

func TestAskFailures(t *testing.T) {
	var failure *Failure
	_, err := Ask(context.Background(), &fakeModel{turns: []func(func(string)) (Reply, error){says(" \n")}}, Question{Text: "q"}, Events{})
	if !errors.As(err, &failure) || failure.Code != CodeFailed {
		t.Fatalf("empty answer: err %v", err)
	}

	cut := func(emit func(string)) (Reply, error) {
		emit("Half")
		return Reply{Text: "Half"}, &Failure{Code: CodeTimeout}
	}
	model := &fakeModel{turns: []func(func(string)) (Reply, error){says("", call("1", "day", `{"date":"2026-12-26"}`)), cut}}
	answer, err := Ask(context.Background(), model, Question{Text: "q", Tools: testTools()}, Events{})
	if !errors.As(err, &failure) || failure.Code != CodeTimeout || answer.Text != "Half" || len(answer.Sources) != 1 {
		t.Fatalf("answer %+v, err %v", answer, err)
	}
}

func TestAskLogsNoTextOfAToolFault(t *testing.T) {
	var logs strings.Builder
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	model := &fakeModel{turns: []func(func(string)) (Reply, error){says("", call("1", "broken", `{}`)), says("Sorry.")}}
	if _, err := Ask(context.Background(), model, Question{Text: "q", Tools: testTools()}, Events{}); err != nil {
		t.Fatal(err)
	}
	if got := logs.String(); !strings.Contains(got, "tool=broken error=*errors.errorString") || strings.Contains(got, "secret") {
		t.Fatalf("log = %q", got)
	}
}

func TestErrorKindKeepsTheDatabaseCode(t *testing.T) {
	err := fmt.Errorf("day: %w", &pgconn.PgError{Code: "22P02", Message: `invalid input "late dinner"`})
	if got := ErrorKind(err); got != "SQLSTATE:22P02" {
		t.Fatalf("kind = %q", got)
	}
}

func TestAskStopsWhenCancelledInATool(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	tools := testTools()
	stop := Tool{ToolSpec: ToolSpec{Name: "stop"}, Run: func(ctx context.Context, _ json.RawMessage) (Output, error) {
		cancel()
		return Output{}, ctx.Err()
	}}
	model := &fakeModel{turns: []func(func(string)) (Reply, error){says("", call("1", "day", `{"date":"2026-12-26"}`), call("2", "stop", `{}`), call("3", "day", `{"date":"2026-12-25"}`))}}
	answer, err := Ask(ctx, model, Question{Text: "q", Tools: append(tools, stop)}, Events{})
	if !errors.Is(err, context.Canceled) || len(answer.Sources) != 1 || len(model.sent) != 1 {
		t.Fatalf("answer %+v, err %v, %d turns", answer, err, len(model.sent))
	}
}

func TestSystemPrompt(t *testing.T) {
	// 20:00 UTC is already the next day in India.
	prompt := SystemPrompt(time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC))
	if !strings.Contains(prompt, "Saturday, 26 December 2026 (2026-12-26)") {
		t.Error("prompt has the wrong day")
	}
	if words := len(strings.Fields(prompt)); words >= 500 {
		t.Errorf("prompt has %d words", words)
	}
}
