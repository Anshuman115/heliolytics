package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	maxAIQuestionRunes = 2000
	maxAITitleRunes    = 60
	maxAIAnswersPerDay = 100
)

type aiChatsResponse struct {
	Chats []aiChatSummary `json:"chats"`
}

type aiChatSummary struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	UpdatedAt string `json:"updatedAt"`
}

type aiChatResponse struct {
	ID       string              `json:"id"`
	Title    string              `json:"title"`
	Messages []aiMessageResponse `json:"messages"`
}

type aiMessageResponse struct {
	ID        string          `json:"id"`
	Role      string          `json:"role"`
	Text      string          `json:"text"`
	Status    string          `json:"status"`
	Error     *string         `json:"error"`
	Sources   json.RawMessage `json:"sources"`
	CreatedAt string          `json:"createdAt"`
}

type aiStartedResponse struct {
	ChatID     string `json:"chatId"`
	QuestionID string `json:"questionId"`
	AnswerID   string `json:"answerId"`
}

func aiMessageResponseOf(m store.AIMessage) aiMessageResponse {
	return aiMessageResponse{
		ID: m.ID, Role: m.Role, Text: m.Text, Status: m.Status, Error: m.Error,
		Sources: m.Sources, CreatedAt: formatInstant(m.CreatedAt),
	}
}

// onceSettled runs next after the answers of a stopped server are marked as
// interrupted. No answer starts before that, so none is marked by mistake.
func (h *aiHandler) onceSettled(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := h.settle(r.Context()); err != nil {
			writeAIFailure(w, err)
			return
		}
		next(w, r)
	})
}

func (h *aiHandler) settle(ctx context.Context) error {
	h.settling.Lock()
	defer h.settling.Unlock()
	if h.settled {
		return nil
	}
	err := h.st.InterruptAIAnswers(ctx, ai.CodeInterrupted)
	h.settled = err == nil
	return err
}

// aiPathID reads the {id} of the path. An ID that is not a UUID is not found.
func aiPathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := store.ParseAIID(pathParam(r, "id"))
	if !ok {
		writeAIFailure(w, store.ErrAINotFound)
	}
	return id, ok
}

func (h *aiHandler) listChats(w http.ResponseWriter, r *http.Request) {
	chats, err := h.st.ListAIChats(r.Context())
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	out := aiChatsResponse{Chats: make([]aiChatSummary, len(chats))}
	for i, chat := range chats {
		out.Chats[i] = aiChatSummary{ID: chat.ID, Title: chat.Title, UpdatedAt: formatInstant(chat.UpdatedAt)}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *aiHandler) getChat(w http.ResponseWriter, r *http.Request) {
	id, ok := aiPathID(w, r)
	if !ok {
		return
	}
	title, messages, err := h.st.GetAIChat(r.Context(), id)
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	out := aiChatResponse{ID: id, Title: title, Messages: make([]aiMessageResponse, len(messages))}
	for i, message := range messages {
		out.Messages[i] = aiMessageResponseOf(message)
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *aiHandler) deleteChat(w http.ResponseWriter, r *http.Request) {
	id, ok := aiPathID(w, r)
	if !ok {
		return
	}
	h.deleteChats(w, func(run *liveRun) bool { return run.chatID == id },
		func() error { return h.st.DeleteAIChat(r.Context(), id) })
}

func (h *aiHandler) deleteAllChats(w http.ResponseWriter, r *http.Request) {
	h.deleteChats(w, everyRun, func() error { return h.st.DeleteAllAIChats(r.Context()) })
}

func (h *aiHandler) deleteChats(w http.ResponseWriter, match func(*liveRun) bool, remove func() error) {
	h.runs.stop(match)
	err := remove()
	h.runs.stop(match) // a question asked in between was deleted with its chat
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func prepareAIQuestion(_ *http.Request, body []byte) (any, error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	text, ok := decodeString(fields["text"])
	text = strings.TrimSpace(text)
	if !ok || len(fields) != 1 || text == "" || utf8.RuneCountInString(text) > maxAIQuestionRunes ||
		strings.ContainsRune(text, 0) {
		return nil, invalid
	}
	return text, nil
}

func (h *aiHandler) askNew(w http.ResponseWriter, r *http.Request) {
	text := middleware.Payload(r).(string)
	h.ask(w, r, store.AIAnswer{ChatID: store.NewAIID(), Title: aiTitle(text), Text: text})
}

func (h *aiHandler) askMore(w http.ResponseWriter, r *http.Request) {
	id, ok := aiPathID(w, r)
	if !ok {
		return
	}
	h.ask(w, r, store.AIAnswer{ChatID: id, Text: middleware.Payload(r).(string)})
}

func (h *aiHandler) ask(w http.ResponseWriter, r *http.Request, a store.AIAnswer) {
	a.QuestionID, a.AnswerID = store.NewAIID(), store.NewAIID()
	h.start(w, r, a, h.st.StartAIAnswer)
}

func (h *aiHandler) retry(w http.ResponseWriter, r *http.Request) {
	id, ok := aiPathID(w, r)
	if !ok {
		return
	}
	answer, err := h.st.GetAIAnswer(r.Context(), id)
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	h.start(w, r, store.AIAnswer{ChatID: answer.ChatID, AnswerID: id}, h.st.RetryAIAnswer)
}

// start saves an answer and runs it in the background. The run is listed before
// the save, so a row that says running always has a run.
func (h *aiHandler) start(w http.ResponseWriter, r *http.Request, a store.AIAnswer,
	save func(context.Context, store.AIAnswer) (store.AIAnswer, error)) {
	model, err := h.Current(r.Context())
	if err != nil {
		writeAIFailure(w, err)
		return
	}
	a.Model, a.Day, a.DayLimit = model.Name(), health.DayOf(h.now()), maxAIAnswersPerDay
	run := newLiveRun(h.background.ctx, a.AnswerID, a.ChatID)
	if !h.runs.add(run) {
		writeAIFailure(w, store.ErrAIBusy)
		return
	}

	// A phone that hangs up must not leave the commit in doubt.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), aiSaveTimeout)
	defer cancel()
	a, err = save(ctx, a)
	started := h.background.run(func(context.Context) {
		if err != nil {
			// The row can exist even so, when the connection broke at the commit.
			h.finish(run, failedAnswer(ai.CodeFailed))
			return
		}
		h.answer(run, model, a)
	})
	switch {
	case err != nil:
		writeAIFailure(w, err)
	case !started:
		middleware.WriteCode(w, http.StatusServiceUnavailable, middleware.CodeServerBusy)
	default:
		writeJSON(w, http.StatusAccepted, aiStartedResponse{
			ChatID: a.ChatID, QuestionID: a.QuestionID, AnswerID: a.AnswerID,
		})
	}
}

func (h *aiHandler) stop(w http.ResponseWriter, r *http.Request) {
	id, ok := aiPathID(w, r)
	if !ok {
		return
	}
	ctx, cancel := h.background.replyTime(r)
	defer cancel()
	if run := h.runs.get(id); run != nil {
		run.cancel(errAIStopped)
		select {
		case <-run.finished:
		case <-ctx.Done():
		}
	} else if _, err := h.st.GetAIAnswer(ctx, id); err != nil {
		writeAIFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// aiTitle is the question on one line, cut at the last word that fits.
func aiTitle(question string) string {
	line := []rune(strings.Join(strings.Fields(question), " "))
	if len(line) <= maxAITitleRunes {
		return string(line)
	}
	end := maxAITitleRunes
	for end > 0 && !unicode.IsSpace(line[end]) {
		end--
	}
	if end == 0 {
		end = maxAITitleRunes
	}
	return string(line[:end])
}

// basicPrompt is used until the prompt of package ai is wired in.
func basicPrompt(today time.Time) string {
	return "You answer questions about the owner's own health data. Today is " + formatDay(today) +
		". Use only values that the tools return. Say when data is missing. Never diagnose."
}
