package integration

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func breathingIntegrationRecord(belong, valid, refined uint32, score, dispCode, version, eventCount byte) []byte {
	raw := make([]byte, 2896)
	binary.LittleEndian.PutUint32(raw[0:], belong)
	binary.LittleEndian.PutUint32(raw[4:], valid)
	binary.LittleEndian.PutUint32(raw[8:], refined)
	raw[12], raw[13], raw[14], raw[15] = score, dispCode, version, eventCount
	for slot := range 240 {
		at := 16 + 12*slot
		binary.LittleEndian.PutUint32(raw[at:], uint32(2000+slot))
		binary.LittleEndian.PutUint32(raw[at+4:], uint32(-slot))
		binary.LittleEndian.PutUint32(raw[at+8:], uint32(300+slot))
	}
	return raw
}

type breathingRouteBand struct {
	Low  *float64 `json:"low"`
	High *float64 `json:"high"`
}

type breathingRouteNight struct {
	DayKey  string   `json:"dayKey"`
	PerHour *float64 `json:"perHour"`
}

type breathingRouteBody struct {
	DayKey  string                `json:"dayKey"`
	Events  *int                  `json:"events"`
	PerHour *float64              `json:"perHour"`
	Band    *breathingRouteBand   `json:"band"`
	Nights7 []breathingRouteNight `json:"nights7"`
	Reason  *string               `json:"reason"`
}

func decodeBreathingRoute(t *testing.T, recorder *httptest.ResponseRecorder) breathingRouteBody {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("breathing status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body breathingRouteBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode breathing: %v (%s)", err, recorder.Body.String())
	}
	return body
}

func TestBreathingUploadAndRoute(t *testing.T) {
	s := newStack(t)

	empty := decodeBreathingRoute(t, s.get(t, dashboardClient, "/api/breathing", "date=2026-06-22"))
	if empty.DayKey != "2026-06-22" || empty.Events != nil || empty.PerHour != nil ||
		empty.Band != nil || len(empty.Nights7) != 7 || empty.Reason == nil ||
		*empty.Reason != "no_night" {
		t.Fatalf("empty body = %s", s.get(t, dashboardClient, "/api/breathing", "date=2026-06-22").Body.String())
	}
	for i, night := range empty.Nights7 {
		if night.PerHour != nil || night.DayKey == "" {
			t.Fatalf("empty night %d = %+v", i, night)
		}
	}

	for _, query := range []string{"date=2026-13-01", "date=nope", "date=2026-06-22&date=2026-06-21"} {
		rec := s.get(t, dashboardClient, "/api/breathing", query)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("bad query %q = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/breathing", "", nil, ""))
	if wrong.Code != http.StatusMethodNotAllowed || wrong.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("wrong method = %d allow=%q", wrong.Code, wrong.Header().Get("Allow"))
	}
	if anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/breathing?date=2026-06-22")); anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}

	day, err := health.ParseDay("2026-06-22")
	if err != nil {
		t.Fatal(err)
	}
	sleepStart := day.Add(-2 * time.Hour)
	sleepEnd := sleepStart.Add(300 * time.Minute)
	sleep := sleepStagedRecord(t, day, sleepStart, sleepEnd, 80, []sleepTestStage{
		{from: sleepStart, to: sleepEnd, kind: 4},
	})
	record := breathingIntegrationRecord(1782066600, 18600, 77, 98, 1, 0, 4)
	started := time.Date(2026, 6, 21, 18, 0, 0, 0, time.UTC)
	catalog := []byte(`{"chunked":[
		{"code":"0x4A","status":"ok","cursor":"2026-06-23T00:00:00Z"},
		{"code":"0x48","status":"ok"}]}`)
	res := s.uploadOK(t, sessionPart(t, "breathing-upload", started, started.Add(12*time.Hour)), catalog,
		map[string][]byte{"0x4A": record, "0x48": sleep})
	part := res.Types["0x4A"]
	if !res.Complete || part.Status != "accepted" || part.Rows != 1 || part.DataThrough != nil {
		t.Fatalf("upload result = %+v", res)
	}

	coverage := s.get(t, dashboardClient, "/api/metrics/coverage", "")
	var cov struct {
		Types   map[string]*string `json:"types"`
		Cursors map[string]string  `json:"cursors"`
	}
	decodeRouteBody(t, coverage, &cov)
	if len(cov.Types) != len(health.MeasuredTypes) || cov.Cursors["0x4A"] != "2026-06-23T00:00:00Z" {
		t.Fatalf("coverage = %s", coverage.Body.String())
	}
	if _, present := cov.Types["0x4A"]; present {
		t.Fatal("0x4A must not be a measured coverage key")
	}

	wantNight := "1782066600:18600:77:98:1:0:4:false:2026-06-22"
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		if got := target.queryText(t, `SELECT extract(epoch FROM belong_time)::bigint || ':' || valid_time || ':' ||
			odi_refined || ':' || odi_score || ':' || odi_disp_code || ':' || version || ':' ||
			event_count || ':' || out_of_range || ':' || day_key::text FROM sleep_oxygen_nights`); got != wantNight {
			t.Fatalf("stored night = %s, want %s", got, wantNight)
		}
		if got := target.count(t, "sleep_oxygen_events"); got != 240 {
			t.Fatalf("events = %d, want 240", got)
		}
		if got := target.queryText(t, `SELECT od_time || ':' || od_value || ':' || od_duration FROM sleep_oxygen_events WHERE slot = 239`); got != "2239:-239:539" {
			t.Fatalf("slot 239 = %s", got)
		}
		body := decodeBreathingRoute(t, target.get(t, dashboardClient, "/api/breathing", "date=2026-06-22"))
		if body.DayKey != "2026-06-22" || body.Events == nil || *body.Events != 4 ||
			body.PerHour == nil || *body.PerHour != 0.8 || body.Band != nil ||
			body.Reason != nil || len(body.Nights7) != 7 {
			t.Fatalf("populated body = %+v", body)
		}
		last := body.Nights7[len(body.Nights7)-1]
		if last.DayKey != "2026-06-22" || last.PerHour == nil || *last.PerHour != 0.8 {
			t.Fatalf("last night = %+v", last)
		}
		for i := range len(body.Nights7) - 1 {
			if body.Nights7[i].PerHour != nil {
				t.Fatalf("missing night %d has a value: %+v", i, body.Nights7[i])
			}
		}
	}

	t.Run("truncated page rejects 0x4A and keeps raw bytes", func(t *testing.T) {
		partial := newStack(t)
		at := time.Date(2026, 6, 22, 0, 0, 0, 0, time.UTC)
		broken := append(breathingIntegrationRecord(1782066600, 18600, 77, 98, 1, 0, 4), 1, 2, 3, 4, 5)
		valid := respRecord(at, 22, 15)
		catalog := []byte(`{"chunked":[
			{"code":"0x4A","status":"ok","cursor":"2026-06-23T00:00:00Z","roundSegments":[{"byteOffset":0}]},
			{"code":"0x38","status":"ok","cursor":"2026-06-23T00:00:00Z"}]}`)
		res := partial.uploadOK(t, sessionPart(t, "breathing-partial", at, at.Add(time.Hour)), catalog,
			map[string][]byte{"0x4A": broken, "0x38": valid})
		bad, good := res.Types["0x4A"], res.Types["0x38"]
		if res.Complete || bad.Status != "partial" || bad.Rows != 0 || bad.DataThrough != nil ||
			!slices.Contains(bad.Warnings, "type_rejected key=0x4A reason=invalid_framing offset=2896") ||
			good.Status != "accepted" || good.Rows != 1 {
			t.Fatalf("upload = %+v", res)
		}
		if shared := partial.rawHex(t, "breathing-partial"); shared["0x4A"] != hex.EncodeToString(broken) ||
			shared["0x38"] != hex.EncodeToString(valid) {
			t.Fatalf("raw = %v", shared)
		}
		if partial.count(t, "sleep_oxygen_nights") != 0 || partial.count(t, "sleep_oxygen_events") != 0 ||
			partial.count(t, "resp_samples") != 1 || partial.count(t, "transfer_cursors") != 1 ||
			partial.countWhere(t, "transfer_cursors", "part_key = '0x38'") != 1 {
			t.Fatal("rejected type kept rows or cursor, or sibling was lost")
		}
	})
}
