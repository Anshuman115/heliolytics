package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
)

func TestServeStopsWithAnOpenAnswerAndStream(t *testing.T) {
	t.Setenv("ADDR", "127.0.0.1:0")
	t.Setenv("DATABASE_URL", testutil.NewDB(t))
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.New(t.Context(), cfg.DBURL)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	token, hash := auth.NewToken()
	if err := st.AddDevice(t.Context(), "Pixel 9", auth.ClientApp, hash); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stderr syncBuffer
	exited := make(chan int, 1)
	go func() { exited <- serve(ctx, cfg, newLogger(&stderr)) }()
	awaitText(t, &stderr, "api listening on")
	_, address, _ := strings.Cut(stderr.String(), "api listening on ")
	address = "http://" + strings.Fields(address)[0]

	call := func(method, path, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, address+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = response.Body.Close() })
		if response.StatusCode/100 != 2 {
			raw, _ := io.ReadAll(response.Body)
			t.Fatalf("%s %s = %d %s", method, path, response.StatusCode, raw)
		}
		return response
	}
	service := testutil.NewAIService(t, func([]testutil.AIMessage) testutil.AIReply {
		return testutil.AIReply{Text: "Hello", Hang: true}
	})
	var saved struct{ Saved bool }
	response := call(http.MethodPut, "/api/ai/settings",
		`{"service":"custom","baseUrl":"`+service+`","model":"m","key":"sk-test-key-0001"}`)
	if err := json.NewDecoder(response.Body).Decode(&saved); err != nil || !saved.Saved {
		t.Fatalf("saved = %v, err = %v", saved, err)
	}
	var started struct{ AnswerID string }
	if err := json.NewDecoder(call(http.MethodPost, "/api/ai/chats", `{"text":"Hi"}`).Body).Decode(&started); err != nil {
		t.Fatal(err)
	}
	stream := bufio.NewReader(call(http.MethodGet, "/api/ai/messages/"+started.AnswerID+"/stream", "").Body)
	for line := ""; !strings.Contains(line, "Hello"); {
		if line, err = stream.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}

	cancel()
	select {
	case code := <-exited:
		if code != 0 {
			t.Fatalf("exit = %d, log = %s", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an open answer held up the shutdown")
	}
	if _, err := io.ReadAll(stream); err != nil {
		t.Fatalf("the stream did not end cleanly: %v", err)
	}
	answer, err := st.GetAIAnswer(t.Context(), started.AnswerID)
	if err != nil || answer.Status != store.AIFailed || *answer.Error != "ai_interrupted" || answer.Text != "Hello" {
		t.Fatalf("answer = %+v, err = %v", answer, err)
	}
}
