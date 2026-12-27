package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/ai/provider"
	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	aiTestWait = 5 * time.Second
	testAIKey  = "sk-very-secret-abcd"
)

// aiRig is the API with a fake AI service. The test plays the model.
type aiRig struct {
	t     *testing.T
	st    *store.Store
	srv   *Mux
	stop  context.CancelFunc
	ended chan struct{}
	http  *httptest.Server
	asked chan *aiCall
	logs  *lockedBuffer

	mu      sync.Mutex
	checked []provider.Config
	checks  provider.Checks
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type fakeModel struct{ name string }

func (m fakeModel) Name() string { return m.name }
func (m fakeModel) Stream(context.Context, ai.Request, func(string)) (ai.Reply, error) {
	panic("the rig answers for the model")
}

// aiCall is one question that reached the model.
type aiCall struct {
	q   ai.Question
	on  ai.Events
	end chan func() (ai.Answer, error)

	mu   sync.Mutex
	text string
}

func (c *aiCall) say(piece string) {
	c.mu.Lock()
	c.text += piece
	c.mu.Unlock()
	c.on.Text(piece)
}

func (c *aiCall) finish(sources ...ai.Source) {
	c.mu.Lock()
	text := c.text
	c.mu.Unlock()
	c.end <- func() (ai.Answer, error) {
		return ai.Answer{Text: text, Sources: sources, Usage: ai.Usage{InputTokens: 11, OutputTokens: 7}}, nil
	}
}

func (c *aiCall) fail(err error) {
	c.end <- func() (ai.Answer, error) { return ai.Answer{Text: c.text}, err }
}

func newAIRig(t *testing.T, st *store.Store, change func(*config.Config)) *aiRig {
	t.Helper()
	cfg := testConfig()
	cfg.DBURL = "postgres://app:first-password@db/helio"
	if change != nil {
		change(&cfg)
	}
	rig := &aiRig{
		t: t, st: st, asked: make(chan *aiCall, 16), logs: &lockedBuffer{},
		checks: provider.Checks{Connected: true, Model: true, Streams: true, Tools: true, Format: ai.FormatChat},
	}
	previous := log.Writer()
	log.SetOutput(rig.logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	rig.srv = newMux(st, cfg, (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	h := rig.srv.ai
	h.services = func() []provider.Service {
		return []provider.Service{{ID: "bifrost", Name: "Bifrost", NeedsKey: true}, {ID: "custom", Name: "Custom"}}
	}
	h.cleanURL = func(raw string) (string, error) {
		if !strings.HasPrefix(raw, "https://") {
			return "", io.EOF
		}
		return strings.TrimSuffix(raw, "/"), nil
	}
	h.check = func(_ context.Context, cfg provider.Config) provider.Checks {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.checked = append(rig.checked, cfg)
		return rig.checks
	}
	h.listModels = func(_ context.Context, cfg provider.Config) ([]provider.ModelInfo, error) {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.checked = append(rig.checked, cfg)
		return []provider.ModelInfo{{ID: "m1", Name: "Model 1"}}, nil
	}
	h.newModel = func(cfg provider.Config) (ai.Model, error) { return fakeModel{cfg.Model}, nil }
	h.askModel = func(ctx context.Context, _ ai.Model, q ai.Question, on ai.Events) (ai.Answer, error) {
		call := &aiCall{q: q, on: on, end: make(chan func() (ai.Answer, error), 1)}
		rig.asked <- call
		select {
		case end := <-call.end:
			return end()
		case <-ctx.Done():
			call.mu.Lock()
			defer call.mu.Unlock()
			return ai.Answer{Text: call.text}, ctx.Err()
		}
	}
	rig.http = httptest.NewServer(rig.srv)
	ctx, stop := context.WithCancel(context.Background())
	rig.stop, rig.ended = stop, make(chan struct{})
	go func() {
		defer close(rig.ended)
		rig.srv.Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		rig.http.Close()
		<-rig.ended
	})
	return rig
}

// readyAIRig is a rig with a saved model.
func readyAIRig(t *testing.T, change func(*config.Config)) *aiRig {
	t.Helper()
	rig := newAIRig(t, testStore(t), change)
	rig.save()
	return rig
}

func (rig *aiRig) save() {
	rig.t.Helper()
	rig.want(http.StatusOK, http.MethodPut, "/api/ai/settings",
		`{"service":"bifrost","baseUrl":"https://ai.test/v1","model":"deepseek","key":"`+testAIKey+`"}`, nil)
}

func (rig *aiRig) lastConfig() provider.Config {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	return rig.checked[len(rig.checked)-1]
}

func (rig *aiRig) setChecks(c provider.Checks) {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	rig.checks = c
}

func (rig *aiRig) request(ctx context.Context, method, path, body string) *http.Response {
	rig.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rig.http.URL+path, reader)
	if err != nil {
		rig.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	authorize(req, auth.ClientApp)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		rig.t.Fatalf("%s %s: %v", method, path, err)
	}
	return response
}

// want sends a request, checks its status and decodes its body into out.
func (rig *aiRig) want(status int, method, path, body string, out any) string {
	rig.t.Helper()
	response := rig.request(rig.t.Context(), method, path, body)
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		rig.t.Fatal(err)
	}
	if response.StatusCode != status {
		rig.t.Fatalf("%s %s = %d %s, want %d", method, path, response.StatusCode, raw, status)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			rig.t.Fatalf("decode %q: %v", raw, err)
		}
	}
	return string(raw)
}

func (rig *aiRig) refused(status int, code, method, path, body string) {
	rig.t.Helper()
	var envelope struct {
		Error struct{ Code, Message string }
	}
	rig.want(status, method, path, body, &envelope)
	if envelope.Error.Code != code || envelope.Error.Message == "" {
		rig.t.Fatalf("%s %s error = %+v, want %s", method, path, envelope.Error, code)
	}
}

// ask asks in a chat, or in a new one when chatID is empty, and returns the
// call that reached the model.
func (rig *aiRig) ask(chatID, text string) (aiStartedResponse, *aiCall) {
	rig.t.Helper()
	path := "/api/ai/chats"
	if chatID != "" {
		path += "/" + chatID + "/messages"
	}
	body, _ := json.Marshal(map[string]string{"text": text})
	var started aiStartedResponse
	rig.want(http.StatusAccepted, http.MethodPost, path, string(body), &started)
	return started, rig.call()
}

func (rig *aiRig) call() *aiCall {
	rig.t.Helper()
	select {
	case call := <-rig.asked:
		return call
	case <-time.After(aiTestWait):
		rig.t.Fatal("no question reached the model")
		return nil
	}
}

func (rig *aiRig) chat(id string) aiChatResponse {
	rig.t.Helper()
	var chat aiChatResponse
	rig.want(http.StatusOK, http.MethodGet, "/api/ai/chats/"+id, "", &chat)
	return chat
}

func (rig *aiRig) answerOf(chatID string) aiMessageResponse {
	rig.t.Helper()
	messages := rig.chat(chatID).Messages
	return messages[len(messages)-1]
}

type aiEvent struct {
	name string
	data string
}

func (e aiEvent) message(t *testing.T) aiMessageResponse {
	t.Helper()
	var m aiMessageResponse
	if err := json.Unmarshal([]byte(e.data), &m); err != nil {
		t.Fatalf("event %+v: %v", e, err)
	}
	return m
}

// aiListener is one client of the stream route.
type aiListener struct {
	t      *testing.T
	events chan aiEvent // closes when the stream ends
	header http.Header
	hangUp context.CancelFunc
}

func (rig *aiRig) listen(answerID string) *aiListener {
	rig.t.Helper()
	ctx, cancel := context.WithCancel(rig.t.Context())
	response := rig.request(ctx, http.MethodGet, "/api/ai/messages/"+answerID+"/stream", "")
	if response.StatusCode != http.StatusOK {
		cancel()
		rig.t.Fatalf("stream = %d", response.StatusCode)
	}
	l := &aiListener{t: rig.t, events: make(chan aiEvent, 4096), header: response.Header, hangUp: cancel}
	go func() {
		defer close(l.events)
		defer response.Body.Close()
		var event aiEvent
		lines := bufio.NewReader(response.Body)
		for {
			line, err := lines.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimSuffix(line, "\n")
			switch {
			case strings.HasPrefix(line, ":"):
				l.events <- aiEvent{name: "comment"}
			case strings.HasPrefix(line, "event: "):
				event.name = line[len("event: "):]
			case strings.HasPrefix(line, "data: "):
				event.data = line[len("data: "):]
			case line == "" && event.name != "":
				l.events <- event
				event = aiEvent{}
			}
		}
	}()
	rig.t.Cleanup(cancel)
	return l
}

func (l *aiListener) next(name string) aiEvent {
	l.t.Helper()
	select {
	case event, ok := <-l.events:
		if !ok || event.name != name {
			l.t.Fatalf("event = %+v (open %v), want %s", event, ok, name)
		}
		return event
	case <-time.After(aiTestWait):
		l.t.Fatalf("no %s event", name)
		return aiEvent{}
	}
}

func (l *aiListener) ended() {
	l.t.Helper()
	select {
	case event, ok := <-l.events:
		if ok {
			l.t.Fatalf("event after the end: %+v", event)
		}
	case <-time.After(aiTestWait):
		l.t.Fatal("the stream did not end")
	}
}

// readAll follows the stream to its end. It returns the text a client would
// show just before the last event, and that event.
func (l *aiListener) readAll() (string, aiMessageResponse) {
	l.t.Helper()
	shown := ""
	for {
		select {
		case event, ok := <-l.events:
			if !ok {
				l.t.Fatal("the stream ended without done")
			}
			switch event.name {
			case "snapshot":
				shown = event.message(l.t).Text
			case "delta":
				var delta aiDelta
				if err := json.Unmarshal([]byte(event.data), &delta); err != nil {
					l.t.Fatal(err)
				}
				shown += delta.Text
			case "done":
				return shown, event.message(l.t)
			}
		case <-time.After(aiTestWait):
			l.t.Fatal("the stream stalled")
		}
	}
}
