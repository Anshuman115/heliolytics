package integration

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/testutil"
)

func TestAskWithAJournalLookup(t *testing.T) {
	s := newStack(t)
	want := func(client auth.Client, method, path, body string, status int) string {
		t.Helper()
		contentType := ""
		if body != "" {
			contentType = "application/json"
		}
		rec := s.serve(s.newRequest(t, client, method, path, "", []byte(body), contentType))
		if rec.Code != status {
			t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body.String(), status)
		}
		return rec.Body.String()
	}
	service := testutil.NewAIService(t, func(messages []testutil.AIMessage) testutil.AIReply {
		last := messages[len(messages)-1]
		if last.Role != "tool" {
			return testutil.AIReply{Tool: "get_journal", Args: `{"from":"2026-12-01","to":"2026-12-02"}`}
		}
		if !strings.Contains(last.Text(), "late dinner") {
			return testutil.AIReply{Text: "The tool did not return the note."}
		}
		return testutil.AIReply{Text: "You ate late on 1 December."}
	})

	want(appClient, http.MethodPut, "/api/journal/2026-12-01", `{"tags":["late_meal"],"text":"late dinner"}`, http.StatusOK)
	const key = "sk-integration-key-0001"
	saved := want(appClient, http.MethodPut, "/api/ai/settings",
		`{"service":"custom","baseUrl":"`+service+`","model":"test","key":"`+key+`"}`, http.StatusOK)
	if !strings.Contains(saved, `"saved":true`) || strings.Contains(saved, key) {
		t.Fatalf("settings = %s", saved)
	}
	var started struct{ ChatID, AnswerID string }
	if err := json.Unmarshal([]byte(want(appClient, http.MethodPost, "/api/ai/chats", `{"text":"When did I eat late?"}`,
		http.StatusAccepted)), &started); err != nil {
		t.Fatal(err)
	}
	stream := want(appClient, http.MethodGet, "/api/ai/messages/"+started.AnswerID+"/stream", "", http.StatusOK)
	_, done, _ := strings.Cut(stream, "event: done\n")
	const source = `"sources":[{"kind":"journal","label":"Journal, 1 to 2 Dec","from":"2026-12-01","to":"2026-12-02"`
	if !strings.Contains(done, `"status":"done"`) || !strings.Contains(done, "You ate late on 1 December.") || !strings.Contains(done, source) {
		t.Fatalf("stream = %s", stream)
	}
	chat := want(appClient, http.MethodGet, "/api/ai/chats/"+started.ChatID, "", http.StatusOK)
	if !strings.Contains(chat, "You ate late on 1 December.") || !strings.Contains(chat, `"label":"Journal, 1 to 2 Dec"`) {
		t.Fatalf("chat = %s", chat)
	}
	want(dashboardClient, http.MethodGet, "/api/ai/chats/"+started.ChatID, "", http.StatusForbidden)
	want(appClient, http.MethodDelete, "/api/ai/settings", "", http.StatusNoContent)
	want(appClient, http.MethodPost, "/api/ai/chats", `{"text":"And now?"}`, http.StatusConflict)
}
