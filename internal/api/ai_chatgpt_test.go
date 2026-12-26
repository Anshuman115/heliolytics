package api

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/chatgpt"
)

func chatgptRequest(mux http.Handler, method, path, body string, client auth.Client) *httptest.ResponseRecorder {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, "/api/ai/chatgpt"+path, nil)
	} else {
		req = httptest.NewRequest(method, "/api/ai/chatgpt"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	authorize(req, client)
	return serve(mux, req)
}

func TestChatGPTRoutesRefuseBadCalls(t *testing.T) {
	mux := newMux(offlineStore(t), testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})
	for _, call := range [][3]string{
		{http.MethodPost, "/start", `{"port":43123}`},
		{http.MethodPost, "/finish", `{"attemptId":"a","query":"state=b"}`},
		{http.MethodDelete, "", ""},
	} {
		if recorder := chatgptRequest(mux, call[0], call[1], call[2], auth.ClientDashboard); recorder.Code != http.StatusForbidden {
			t.Errorf("dashboard %s %s = %d", call[0], call[1], recorder.Code)
		}
	}
	for _, call := range [][2]string{
		{"/start", `{}`}, {"/start", `{"port":1023}`}, {"/start", `{"port":65536}`}, {"/start", `{"port":"43123"}`},
		{"/start", `{"port":43123,"host":"example.com"}`},
		{"/finish", `{"attemptId":"a"}`}, {"/finish", `{"attemptId":"","query":"state=b"}`}, {"/finish", `{"attemptId":"a","query":null}`},
	} {
		recorder := chatgptRequest(mux, http.MethodPost, call[0], call[1], auth.ClientApp)
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_body" {
			t.Errorf("%s %s = %d %s", call[0], call[1], recorder.Code, recorder.Body.String())
		}
	}
}

func TestChatGPTRefusalIsControlledAndNotLogged(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	mux := newMux(testStore(t), testConfig(), (&stubIngest{}).run, (&stubProfile{}).update, fakeDevices{})

	recorder := chatgptRequest(mux, http.MethodPost, "/start", `{"port":43123}`, auth.ClientApp)
	var attempt chatgpt.Attempt
	decodeJSON(t, recorder, &attempt)
	page, err := url.Parse(attempt.AuthorizeURL)
	if err != nil || recorder.Code != http.StatusOK || page.Host != "auth.openai.com" || attempt.RedirectPath != "/auth/callback" {
		t.Fatalf("start = %d %+v", recorder.Code, attempt)
	}

	state := page.Query().Get("state")
	body := `{"attemptId":"` + attempt.ID + `","query":"error=access_denied&error_description=private-text&state=` + state + `"}`
	recorder = chatgptRequest(mux, http.MethodPost, "/finish", body, auth.ClientApp)
	if recorder.Code != http.StatusUnprocessableEntity || errorCode(t, recorder) != "ai_sign_in_needed" {
		t.Fatalf("finish = %d %s", recorder.Code, recorder.Body.String())
	}
	for _, private := range []string{state, "private-text", attempt.ID} {
		if strings.Contains(logged.String(), private) {
			t.Errorf("the log holds %q", private)
		}
	}
	if recorder = chatgptRequest(mux, http.MethodDelete, "", "", auth.ClientApp); recorder.Code != http.StatusNoContent {
		t.Fatalf("sign-out = %d %s", recorder.Code, recorder.Body.String())
	}
}
