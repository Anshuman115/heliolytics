package integration

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"
)

const strapDayQuery = "from=2026-10-16&to=2026-10-16"

var strapDay = time.Unix(1_792_094_400, 0).UTC()

func strapReply(updatedAt uint32, score byte) []byte {
	record := make([]byte, 44)
	binary.LittleEndian.PutUint32(record, uint32(strapDay.Unix()))
	binary.LittleEndian.PutUint32(record[4:], updatedAt)
	copy(record[8:], []byte{16, 4, 62, 66, 1, 4, 3, score, 0xFF, 0xFF, 89, 100, 86, 100})
	return append([]byte{9, 0, 1}, record...)
}

func strapServed(t *testing.T, s *stack) map[string]json.RawMessage {
	t.Helper()
	var body struct {
		Days []map[string]json.RawMessage `json:"days"`
	}
	decodeRouteBody(t, s.get(t, dashboardClient, "/api/daily-metrics", strapDayQuery), &body)
	if len(body.Days) != 1 {
		t.Fatalf("days = %v", body.Days)
	}
	return body.Days[0]
}

func strapUpload(t *testing.T, s *stack, id string, ended time.Time, raw []byte) {
	t.Helper()
	s.uploadOK(t, sessionPart(t, id, ended.Add(-time.Hour), ended), []byte(`{"chunked":[]}`),
		map[string][]byte{"ch0049_08": raw})
}

func TestStrapReadinessServedBesideOurReadiness(t *testing.T) {
	s := newStack(t)
	ended := strapDay.Add(12 * time.Hour)
	s.uploadOK(t, sessionPart(t, "strap-day", strapDay, ended),
		catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(strapDay.Add(8 * time.Hour))}),
		map[string][]byte{"0x01": activityMinute(75, 4)})
	before := strapServed(t, s)
	if string(before["strapReadiness"]) != "null" {
		t.Fatalf("strapReadiness = %s", before["strapReadiness"])
	}

	raw := strapReply(100, 91)
	strapUpload(t, s, "strap-score", ended.Add(time.Hour), raw)
	want := `{"dayKey":"2026-10-16","score":91,"sleepHrvMs":62,"sleepRhrBpm":66,` +
		`"components":{"hrv":89,"skinTemp":100,"restingHr":86,"breathing":100}}`
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		day := strapServed(t, target)
		if string(day["strapReadiness"]) != want {
			t.Fatalf("strapReadiness = %s", day["strapReadiness"])
		}
		if string(day["readiness"]) != string(before["readiness"]) || string(day["verdict"]) != string(before["verdict"]) {
			t.Fatalf("readiness = %s verdict = %s, want %s %s",
				day["readiness"], day["verdict"], before["readiness"], before["verdict"])
		}
	}
	if s.count(t, "coverage") == 0 || s.countWhere(t, "coverage", "type_code = 'ch0049_08'") != 0 {
		t.Fatal("strap readiness must not be a measured coverage key")
	}

	if wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/daily-metrics", "", nil, "")); wrong.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method = %d", wrong.Code)
	}
	if bad := s.get(t, dashboardClient, "/api/daily-metrics", "from=nope&to=2026-10-16"); bad.Code != http.StatusBadRequest {
		t.Fatalf("bad input = %d", bad.Code)
	}
}

func TestStrapReadinessRevisionsKeepTheLatestUpdate(t *testing.T) {
	ended := strapDay.Add(12 * time.Hour)
	older, newer := strapReply(100, 70), strapReply(200, 91)
	for name, order := range map[string][][]byte{"older first": {older, newer}, "newer first": {newer, older}} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			strapUpload(t, s, "first", ended, order[0])
			strapUpload(t, s, "second", ended.Add(time.Hour), order[1])
			strapUpload(t, s, "first", ended, order[0])
			strapUpload(t, s, "high", ended.Add(2*time.Hour), strapReply(300, 101))
			for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
				if got := target.queryText(t, `SELECT string_agg(score::text || ':' || out_of_range::text, ','
					ORDER BY out_of_range) FROM strap_readiness`); got != "91:false,101:true" {
					t.Fatalf("rows = %q", got)
				}
			}
		})
	}
}

func TestStrapReadinessEmptyAndTruncatedReplies(t *testing.T) {
	s := newStack(t)
	at := strapDay.Add(12 * time.Hour)
	empty := s.uploadOK(t, sessionPart(t, "strap-empty", at, at), []byte(`{"chunked":[]}`),
		map[string][]byte{"ch0049_08": {9, 2, 0}})
	if part := empty.Types["ch0049_08"]; !empty.Complete || part.Status != "accepted" || part.Rows != 0 || len(part.Warnings) != 0 {
		t.Fatalf("status 2 = %+v", empty)
	}
	truncated := strapReply(100, 91)[:46]
	res := s.uploadOK(t, sessionPart(t, "strap-short", at, at.Add(time.Hour)), []byte(`{"chunked":[]}`),
		map[string][]byte{"ch0049_08": truncated})
	if part := res.Types["ch0049_08"]; res.Complete || part.Status != "partial" ||
		!slices.Contains(part.Warnings, "type_rejected key=ch0049_08 reason=invalid_framing offset=3") {
		t.Fatalf("truncated = %+v", res)
	}
	if s.count(t, "strap_readiness") != 0 || len(s.rawHex(t, "strap-short")) != 1 {
		t.Fatal("expected no rows and the raw part kept")
	}
}
