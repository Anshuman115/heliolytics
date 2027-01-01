// Command ai-eval asks a real model questions about made-up data and checks the
// answers. Run it by hand after a change of the prompt, a tool or the model.
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/ai/provider"
	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	exitOK      = 0
	exitFailed  = 1
	exitInvalid = 2

	questionLimit = 5 * time.Minute
)

const usage = `usage: ai-eval --service bifrost --url https://host/v1 --model NAME [--format chat] [--run TEXT]

Asks a model about made-up data and checks each answer for the numbers and
phrases it must and must not hold. Every run costs money.

HELIOLYTICS_AI_KEY holds the key. HELIOLYTICS_AI_SERVICE, HELIOLYTICS_AI_URL and
HELIOLYTICS_AI_MODEL replace the flags. Without --format the connection test
picks one. --run keeps the questions whose name holds TEXT.

Exits 0 when every answer passes, 1 when one fails and 2 when it cannot run.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, env func(string) string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("ai-eval", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	service := flags.String("service", env("HELIOLYTICS_AI_SERVICE"), "")
	url := flags.String("url", env("HELIOLYTICS_AI_URL"), "")
	name := flags.String("model", env("HELIOLYTICS_AI_MODEL"), "")
	format := flags.String("format", "", "")
	only := flags.String("run", "", "")
	if err := flags.Parse(args); err != nil {
		return exitInvalid
	}
	if *service == "" || *name == "" || flags.NArg() > 0 {
		flags.Usage()
		return exitInvalid
	}

	cfg := provider.Config{
		Service: *service, BaseURL: *url, Model: *name, Format: ai.Format(*format), Key: env("HELIOLYTICS_AI_KEY"),
	}
	if cfg.Format == "" {
		checks := provider.Check(ctx, cfg)
		if !checks.OK() {
			fmt.Fprintf(stderr, "ai-eval: connection test failed: %s\n", checks.Code)
			return exitInvalid
		}
		cfg.Format = checks.Format
	}
	model, err := provider.New(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "ai-eval: %v\n", err)
		return exitInvalid
	}

	chosen := choose(*only)
	if len(chosen) == 0 {
		fmt.Fprintf(stderr, "ai-eval: no question named %q\n", *only)
		return exitInvalid
	}
	fmt.Fprintf(stdout, "%s, %s format, %d questions\n", model.Name(), cfg.Format, len(chosen))
	if failed := evaluate(ctx, model, chosen, stdout); failed > 0 {
		return exitFailed
	}
	return exitOK
}

// choose keeps the questions whose name holds only, after the earlier turns of
// their chat.
func choose(only string) []question {
	var chosen []question
	first, next := 0, 0
	for i, q := range questions {
		if !q.connected {
			first = i
		}
		if strings.Contains(q.name, only) {
			chosen = append(chosen, questions[max(first, next):i+1]...)
			next = i + 1
		}
	}
	return chosen
}

// latestDay is the last day a tool call reads, or "".
func latestDay(tool string, args json.RawMessage) string {
	var asked struct{ Date, To, CompareTo string }
	_ = json.Unmarshal(args, &asked) // the tool itself reports wrong arguments
	day := max(asked.Date, asked.To, asked.CompareTo)
	if day == "" && slices.Contains([]string{"get_day", "get_night", "get_temperature"}, tool) {
		return madeUpToday
	}
	return day
}

// evaluate asks every question, a connected one in the chat so far, and returns
// how many answers failed.
func evaluate(ctx context.Context, model ai.Model, questions []question, out io.Writer) int {
	failed := 0
	var usage ai.Usage
	today, err := health.ParseDay(madeUpToday)
	if err != nil {
		panic(err)
	}
	var chat []ai.Message
	for _, q := range questions {
		if q.connected {
			q.history = chat
		}
		lookups, latest := 0, ""
		tools := madeUpTools()
		for i := range tools {
			name, run := tools[i].Name, tools[i].Run
			tools[i].Run = func(ctx context.Context, args json.RawMessage) (ai.Output, error) {
				lookups++
				latest = max(latest, latestDay(name, args))
				return run(ctx, args)
			}
		}
		limited, stop := context.WithTimeout(ctx, questionLimit)
		started := time.Now()
		answer, err := ai.Ask(limited, model, ai.Question{
			System: ai.SystemPrompt(today), History: q.history, Text: q.text, Tools: tools, SessionID: rand.Text(),
		}, ai.Events{})
		stop()
		usage.InputTokens += answer.Usage.InputTokens
		usage.OutputTokens += answer.Usage.OutputTokens

		chat = q.history
		if answer.Text != "" {
			chat = append(slices.Clip(chat), ai.Message{Role: ai.RoleUser, Text: q.text},
				ai.Message{Role: ai.RoleAssistant, Text: answer.Text})
		}

		problems := q.problems(answer.Text, lookups)
		if q.until != "" && latest > q.until {
			problems = append(problems, "looked past "+q.until+": "+latest)
		}
		if err != nil {
			problems = append(problems, "error: "+err.Error())
		}
		verdict := "PASS"
		if len(problems) > 0 {
			verdict = "FAIL"
			failed++
		}
		fmt.Fprintf(out, "\n%s  %s  (%d lookups, %.1f s)\n  Q: %s\n  A: %s\n",
			verdict, q.name, lookups, time.Since(started).Seconds(), q.text,
			cmp.Or(strings.ReplaceAll(strings.TrimSpace(answer.Text), "\n", "\n     "), "(nothing)"))
		for _, problem := range problems {
			fmt.Fprintf(out, "  - %s\n", problem)
		}
		if ctx.Err() != nil {
			fmt.Fprintln(out, "\nstopped")
			return max(failed, 1)
		}
	}
	fmt.Fprintf(out, "\n%d of %d passed, %d tokens in, %d out\n",
		len(questions)-failed, len(questions), usage.InputTokens, usage.OutputTokens)
	return failed
}
