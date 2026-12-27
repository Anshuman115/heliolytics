package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func TestAskThenStreamToDone(t *testing.T) {
	rig := readyAIRig(t, nil)
	question := "Why is my recovery low this week, after so many long nights of good sleep?"
	started, call := rig.ask("", "  "+question+"\n")
	if call.q.Text != question || call.q.SessionID != started.ChatID || call.q.System == "" || len(call.q.History) != 0 {
		t.Fatalf("question = %+v", call.q)
	}

	stream := rig.listen(started.AnswerID)
	if stream.header.Get("Content-Type") != "text/event-stream" || stream.header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers = %v", stream.header)
	}
	first := stream.next("snapshot").message(t)
	if first.ID != started.AnswerID || first.Role != "assistant" || first.Status != "running" || first.Text != "" ||
		first.Error != nil || string(first.Sources) != "[]" {
		t.Fatalf("snapshot = %+v", first)
	}
	call.say("Let me look")
	if data := stream.next("delta").data; data != `{"text":"Let me look"}` {
		t.Fatalf("delta = %s", data)
	}
	source := ai.Source{Kind: ai.SourceMetric, Label: "Recovery, 14 to 26 Dec", Metric: "readiness", From: "2026-12-14", To: "2026-12-26"}
	call.on.Using(source)
	if data := stream.next("using").data; !strings.Contains(data, `"metric":"readiness"`) {
		t.Fatalf("using = %s", data)
	}
	call.on.Reset()
	call.mu.Lock()
	call.text = ""
	call.mu.Unlock()
	if after := stream.next("snapshot").message(t); after.Text != "" || !strings.Contains(string(after.Sources), "readiness") {
		t.Fatalf("snapshot after a reset = %+v", after)
	}
	call.say("Your HRV\nis <low>.")
	stream.next("delta")
	call.finish(source)
	done := stream.next("done").message(t)
	stream.ended()
	if done.Status != "done" || done.Text != "Your HRV\nis <low>." || done.Error != nil {
		t.Fatalf("done = %+v", done)
	}

	chat := rig.chat(started.ChatID)
	if chat.Title != "Why is my recovery low this week, after so many long nights" || len(chat.Messages) != 2 ||
		chat.Messages[0].ID != started.QuestionID || chat.Messages[0].Text != question ||
		chat.Messages[1].Text != done.Text || chat.Messages[1].Status != "done" || chat.Messages[1].CreatedAt != done.CreatedAt {
		t.Fatalf("chat = %+v", chat)
	}

	late := rig.listen(started.AnswerID)
	if again := late.next("snapshot").message(t); again.Text != done.Text || again.Status != "done" {
		t.Fatalf("snapshot after the end = %+v", again)
	}
	late.next("done")
	late.ended()

	_, second := rig.ask(started.ChatID, "And today?")
	if len(second.q.History) != 2 || second.q.History[0].Role != ai.RoleUser || second.q.History[0].Text != question ||
		second.q.History[1].Role != ai.RoleAssistant || second.q.History[1].Text != done.Text {
		t.Fatalf("history = %+v", second.q.History)
	}
	second.finish()
}

func TestReadersMissAndRepeatNothing(t *testing.T) {
	rig := readyAIRig(t, nil)
	started, call := rig.ask("", "Tell me a lot")

	const pieces = 600
	var full strings.Builder
	for i := range pieces {
		fmt.Fprintf(&full, "%d é;", i)
	}
	go func() {
		for i := range pieces {
			call.say(fmt.Sprintf("%d é;", i))
			if i%20 == 0 {
				time.Sleep(time.Millisecond)
			}
		}
		call.finish()
	}()

	// One reader stops reading for good, one hangs up, the others stay.
	rig.request(t.Context(), http.MethodGet, "/api/ai/messages/"+started.AnswerID+"/stream", "")
	rig.listen(started.AnswerID).hangUp()
	var readers sync.WaitGroup
	for range 4 {
		listener := rig.listen(started.AnswerID)
		readers.Go(func() {
			shown, done := listener.readAll()
			if shown != full.String() || done.Text != full.String() {
				t.Errorf("a reader saw %d bytes, done has %d, want %d", len(shown), len(done.Text), full.Len())
			}
		})
	}
	readers.Wait()
}

func TestStreamEndsBeforeTheRequestLimit(t *testing.T) {
	rig := readyAIRig(t, func(cfg *config.Config) { cfg.RequestTimeout = time.Second })
	rig.srv.ai.keepAlive = 100 * time.Millisecond
	started, call := rig.ask("", "Slow one")
	call.say("Part one.")

	stream := rig.listen(started.AnswerID)
	stream.next("snapshot")
	stream.next("comment")
	for event := range stream.events {
		if event.name != "comment" {
			t.Fatalf("event at the limit = %+v", event)
		}
	}
	if !strings.Contains(rig.logs.String(), "messages/{id}/stream status=200") {
		t.Fatalf("logs = %s", rig.logs)
	}

	again := rig.listen(started.AnswerID)
	if text := again.next("snapshot").message(t).Text; text != "Part one." {
		t.Fatalf("snapshot after a reconnect = %q", text)
	}
	call.say(" Part two.")
	call.finish()
	if shown, _ := again.readAll(); shown != " Part two." {
		t.Fatalf("deltas after a reconnect = %q", shown)
	}
}

func TestQuietStreamEndsCleanly(t *testing.T) {
	rig := readyAIRig(t, func(cfg *config.Config) { cfg.RequestTimeout = time.Second })
	rig.srv.ai.writeTimeout = 100 * time.Millisecond
	started, call := rig.ask("", "Slow one")
	response := rig.request(t.Context(), http.MethodGet, "/api/ai/messages/"+started.AnswerID+"/stream", "")
	defer response.Body.Close()
	if _, err := io.ReadAll(response.Body); err != nil {
		t.Fatalf("the stream broke at the request limit: %v", err)
	}
	call.finish()
}

func TestStopAndRetry(t *testing.T) {
	rig := readyAIRig(t, nil)
	started, call := rig.ask("", "First")
	stream := rig.listen(started.AnswerID)
	stream.next("snapshot")
	call.say("Half an")
	stream.next("delta")

	stopPath := "/api/ai/messages/" + started.AnswerID + "/stop"
	retryPath := "/api/ai/messages/" + started.AnswerID + "/retry"
	rig.refused(http.StatusConflict, "ai_busy", http.MethodPost, retryPath, "")
	rig.want(http.StatusNoContent, http.MethodPost, stopPath, "", nil)
	if done := stream.next("done").message(t); done.Status != "stopped" || done.Text != "Half an" || done.Error != nil {
		t.Fatalf("done = %+v", done)
	}
	rig.want(http.StatusNoContent, http.MethodPost, stopPath, "", nil)

	var again aiStartedResponse
	rig.want(http.StatusAccepted, http.MethodPost, retryPath, "", &again)
	if again != started {
		t.Fatalf("retry = %+v, want %+v", again, started)
	}
	call = rig.call()
	if call.q.Text != "First" || len(call.q.History) != 0 {
		t.Fatalf("retried question = %+v", call.q)
	}
	if m := rig.answerOf(started.ChatID); m.Status != "running" || m.Text != "" {
		t.Fatalf("answer after a retry = %+v", m)
	}
	call.fail(&ai.Failure{Code: ai.CodeRateLimited})
	rig.listen(started.AnswerID).readAll()

	// The failed answer is not the last one any more.
	next, call := rig.ask(started.ChatID, "Second")
	if len(call.q.History) != 1 || call.q.History[0].Text != "First" {
		t.Fatalf("history after an empty answer = %+v", call.q.History)
	}
	call.finish()
	rig.listen(next.AnswerID).readAll()
	rig.refused(http.StatusConflict, "ai_busy", http.MethodPost, retryPath, "")
	rig.refused(http.StatusConflict, "ai_busy", http.MethodPost, "/api/ai/messages/"+next.AnswerID+"/retry", "")

	for _, id := range []string{"nope", store.NewAIID(), started.QuestionID} {
		for _, action := range []string{"stop", "retry"} {
			rig.refused(http.StatusNotFound, "not_found", http.MethodPost, "/api/ai/messages/"+id+"/"+action, "")
		}
		rig.refused(http.StatusNotFound, "not_found", http.MethodGet, "/api/ai/messages/"+id+"/stream", "")
	}
}

func TestOneAnswerPerChatAndNoBodySlotHeld(t *testing.T) {
	rig := readyAIRig(t, func(cfg *config.Config) { cfg.MaxConcurrentBodyReads = 1 })
	first, firstCall := rig.ask("", "One")
	second, secondCall := rig.ask("", "Two")
	rig.listen(first.AnswerID).next("snapshot")
	rig.listen(second.AnswerID).next("snapshot")
	rig.refused(http.StatusConflict, "ai_busy", http.MethodPost, "/api/ai/chats/"+first.ChatID+"/messages", `{"text":"Again"}`)
	if messages := rig.chat(first.ChatID).Messages; len(messages) != 2 {
		t.Fatalf("a refused question was kept: %+v", messages)
	}
	if used := usedAnswers(t, rig.st); used != 2 {
		t.Fatalf("counted answers = %d, want 2", used)
	}
	firstCall.finish()
	secondCall.finish()
}

func usedAnswers(t *testing.T, st *store.Store) int {
	t.Helper()
	var used int
	if err := testDB(t, st).QueryRow(t.Context(), `SELECT coalesce(sum(answers), 0) FROM ai_usage_days`).Scan(&used); err != nil {
		t.Fatal(err)
	}
	return used
}

func TestDailyLimitOutlivesDeletedChats(t *testing.T) {
	rig := readyAIRig(t, nil)
	seed(t, rig.st, `INSERT INTO ai_usage_days (day_key, answers) VALUES ($1, 99)`, health.DayOf(time.Now()))
	started, call := rig.ask("", "The last one")
	call.fail(errors.New("broken"))
	rig.listen(started.AnswerID).readAll()
	rig.refused(http.StatusTooManyRequests, "ai_daily_limit", http.MethodPost, "/api/ai/messages/"+started.AnswerID+"/retry", "")
	if m := rig.answerOf(started.ChatID); m.Status != "failed" {
		t.Fatalf("a refused retry changed the answer: %+v", m)
	}
	rig.want(http.StatusNoContent, http.MethodDelete, "/api/ai/chats", "", nil)
	rig.refused(http.StatusTooManyRequests, "ai_daily_limit", http.MethodPost, "/api/ai/chats", `{"text":"One more"}`)
	if n := tableCount(t, rig.st, "ai_chats"); n != 0 {
		t.Fatalf("a refused question left %d chats", n)
	}
}

func TestDeleteWhileRunning(t *testing.T) {
	rig := readyAIRig(t, nil)
	kept, keptCall := rig.ask("", "Keep me")
	gone, goneCall := rig.ask("", "Delete me")
	stream := rig.listen(gone.AnswerID)
	stream.next("snapshot")
	goneCall.say("Text that must go")
	stream.next("delta")

	rig.want(http.StatusNoContent, http.MethodDelete, "/api/ai/chats/"+gone.ChatID, "", nil)
	if done := stream.next("done").message(t); done.Status != "stopped" {
		t.Fatalf("done = %+v", done)
	}
	rig.refused(http.StatusNotFound, "not_found", http.MethodGet, "/api/ai/chats/"+gone.ChatID, "")
	rig.refused(http.StatusNotFound, "not_found", http.MethodDelete, "/api/ai/chats/"+gone.ChatID, "")
	rig.refused(http.StatusNotFound, "not_found", http.MethodPost, "/api/ai/chats/"+gone.ChatID+"/messages", `{"text":"Hello?"}`)

	var list aiChatsResponse
	rig.want(http.StatusOK, http.MethodGet, "/api/ai/chats", "", &list)
	if len(list.Chats) != 1 || list.Chats[0].ID != kept.ChatID {
		t.Fatalf("chats = %+v", list)
	}
	keptCall.finish()
	rig.listen(kept.AnswerID).readAll()
	if strings.Contains(rig.logs.String(), "not saved") {
		t.Fatalf("logs = %s", rig.logs)
	}
}

func TestFailures(t *testing.T) {
	rig := readyAIRig(t, nil)
	cases := []struct {
		name string
		end  func(*aiCall)
		code string
		log  string
	}{
		{"known failure", func(c *aiCall) { c.fail(fmt.Errorf("round 2: %w", &ai.Failure{Code: ai.CodeNoCredit})) }, "ai_no_credit", "*ai.Failure"},
		{"server fault", func(c *aiCall) { c.fail(fmt.Errorf("tool: %w", errors.New("bad day PRIVATE"))) }, "ai_failed", "*errors.errorString"},
		{"panic", func(c *aiCall) { c.end <- func() (ai.Answer, error) { panic("PRIVATE") } }, "ai_failed", "panic in ai answer="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started, call := rig.ask("", "PRIVATE question")
			call.say("PRIVATE so far")
			tc.end(call)
			_, done := rig.listen(started.AnswerID).readAll()
			if done.Status != "failed" || done.Error == nil || *done.Error != tc.code || done.Text != "PRIVATE so far" {
				t.Fatalf("done = %+v", done)
			}
			if saved := rig.answerOf(started.ChatID); saved.Status != "failed" || saved.Text != done.Text {
				t.Fatalf("saved = %+v", saved)
			}
			if !strings.Contains(rig.logs.String(), tc.log) {
				t.Fatalf("logs miss %q: %s", tc.log, rig.logs)
			}
		})
	}
	rig.srv.ai.runLimit = 20 * time.Millisecond
	started, _ := rig.ask("", "PRIVATE slow question")
	if _, done := rig.listen(started.AnswerID).readAll(); done.Error == nil || *done.Error != "ai_timeout" {
		t.Fatalf("done = %+v", done)
	}
	rig.stop()
	<-rig.ended
	logs := rig.logs.String()
	if strings.Contains(logs, "PRIVATE") || strings.Contains(logs, testAIKey) {
		t.Fatalf("private text in the logs: %s", logs)
	}
	if want := "ai answer=" + started.AnswerID + ` model="deepseek" input_tokens=0 output_tokens=0`; strings.Count(logs, want) != 1 {
		t.Fatalf("logs miss %q: %s", want, logs)
	}
}

func TestProgressIsSavedAndARestartInterrupts(t *testing.T) {
	st := testStore(t)
	rig := newAIRig(t, st, nil)
	rig.srv.ai.saveEvery = 10 * time.Millisecond
	rig.save()
	started, call := rig.ask("", "Will it last?")
	call.say("Saved\x00 so far")
	call.on.Using(ai.Source{Kind: ai.SourceProfile, Label: "Profile"})
	deadline := time.Now().Add(aiTestWait)
	for m := rig.answerOf(started.ChatID); m.Text != "Saved so far" || string(m.Sources) == "[]"; m = rig.answerOf(started.ChatID) {
		if time.Now().After(deadline) {
			t.Fatalf("progress was not saved: %+v", m)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A second server on the same data stands for a start after a crash. Nobody
	// has to open a chat for that.
	next := newAIRig(t, st, nil)
	m, err := st.GetAIAnswer(t.Context(), started.AnswerID)
	for ; err == nil && m.Status == "running" && time.Now().Before(deadline); m, err = st.GetAIAnswer(t.Context(), started.AnswerID) {
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != "failed" || m.Error == nil || *m.Error != "ai_interrupted" || m.Text != "Saved so far" {
		t.Fatalf("answer after a restart = %+v", m)
	}
	next.want(http.StatusAccepted, http.MethodPost, "/api/ai/messages/"+started.AnswerID+"/retry", "", nil)
	next.call().finish()
	if _, done := next.listen(started.AnswerID).readAll(); done.Status != "done" {
		t.Fatalf("done = %+v", done)
	}
}

func TestShutdownWithARunAndAStream(t *testing.T) {
	rig := readyAIRig(t, nil)
	started, call := rig.ask("", "Long one")
	call.say("Half")
	stream := rig.listen(started.AnswerID)
	stream.next("snapshot")

	began := time.Now()
	rig.stop()
	if err := rig.http.Config.Shutdown(t.Context()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	<-rig.ended
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("shutdown took %s", took)
	}
	m, err := rig.st.GetAIAnswer(t.Context(), started.AnswerID)
	if err != nil || m.Status != "failed" || m.Error == nil || *m.Error != "ai_interrupted" || m.Text != "Half" {
		t.Fatalf("answer = %+v, err = %v", m, err)
	}
	// A request that is still open cannot start work after that.
	req := httptest.NewRequest(http.MethodPost, "/api/ai/chats", strings.NewReader(`{"text":"Late"}`))
	req.Header.Set("Content-Type", "application/json")
	authorize(req, auth.ClientApp)
	if recorder := serve(rig.srv, req); recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("late question = %d %s", recorder.Code, recorder.Body)
	}
}

func TestLostCommitDoesNotBlockTheChat(t *testing.T) {
	rig := readyAIRig(t, nil)
	started, call := rig.ask("", "Fine")
	call.finish()
	rig.listen(started.AnswerID).readAll()

	h := rig.srv.ai
	answer := store.AIAnswer{ChatID: started.ChatID, QuestionID: store.NewAIID(), AnswerID: store.NewAIID(), Text: "Lost"}
	recorder := httptest.NewRecorder()
	h.start(recorder, httptest.NewRequest(http.MethodPost, "/", nil), answer,
		func(ctx context.Context, a store.AIAnswer) (store.AIAnswer, error) {
			if _, err := h.st.StartAIAnswer(ctx, a); err != nil {
				t.Errorf("StartAIAnswer: %v", err)
			}
			return a, errors.New("connection lost at the commit")
		})
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", recorder.Code)
	}
	if _, done := rig.listen(answer.AnswerID).readAll(); done.Status != "failed" || *done.Error != "ai_failed" {
		t.Fatalf("done = %+v", done)
	}
}

func TestQuestionRules(t *testing.T) {
	rig := readyAIRig(t, nil)
	for _, body := range []string{`{}`, `{"text":" \n "}`, `{"text":null}`, `{"text":"a\u0000b"}`, `{"text":"a","x":1}`,
		`{"text":"` + strings.Repeat("é", 2001) + `"}`} {
		rig.refused(http.StatusBadRequest, "invalid_body", http.MethodPost, "/api/ai/chats", body)
	}
	_, call := rig.ask("", " "+strings.Repeat("é", 2000)+" ")
	call.finish()
}

func TestAITitle(t *testing.T) {
	long := strings.Repeat("a", 58)
	for question, want := range map[string]string{
		"Short\n\n one":          "Short one",
		long + " bc":             long,
		long + " b":              long + " b",
		long + "bc def":          long + "bc",
		strings.Repeat("é", 100): strings.Repeat("é", 60),
	} {
		if got := aiTitle(question); got != want {
			t.Errorf("aiTitle(%q) = %q, want %q", question, got, want)
		}
	}
}
