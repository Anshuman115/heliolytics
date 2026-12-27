// Package briefs writes the short morning note and the weekly review with the
// owner's model. It decides when one is due, checks the text and saves it.
package briefs

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	KindMorning = "morning"
	KindWeek    = "week"

	// MinWeekDays is the fewest recorded days a week is reviewed or compared from.
	MinWeekDays = 4

	weekDays      = 7
	weekShownDays = 2
	scoreWait     = 2 * time.Hour
	maxAttempts   = 3
	textsPerTry   = 2
	retryAfter    = 10 * time.Minute
	modelTimeout  = 2 * time.Minute
)

type Store interface {
	BriefsWanted(ctx context.Context) (bool, error)
	GetBrief(ctx context.Context, kind string, day time.Time) (*store.Brief, error)
	PutBrief(ctx context.Context, brief store.Brief) error
}

// Writer writes briefs one at a time in Run.
type Writer struct {
	st     Store
	source ai.ModelSource
	facts  Facts
	now    func() time.Time

	kick    chan struct{}
	writing atomic.Bool
	// retryAt is the Unix time in nanoseconds before which a failed service is
	// left alone.
	retryAt atomic.Int64
}

func New(st Store, source ai.ModelSource, facts Facts, now func() time.Time) *Writer {
	return &Writer{st: st, source: source, facts: facts, now: now, kick: make(chan struct{}, 1)}
}

// Kick asks for a look at what is due. It never blocks, and kicks during a run
// become one more run.
func (w *Writer) Kick() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Resume ends the wait after a service failure and asks for a look. It is for
// when the service is known to work again.
func (w *Writer) Resume() {
	w.retryAt.Store(0)
	w.Kick()
}

// Run writes what is due after each kick until ctx ends.
func (w *Writer) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.kick:
			w.runOnce(ctx)
		}
	}
}

// runOnce keeps a panic from ending the server. Its value can hold health data,
// so only the stack is logged.
func (w *Writer) runOnce(ctx context.Context) {
	defer func() {
		if recover() != nil {
			w.retryAt.Store(w.now().Add(retryAfter).UnixNano())
			log.Printf("panic in briefs\n%s", debug.Stack())
		}
	}()
	if err := w.writeDue(ctx); err != nil && ctx.Err() == nil {
		log.Printf("briefs error=%s", ai.ErrorKind(err))
	}
}

// Text is one saved brief.
type Text struct {
	Text      string
	WrittenAt time.Time
}

// Day is what a day shows. WeekStart belongs to Week.
type Day struct {
	Morning   *Text
	Week      *Text
	WeekStart time.Time
	Writing   bool
}

// Day returns the briefs of date. A brief of today that is missing and due is
// started.
func (w *Writer) Day(ctx context.Context, date time.Time) (Day, error) {
	var out Day
	// Read first, so a text saved during this call is not missed.
	writing := w.writing.Load()
	if _, err := w.model(ctx); isOff(err) {
		return out, nil
	} else if err != nil && !isFailure(err) {
		return out, err
	}
	morning, err := w.st.GetBrief(ctx, KindMorning, date)
	if err != nil {
		return out, err
	}
	out.Morning = textOf(morning)
	weekStart, shown, err := w.endedWeek(ctx, date)
	if err != nil {
		return out, err
	}
	if shown {
		week, err := w.st.GetBrief(ctx, KindWeek, weekStart)
		if err != nil {
			return out, err
		}
		out.Week, out.WeekStart = textOf(week), weekStart
	}

	today := health.DayOf(w.now())
	if !date.Equal(today) {
		return out, nil
	}
	if writing {
		out.Writing = true
		return out, nil
	}
	if w.backingOff() {
		return out, nil
	}
	var due *task
	if out.Morning == nil {
		if due, err = w.morningTask(ctx, today); err != nil {
			return out, err
		}
	}
	if due == nil && shown && out.Week == nil {
		if due, err = w.weekTask(ctx, today); err != nil {
			return out, err
		}
	}
	if due != nil {
		w.Kick()
		out.Writing = true
	}
	return out, nil
}

func textOf(brief *store.Brief) *Text {
	if brief == nil || brief.Text == nil {
		return nil
	}
	return &Text{Text: *brief.Text, WrittenAt: brief.WrittenAt}
}

func isOff(err error) bool { return errors.Is(err, ai.ErrOff) || errors.Is(err, ai.ErrNotSetUp) }

func isFailure(err error) bool {
	var failure *ai.Failure
	return errors.As(err, &failure)
}

func (w *Writer) model(ctx context.Context) (ai.Model, error) {
	wanted, err := w.st.BriefsWanted(ctx)
	if err != nil {
		return nil, err
	}
	if !wanted {
		return nil, ai.ErrOff
	}
	return w.source.Current(ctx)
}

func (w *Writer) backingOff() bool { return w.now().UnixNano() < w.retryAt.Load() }

// endedWeek returns the week before the one that holds date, and whether date
// is one of the days it is shown on.
func (w *Writer) endedWeek(ctx context.Context, date time.Time) (time.Time, bool, error) {
	start, err := w.facts.WeekStart(ctx, date)
	if err != nil {
		return time.Time{}, false, err
	}
	shown := date.Before(start.AddDate(0, 0, weekShownDays))
	return start.AddDate(0, 0, -weekDays), shown, nil
}

// task is one brief to write now.
type task struct {
	kind     string
	day      time.Time
	prompt   string
	words    int
	input    []byte
	hash     []byte
	attempts int
}

func (w *Writer) morningTask(ctx context.Context, today time.Time) (*task, error) {
	morning, err := w.facts.Morning(ctx, today)
	if err != nil || morning.SleepEnd == nil {
		return nil, err
	}
	if !morning.Scored && w.now().Before(morning.SleepEnd.Add(scoreWait)) {
		return nil, nil
	}
	return w.dueTask(ctx, task{kind: KindMorning, day: today, prompt: morningPrompt, words: morningWords}, morning.Input)
}

func (w *Writer) weekTask(ctx context.Context, today time.Time) (*task, error) {
	start, shown, err := w.endedWeek(ctx, today)
	if err != nil || !shown {
		return nil, err
	}
	week, err := w.facts.Week(ctx, start)
	if err != nil || week.RecordedDays < MinWeekDays {
		return nil, err
	}
	return w.dueTask(ctx, task{kind: KindWeek, day: start, prompt: weekPrompt, words: weekWords}, week.Input)
}

// dueTask returns nil when the brief was already tried with this input, or too
// often today.
func (w *Writer) dueTask(ctx context.Context, t task, input any) (*task, error) {
	var err error
	if t.input, err = json.Marshal(input); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(t.input)
	t.hash = sum[:]
	saved, err := w.st.GetBrief(ctx, t.kind, t.day)
	if err != nil {
		return nil, err
	}
	if saved != nil {
		if bytes.Equal(saved.InputHash, t.hash) {
			return nil, nil
		}
		if health.DayOf(saved.WrittenAt).Equal(health.DayOf(w.now())) {
			t.attempts = saved.Attempts
		}
	}
	if t.attempts >= maxAttempts {
		return nil, nil
	}
	t.attempts++
	return &t, nil
}

func (w *Writer) writeDue(ctx context.Context) error {
	if w.backingOff() {
		return nil
	}
	today := health.DayOf(w.now())
	for _, find := range []func(context.Context, time.Time) (*task, error){w.morningTask, w.weekTask} {
		// The owner can turn AI off while the first brief is written.
		model, err := w.model(ctx)
		if isOff(err) {
			return nil
		}
		if isFailure(err) {
			w.backOff("model", err)
			return nil
		}
		if err != nil {
			return err
		}
		due, err := find(ctx, today)
		if err != nil {
			return err
		}
		if due == nil {
			continue
		}
		if err := w.write(ctx, model, *due); err != nil {
			return err
		}
		if w.backingOff() {
			return nil
		}
	}
	return nil
}

// write asks for one text, and once more when the first is refused. A service
// failure saves nothing, so it does not count as an attempt.
func (w *Writer) write(ctx context.Context, model ai.Model, t task) error {
	w.writing.Store(true)
	defer w.writing.Store(false)

	brief := store.Brief{Kind: t.kind, Day: t.day, InputHash: t.hash, Attempts: t.attempts, Model: model.Name()}
	request := ai.Request{System: t.prompt, SessionID: rand.Text()}
	question := string(t.input)
	for range textsPerTry {
		request.Messages = []ai.Message{{Role: ai.RoleUser, Text: question}}
		reply, err := ask(ctx, model, request)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			w.backOff(t.kind, err)
			return nil
		}
		text := strings.TrimSpace(reply.Text)
		reason := refusal(text, t.words, t.input)
		log.Printf("brief kind=%s model=%s input_tokens=%d output_tokens=%d refused=%q",
			t.kind, brief.Model, reply.Usage.InputTokens, reply.Usage.OutputTokens, reason)
		if reason == "" {
			brief.Text = &text
			break
		}
		question = string(t.input) + "\n\nYour last text was not used: " + reason + ". Write it again and keep to the rules."
	}
	brief.WrittenAt = w.now()
	return w.st.PutBrief(ctx, brief)
}

func ask(ctx context.Context, model ai.Model, request ai.Request) (ai.Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()
	return model.Stream(ctx, request, func(string) {})
}

func (w *Writer) backOff(kind string, err error) {
	w.retryAt.Store(w.now().Add(retryAfter).UnixNano())
	code := ai.CodeFailed
	var failure *ai.Failure
	switch {
	case errors.As(err, &failure):
		code = failure.Code
	case errors.Is(err, context.DeadlineExceeded):
		code = ai.CodeTimeout
	}
	log.Printf("brief kind=%s error=%s", kind, code)
}
