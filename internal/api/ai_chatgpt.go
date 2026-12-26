package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/chatgpt"
	"github.com/Anshuman115/heliolytics/internal/middleware"
)

const (
	maxChatGPTBody int64 = 16 << 10
	minUserPort          = 1024
	maxPort              = 65535
)

type chatgptHandler struct{ client *chatgpt.Client }

type chatgptCallback struct {
	attemptID string
	query     string
}

type chatgptAccount struct {
	Email *string `json:"email"`
}

func (h *chatgptHandler) routes() map[string]map[string]routeEntry {
	return map[string]map[string]routeEntry{
		"/api/ai/chatgpt": {
			http.MethodDelete: {protected: true, only: auth.ClientApp, handler: http.HandlerFunc(h.signOut)},
		},
		"/api/ai/chatgpt/start": {
			http.MethodPost: {protected: true, only: auth.ClientApp, maxBody: maxChatGPTBody, quickBody: true,
				prepare: prepareChatGPTStart, handler: http.HandlerFunc(h.start)},
		},
		"/api/ai/chatgpt/finish": {
			http.MethodPost: {protected: true, only: auth.ClientApp, maxBody: maxChatGPTBody, quickBody: true,
				prepare: prepareChatGPTFinish, handler: http.HandlerFunc(h.finish)},
		},
	}
}

func prepareChatGPTStart(_ *http.Request, body []byte) (any, error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	var port int
	if len(fields) != 1 || json.Unmarshal(fields["port"], &port) != nil || port < minUserPort || port > maxPort {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	return port, nil
}

func prepareChatGPTFinish(_ *http.Request, body []byte) (any, error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	var callback chatgptCallback
	if len(fields) != 2 ||
		json.Unmarshal(fields["attemptId"], &callback.attemptID) != nil ||
		json.Unmarshal(fields["query"], &callback.query) != nil ||
		callback.attemptID == "" || callback.query == "" {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	return callback, nil
}

func (h *chatgptHandler) start(w http.ResponseWriter, r *http.Request) {
	attempt, err := h.client.Start(r.Context(), middleware.Payload(r).(int))
	if err != nil {
		writeStoreFailure(w, "/api/ai/chatgpt/start", err, "")
		return
	}
	writeJSON(w, http.StatusOK, attempt)
}

func (h *chatgptHandler) finish(w http.ResponseWriter, r *http.Request) {
	const route = "/api/ai/chatgpt/finish"
	callback := middleware.Payload(r).(chatgptCallback)
	email, err := h.client.Finish(r.Context(), callback.attemptID, callback.query)
	if failure, ok := errors.AsType[*ai.Failure](err); ok {
		log.Printf("route=%s code=%s: %v", route, failure.Code, failure.Cause)
		middleware.WriteCode(w, http.StatusUnprocessableEntity, failure.Code)
		return
	}
	if err != nil {
		writeStoreFailure(w, route, err, "")
		return
	}
	writeJSON(w, http.StatusOK, chatgptAccount{Email: optionalString(email)})
}

func (h *chatgptHandler) signOut(w http.ResponseWriter, r *http.Request) {
	if err := h.client.SignOut(r.Context()); err != nil {
		writeStoreFailure(w, "/api/ai/chatgpt", err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
