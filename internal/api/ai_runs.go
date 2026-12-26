package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	aiSaveTimeout  = 10 * time.Second
	aiSaveRetry    = 2 * time.Second
	aiWriteTimeout = 10 * time.Second
)

var (
	errAIStopped = errors.New("stopped by the owner")
	errAITooLong = errors.New("answer took too long")
	errAIPanic   = errors.New("panic in an answer")
)

// liveRuns lists the running answers by answer ID.
type liveRuns struct {
	mu   sync.Mutex
	byID map[string]*liveRun
}

func newLiveRuns() *liveRuns { return &liveRuns{byID: make(map[string]*liveRun)} }

func (l *liveRuns) add(run *liveRun) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byID[run.answerID] != nil {
		return false
	}
	l.byID[run.answerID] = run
	return true
}

func (l *liveRuns) get(id string) *liveRun {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.byID[id]
}

func (l *liveRuns) remove(run *liveRun) {
	l.mu.Lock()
	delete(l.byID, run.answerID)
	l.mu.Unlock()
	run.cancel(nil)
	close(run.finished)
}

func (l *liveRuns) stop(match func(*liveRun) bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, run := range l.byID {
		if match(run) {
			run.cancel(errAIStopped)
		}
	}
}

func everyRun(*liveRun) bool { return true }

// liveRun is one running answer. Readers compare views at their own pace, so a
// slow one gets larger pieces and never holds up the run.
type liveRun struct {
	answerID string
	chatID   string
	ctx      context.Context
	cancel   context.CancelCauseFunc
	finished chan struct{}

	mu      sync.Mutex
	text    strings.Builder
	sources []ai.Source
	resets  int
	end     *store.AIResult
	changed chan struct{} // nil while nobody waits
}

func newLiveRun(ctx context.Context, answerID, chatID string) *liveRun {
	run := &liveRun{answerID: answerID, chatID: chatID, finished: make(chan struct{})}
	run.ctx, run.cancel = context.WithCancelCause(ctx)
	return run
}

// liveView is the state of a run at one moment. Text and sources only grow
// until resets changes. End is set once the answer ended and is saved.
type liveView struct {
	text    string
	sources []ai.Source
	resets  int
	end     *store.AIResult
}

// view returns the state now and a channel that closes when it changes.
func (r *liveRun) view() (liveView, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.changed == nil {
		r.changed = make(chan struct{})
	}
	return liveView{text: r.text.String(), sources: r.sources, resets: r.resets, end: r.end}, r.changed
}

func (r *liveRun) update(change func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change()
	if r.changed != nil {
		close(r.changed)
		r.changed = nil
	}
}

func (r *liveRun) events() ai.Events {
	return ai.Events{
		Text: func(piece string) {
			r.update(func() { r.text.WriteString(storableText(piece)) })
		},
		Reset: func() {
			r.update(func() {
				r.text.Reset()
				r.resets++
			})
		},
		Using: func(source ai.Source) {
			r.update(func() {
				if !slices.Contains(r.sources, source) {
					r.sources = append(r.sources, source)
				}
			})
		},
	}
}

// storableText drops what PostgreSQL cannot store in a text.
func storableText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

func sourcesJSON(sources []ai.Source) json.RawMessage {
	if len(sources) == 0 {
		return json.RawMessage("[]")
	}
	out, _ := json.Marshal(sources) // a struct of strings always encodes
	return out
}

// answer runs one answer to its end. Only ids, counts and codes are logged.
func (h *aiHandler) answer(run *liveRun, model ai.Model, a store.AIAnswer) {
	began := time.Now()
	ctx, cancel := context.WithTimeoutCause(run.ctx, h.runLimit, errAITooLong)
	defer cancel()

	history := make([]ai.Message, len(a.History))
	for i, turn := range a.History {
		history[i] = ai.Message{Role: ai.Role(turn.Role), Text: turn.Text}
	}
	saving, stopSaving := context.WithCancel(ctx)
	var saver sync.WaitGroup
	saver.Go(func() { h.saveProgress(saving, run) })
	answer, err := h.askSafely(ctx, run, model, ai.Question{
		System:    h.systemPrompt(health.DayOf(h.now())),
		History:   history,
		Text:      a.Text,
		Tools:     h.tools,
		SessionID: a.ChatID,
	})
	stopSaving()
	saver.Wait()

	result := aiResultOf(ctx, answer, err)
	h.finish(run, result)

	code, cause := result.Status, "-"
	if result.Error != nil {
		code, cause = *result.Error, errorType(err)
	}
	log.Printf("ai answer=%s model=%q input_tokens=%d output_tokens=%d duration=%s code=%s cause=%s",
		run.answerID, model.Name(), result.InputTokens, result.OutputTokens,
		time.Since(began).Round(time.Millisecond), code, cause)
}

// askSafely keeps a panic in a tool from ending the server. Its value can hold
// health data, so only the stack is logged.
func (h *aiHandler) askSafely(ctx context.Context, run *liveRun, model ai.Model, q ai.Question) (answer ai.Answer, err error) {
	defer func() {
		if recover() != nil {
			log.Printf("panic in ai answer=%s\n%s", run.answerID, debug.Stack())
			view, _ := run.view()
			answer, err = ai.Answer{Text: view.text, Sources: view.sources}, errAIPanic
		}
	}()
	return h.askModel(ctx, model, q, run.events())
}

// errorType names the innermost error by its type. Its text could quote a
// question or an answer.
func errorType(err error) string {
	for {
		inner := errors.Unwrap(err)
		if inner == nil {
			return fmt.Sprintf("%T", err)
		}
		err = inner
	}
}

func aiResultOf(ctx context.Context, answer ai.Answer, err error) store.AIResult {
	result := store.AIResult{
		Status: store.AIDone, Text: storableText(answer.Text), Sources: sourcesJSON(answer.Sources),
		InputTokens: answer.Usage.InputTokens, OutputTokens: answer.Usage.OutputTokens,
	}
	if err == nil {
		return result
	}
	cause := context.Cause(ctx)
	if cause == errAIStopped {
		result.Status = store.AIStopped
		return result
	}
	code := ai.CodeFailed
	var failure *ai.Failure
	switch {
	case cause == errAITooLong:
		code = ai.CodeTimeout
	case cause != nil:
		code = ai.CodeInterrupted
	case errors.As(err, &failure):
		code = failure.Code
	}
	result.Status, result.Error = store.AIFailed, &code
	return result
}

func failedAnswer(code string) store.AIResult {
	return store.AIResult{Status: store.AIFailed, Error: &code, Sources: sourcesJSON(nil)}
}

func (h *aiHandler) saveProgress(ctx context.Context, run *liveRun) {
	ticker := time.NewTicker(h.saveEvery)
	defer ticker.Stop()
	var saved liveView
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		view, _ := run.view()
		if view.resets == saved.resets && len(view.text) == len(saved.text) && len(view.sources) == len(saved.sources) {
			continue
		}
		err := h.st.SaveAIProgress(ctx, run.answerID, view.text, sourcesJSON(view.sources))
		if err == nil {
			saved = view
		} else if ctx.Err() == nil {
			log.Printf("ai answer=%s progress not saved: %v", run.answerID, err)
		}
	}
}

// finish saves how a run ended, then tells its readers and takes it off the
// list. It works after the run was cancelled, and it repeats a failed save: a
// row that stays running would block its chat. At a shutdown it tries once, and
// the next start marks the row.
func (h *aiHandler) finish(run *liveRun, result store.AIResult) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), aiSaveTimeout)
		err := h.st.FinishAIAnswer(ctx, run.answerID, result)
		cancel()
		if err == nil {
			break
		}
		log.Printf("ai answer=%s end not saved: %v", run.answerID, err)
		select {
		case <-time.After(aiSaveRetry):
			continue
		case <-h.background.ctx.Done():
		}
		break
	}
	run.update(func() { run.end = &result })
	h.runs.remove(run)
}

// eventStream writes server-sent events.
type eventStream struct {
	w       http.ResponseWriter
	control *http.ResponseController
}

func openEventStream(w http.ResponseWriter) eventStream {
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("X-Accel-Buffering", "no")
	return eventStream{w: w, control: http.NewResponseController(w)}
}

func (s eventStream) send(event string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.write("event: " + event + "\ndata: " + string(data) + "\n\n")
}

// write gives a client that stopped reading a short time, so it cannot hold up
// a shutdown.
func (s eventStream) write(text string) error {
	_ = s.control.SetWriteDeadline(time.Now().Add(aiWriteTimeout))
	if _, err := s.w.Write([]byte(text)); err != nil {
		return err
	}
	return s.control.Flush()
}

type aiDelta struct {
	Text string `json:"text"`
}

func (h *aiHandler) stream(w http.ResponseWriter, r *http.Request) {
	id, ok := aiPathID(w, r)
	if !ok {
		return
	}
	ctx, cancel := h.background.replyTime(r)
	defer cancel()
	message, run, err := h.follow(ctx, id)
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	events := openEventStream(w)
	if run == nil {
		if events.send("snapshot", aiMessageResponseOf(message)) == nil {
			_ = events.send("done", aiMessageResponseOf(message))
		}
		return
	}

	alive := time.NewTicker(h.keepAlive)
	defer alive.Stop()
	view, changed := run.view()
	err = events.send("snapshot", view.message(message))
	for err == nil && view.end == nil {
		select {
		case <-ctx.Done():
			return
		case <-alive.C:
			err = events.write(": keep-alive\n\n")
			continue
		case <-changed:
		}
		last := view
		view, changed = run.view()
		err = events.sendChange(message, last, view)
	}
	if err == nil {
		_ = events.send("done", view.message(message))
	}
}

// follow returns an answer, with its live run while it is running.
func (h *aiHandler) follow(ctx context.Context, id string) (store.AIMessage, *liveRun, error) {
	for {
		message, err := h.st.GetAIAnswer(ctx, id)
		if err != nil || message.Status != store.AIRunning {
			return message, nil, err
		}
		if run := h.runs.get(id); run != nil {
			return message, run, nil
		}
		// It ended between the two lines. The end was saved first, so read again.
	}
}

// message is m as it is at v.
func (v liveView) message(m store.AIMessage) aiMessageResponse {
	if v.end != nil {
		m.Text, m.Status, m.Error, m.Sources = v.end.Text, v.end.Status, v.end.Error, v.end.Sources
	} else {
		m.Text, m.Sources = v.text, sourcesJSON(v.sources)
	}
	return aiMessageResponseOf(m)
}

func (s eventStream) sendChange(message store.AIMessage, last, now liveView) error {
	if now.resets != last.resets {
		return s.send("snapshot", now.message(message))
	}
	for _, source := range now.sources[len(last.sources):] {
		if err := s.send("using", source); err != nil {
			return err
		}
	}
	if piece := now.text[len(last.text):]; piece != "" {
		return s.send("delta", aiDelta{Text: piece})
	}
	return nil
}
