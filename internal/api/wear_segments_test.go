package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type wearSegmentBody struct {
	Start string `json:"start"`
	End   string `json:"end"`
	State string `json:"state"`
}

type wearDayBody struct {
	DayKey       string            `json:"dayKey"`
	WornMin      *int              `json:"wornMin"`
	Partial      bool              `json:"partial"`
	ThresholdMin *int              `json:"thresholdMin"`
	Segments     []wearSegmentBody `json:"segments"`
}

type wearDaysBody struct {
	Days []wearDayBody `json:"days"`
}

func wearMux(t *testing.T, keys auth.KeySet) (http.Handler, *store.Store) {
	t.Helper()
	st := testStore(t)
	handler := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	return handler, st
}

func getWear(t *testing.T, handler http.Handler, keys auth.KeySet, kid, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	signRequest(t, keys, kid, req, nil)
	return serve(handler, req)
}

func seedWear(t *testing.T, st *store.Store, session string, rows map[time.Time]byte) {
	t.Helper()
	seedSession(t, st, session)
	for at, first := range rows {
		record := []byte{first, 0, 0, 0, 0, 0, 0, 0}
		seed(t, st, `INSERT INTO activity_minutes (sampled_at, raw_record, session_id, observed_at)
			VALUES ($1, $2, $3, $1)`, at, record, session)
	}
}

// wearRun seeds n consecutive minutes of one first byte from start.
func wearRun(rows map[time.Time]byte, start time.Time, n int, first byte) {
	for i := range n {
		rows[start.Add(time.Duration(i)*time.Minute)] = first
	}
}

func TestWearSegmentsSingleDay(t *testing.T) {
	keys := testKeys()
	handler, st := wearMux(t, keys)
	rows := map[time.Time]byte{}
	day := time.Date(2026, time.December, 6, 0, 0, 0, 0, health.IST)
	wearRun(rows, day.Add(6*time.Hour+40*time.Minute), 330, 0x70)
	wearRun(rows, day.Add(12*time.Hour+10*time.Minute), 50, 0x76)
	wearRun(rows, day.Add(13*time.Hour), 240, 0x73)
	seedWear(t, st, "wear-day", rows)

	recorder := getWear(t, handler, keys, "web", "/api/wear-segments?date=2026-12-06")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body wearDayBody
	decodeJSON(t, recorder, &body)
	if body.DayKey != "2026-12-06" || body.WornMin == nil || *body.WornMin != 330 {
		t.Fatalf("dayKey = %q wornMin = %v", body.DayKey, body.WornMin)
	}
	if !body.Partial || body.ThresholdMin == nil || *body.ThresholdMin != 600 {
		t.Fatalf("partial = %v thresholdMin = %v", body.Partial, body.ThresholdMin)
	}
	want := []wearSegmentBody{
		{Start: "06:40", End: "12:10", State: "worn"},
		{Start: "12:10", End: "13:00", State: "charging"},
		{Start: "13:00", End: "17:00", State: "off"},
	}
	if len(body.Segments) != len(want) {
		t.Fatalf("segments = %+v, want %+v", body.Segments, want)
	}
	for i := range want {
		if body.Segments[i] != want[i] {
			t.Fatalf("segment %d = %+v, want %+v", i, body.Segments[i], want[i])
		}
	}
}

func TestWearSegmentsEmptyDayIsExact(t *testing.T) {
	keys := testKeys()
	handler, _ := wearMux(t, keys)
	recorder := getWear(t, handler, keys, "web", "/api/wear-segments?date=2026-11-05")
	var body wearDayBody
	decodeJSON(t, recorder, &body)
	if body.DayKey != "2026-11-05" || body.WornMin != nil || !body.Partial ||
		body.ThresholdMin == nil || *body.ThresholdMin != 600 {
		t.Fatalf("empty day = %+v", body)
	}
	if body.Segments == nil || len(body.Segments) != 0 {
		t.Fatalf("segments = %v, want []", body.Segments)
	}
}

func TestWearSegmentsRangeOldestFirst(t *testing.T) {
	keys := testKeys()
	handler, st := wearMux(t, keys)
	rows := map[time.Time]byte{}
	wearRun(rows, time.Date(2026, time.December, 4, 9, 0, 0, 0, health.IST), 10, 0x70)
	wearRun(rows, time.Date(2026, time.December, 6, 9, 0, 0, 0, health.IST), 20, 0x73)
	seedWear(t, st, "wear-range", rows)

	recorder := getWear(t, handler, keys, "web", "/api/wear-segments?from=2026-12-04&to=2026-12-06")
	var body wearDaysBody
	decodeJSON(t, recorder, &body)
	if len(body.Days) != 3 {
		t.Fatalf("days = %+v, want three", body.Days)
	}
	if body.Days[0].DayKey != "2026-12-04" || body.Days[1].DayKey != "2026-12-05" || body.Days[2].DayKey != "2026-12-06" {
		t.Fatalf("day order = %s %s %s", body.Days[0].DayKey, body.Days[1].DayKey, body.Days[2].DayKey)
	}
	if body.Days[0].WornMin == nil || *body.Days[0].WornMin != 10 {
		t.Fatalf("first wornMin = %v", body.Days[0].WornMin)
	}
	if body.Days[1].WornMin != nil {
		t.Fatalf("absent day wornMin = %v, want null", body.Days[1].WornMin)
	}
	if body.Days[2].WornMin == nil || *body.Days[2].WornMin != 0 {
		t.Fatalf("all off wornMin = %v, want 0", body.Days[2].WornMin)
	}
}

func TestWearSegmentsRangeCap(t *testing.T) {
	keys := testKeys()
	handler, _ := wearMux(t, keys)
	ok := getWear(t, handler, keys, "web", "/api/wear-segments?from=2026-11-01&to=2026-12-01")
	if ok.Code != http.StatusOK {
		t.Fatalf("31 days status = %d", ok.Code)
	}
	var body wearDaysBody
	decodeJSON(t, ok, &body)
	if len(body.Days) != 31 {
		t.Fatalf("31-day range days = %d", len(body.Days))
	}
	over := getWear(t, handler, keys, "web", "/api/wear-segments?from=2026-11-01&to=2026-12-02")
	if over.Code != http.StatusBadRequest || errorCode(t, over) != "range_too_large" {
		t.Fatalf("32 days status = %d code = %q", over.Code, errorCode(t, over))
	}
}

func TestWearSegmentsInvalidParameters(t *testing.T) {
	keys := testKeys()
	handler, _ := wearMux(t, keys)
	cases := []struct {
		target string
		code   string
	}{
		{"/api/wear-segments?date=2026-13-01", "invalid_date"},
		{"/api/wear-segments?date=nope", "invalid_date"},
		{"/api/wear-segments?date=2026-12-06&date=2026-12-07", "invalid_date"},
		{"/api/wear-segments?date=2026-12-06&from=2026-12-01", "invalid_date"},
		{"/api/wear-segments?from=2026-12-01", "invalid_date"},
		{"/api/wear-segments?to=2026-12-01", "invalid_date"},
		{"/api/wear-segments?from=2026-12-06&to=2026-12-01", "invalid_range"},
	}
	for _, tc := range cases {
		recorder := getWear(t, handler, keys, "phone", tc.target)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d", tc.target, recorder.Code)
		}
		if code := errorCode(t, recorder); code != tc.code {
			t.Fatalf("%s code = %q, want %q", tc.target, code, tc.code)
		}
	}
}

func TestWearSegmentsRejectsBadSignature(t *testing.T) {
	keys := testKeys()
	handler, _ := wearMux(t, keys)
	req := httptest.NewRequest(http.MethodGet, "/api/wear-segments?date=2026-12-06", nil)
	signRequest(t, keys, "web", req, nil)
	req.Header.Set(auth.HeaderAuth, req.Header.Get(auth.HeaderAuth)+"00")
	recorder := serve(handler, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", recorder.Code)
	}
}

func TestWearSegmentsWrongMethod(t *testing.T) {
	handler, _ := wearMux(t, testKeys())
	recorder := serve(handler, httptest.NewRequest(http.MethodPost, "/api/wear-segments", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", recorder.Code)
	}
	if allow := recorder.Header().Get("Allow"); allow != http.MethodGet {
		t.Fatalf("allow = %q", allow)
	}
}

func TestWearSegmentsStoreFailureWritesOneResponse(t *testing.T) {
	keys := testKeys()
	handler := newMux(offlineStore(t), testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	for _, target := range []string{
		"/api/wear-segments?date=2026-12-06",
		"/api/wear-segments?from=2026-12-04&to=2026-12-06",
	} {
		t.Run(target, func(t *testing.T) {
			recorder := getWear(t, handler, keys, "web", target)
			if recorder.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			dec := json.NewDecoder(recorder.Body)
			var first map[string]any
			if err := dec.Decode(&first); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if dec.More() {
				t.Fatalf("trailing data after the error object: %s", recorder.Body.String())
			}
		})
	}
}
