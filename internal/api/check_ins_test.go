package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func checkInsMux(t *testing.T, keys auth.KeySet) (http.Handler, *store.Store) {
	t.Helper()
	st := testStore(t)
	handler := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	return handler, st
}

func getCheckIn(t *testing.T, handler http.Handler, keys auth.KeySet, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	signRequest(t, keys, "web", req, nil)
	return serve(handler, req)
}

func putCheckIn(t *testing.T, handler http.Handler, keys auth.KeySet, kid, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	raw := []byte(body)
	req := httptest.NewRequest(http.MethodPut, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	signRequest(t, keys, kid, req, raw)
	return serve(handler, req)
}

type checkInBody struct {
	DayKey     string  `json:"dayKey"`
	Score      *int    `json:"score"`
	AnsweredAt *string `json:"answeredAt"`
}

func TestCheckInsUnansweredSaveAndEdit(t *testing.T) {
	keys := testKeys()
	handler, _ := checkInsMux(t, keys)

	recorder := getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-06")
	if recorder.Code != http.StatusOK {
		t.Fatalf("empty status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var raw map[string]any
	decodeJSON(t, recorder, &raw)
	if len(raw) != 1 || raw["dayKey"] != "2026-12-06" {
		t.Fatalf("unanswered body = %v, want only dayKey", raw)
	}

	recorder = putCheckIn(t, handler, keys, "phone", "/api/check-ins/2026-12-06", `{"score":3}`)
	if recorder.Code != http.StatusNoContent || recorder.Body.Len() != 0 {
		t.Fatalf("save status = %d body = %q", recorder.Code, recorder.Body.String())
	}

	recorder = getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-06")
	var first checkInBody
	decodeJSON(t, recorder, &first)
	if first.DayKey != "2026-12-06" || first.Score == nil || *first.Score != 3 || first.AnsweredAt == nil {
		t.Fatalf("saved check-in = %+v", first)
	}
	firstAnsweredAt, err := time.Parse(time.RFC3339, *first.AnsweredAt)
	if err != nil || firstAnsweredAt.Location() != time.UTC {
		t.Fatalf("answeredAt = %q, want RFC3339 UTC", *first.AnsweredAt)
	}

	recorder = putCheckIn(t, handler, keys, "phone", "/api/check-ins/2026-12-06", `{"score":3}`)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("repeat status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	recorder = getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-06")
	var repeated checkInBody
	decodeJSON(t, recorder, &repeated)
	if repeated.Score == nil || *repeated.Score != 3 || repeated.AnsweredAt == nil ||
		*repeated.AnsweredAt != *first.AnsweredAt {
		t.Fatalf("repeated check-in = %+v, want answeredAt %q kept", repeated, *first.AnsweredAt)
	}

	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(1100 * time.Millisecond)))
	recorder = putCheckIn(t, handler, keys, "phone", "/api/check-ins/2026-12-06", `{"score":4}`)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("edit status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	recorder = getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-06")
	var edited checkInBody
	decodeJSON(t, recorder, &edited)
	if edited.Score == nil || *edited.Score != 4 || edited.AnsweredAt == nil || *edited.AnsweredAt == *first.AnsweredAt {
		t.Fatalf("edited check-in = %+v, want score 4 and a new answeredAt", edited)
	}

	recorder = getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-07")
	raw = nil
	decodeJSON(t, recorder, &raw)
	if len(raw) != 1 || raw["dayKey"] != "2026-12-07" {
		t.Fatalf("next day body = %v, want only dayKey", raw)
	}
}

func TestCheckInsRejectBadScoresDatesAndWebWrites(t *testing.T) {
	keys := testKeys()
	handler, _ := checkInsMux(t, keys)

	recorder := putCheckIn(t, handler, keys, "phone", "/api/check-ins/2026-12-06", `{"score":3}`)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("seed status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	recorder = getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-06")
	var before checkInBody
	decodeJSON(t, recorder, &before)
	if before.AnsweredAt == nil {
		t.Fatal("seed answeredAt is missing")
	}

	for _, body := range []string{
		`{"score":0}`,
		`{"score":6}`,
		`{"score":2.5}`,
		`{"score":"3"}`,
		`{"score":null}`,
		`{}`,
		`{"score":3,"extra":1}`,
		`not json`,
	} {
		recorder = putCheckIn(t, handler, keys, "phone", "/api/check-ins/2026-12-06", body)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body = %s", body, recorder.Code, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != "invalid_body" {
			t.Fatalf("%s code = %q", body, code)
		}
	}

	for _, target := range []string{
		"/api/check-ins/2026-02-30",
		"/api/check-ins/2026-12-6",
		"/api/check-ins/nope",
	} {
		recorder = putCheckIn(t, handler, keys, "phone", target, `{"score":5}`)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body = %s", target, recorder.Code, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != "invalid_date" {
			t.Fatalf("%s code = %q", target, code)
		}
	}
	for _, target := range []string{
		"/api/check-ins?date=2026-13-01",
		"/api/check-ins?date=nope",
		"/api/check-ins?date=2026-12-06&date=2026-12-07",
	} {
		recorder = getCheckIn(t, handler, keys, target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d body = %s", target, recorder.Code, recorder.Body.String())
		}
		if code := errorCode(t, recorder); code != "invalid_date" {
			t.Fatalf("%s code = %q", target, code)
		}
	}

	recorder = putCheckIn(t, handler, keys, "web", "/api/check-ins/2026-12-08", `{"score":5}`)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("web write status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if code := errorCode(t, recorder); code != "forbidden" {
		t.Fatalf("web write code = %q", code)
	}

	recorder = getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-06")
	var after checkInBody
	decodeJSON(t, recorder, &after)
	if after.Score == nil || *after.Score != 3 || after.AnsweredAt == nil || *after.AnsweredAt != *before.AnsweredAt {
		t.Fatalf("rejected writes changed the saved check-in: %+v", after)
	}
	recorder = getCheckIn(t, handler, keys, "/api/check-ins?date=2026-12-08")
	var webDay map[string]any
	decodeJSON(t, recorder, &webDay)
	if len(webDay) != 1 {
		t.Fatalf("forbidden web write stored a check-in: %v", webDay)
	}
}
