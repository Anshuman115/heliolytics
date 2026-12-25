package integration

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"
)

const strapDayQuery = "from=2026-10-16&to=2026-10-16"

var strapDay = time.Unix(1_792_094_400, 0).UTC()

// seedStrapScore stores one strap score for an IST day.
func seedStrapScore(t *testing.T, s *stack, day string, score int) {
	t.Helper()
	execute(t, s, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('strap-seed', '02:00:00:00:00:01', '2026-01-01T00:00:00Z', '2026-01-02T00:00:00Z', '{"chunked":[]}'::jsonb)
		ON CONFLICT DO NOTHING`)
	execute(t, s, fmt.Sprintf(`INSERT INTO strap_readiness
		(scored_at, strap_updated_at, tz_quarter_hours, status, sleep_hrv_ms, sleep_rhr_bpm, insight_id,
		 algorithm_major, algorithm_minor, score, tail, session_id, observed_at)
		VALUES ('%[1]s'::timestamp AT TIME ZONE 'Asia/Kolkata', 1, 22, 0, 60, 55, 1, 4, 3, %[2]d,
			decode(repeat('00', 22), 'hex'), 'strap-seed', '%[1]s'::timestamptz)`, day, score))
}

func strapReply(updatedAt uint32, score byte) []byte {
	return strapReplyParts(updatedAt, score, 89, 100, 86, 100)
}

func strapReplyParts(updatedAt uint32, score, hrv, skinTemp, restingHr, breathing byte) []byte {
	record := make([]byte, 44)
	binary.LittleEndian.PutUint32(record, uint32(strapDay.Unix()))
	binary.LittleEndian.PutUint32(record[4:], updatedAt)
	copy(record[8:], []byte{16, 4, 62, 66, 1, 4, 3, score, 0xFF, 0xFF, hrv, skinTemp, restingHr, breathing})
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

func TestStrapScoreIsTheReadiness(t *testing.T) {
	s := newStack(t)
	ended := strapDay.Add(12 * time.Hour)
	s.uploadOK(t, sessionPart(t, "strap-day", strapDay, ended),
		catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(strapDay.Add(8 * time.Hour))}),
		map[string][]byte{"0x01": activityMinute(75, 4)})
	before := strapServed(t, s)
	if string(before["strapReadiness"]) != "null" || string(before["readiness"]) != "null" ||
		string(before["verdict"]) != "null" || string(before["readinessStatus"]) != `"no_data"` ||
		string(before["steps"]) == "null" {
		t.Fatalf("day without a strap score = %v", before)
	}

	raw := strapReply(100, 91)
	strapUpload(t, s, "strap-score", ended.Add(time.Hour), raw)
	want := `{"dayKey":"2026-10-16","score":91,"sleepHrvMs":62,"sleepRhrBpm":66,` +
		`"components":{"hrv":89,"skinTemp":100,"restingHr":86,"breathing":100},"holdingBack":[]}`
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		day := strapServed(t, target)
		if string(day["strapReadiness"]) != want {
			t.Fatalf("strapReadiness = %s", day["strapReadiness"])
		}
		if string(day["readiness"]) != "91" || string(day["verdict"]) != `"Push"` ||
			string(day["readinessBand"]) != `"good"` || string(day["readinessStatus"]) != `"scored"` {
			t.Fatalf("readiness = %s verdict = %s band = %s status = %s",
				day["readiness"], day["verdict"], day["readinessBand"], day["readinessStatus"])
		}
		if string(day["trainingLoad"]) != string(before["trainingLoad"]) || string(day["steps"]) != string(before["steps"]) {
			t.Fatal("the strap score changed another value of the day")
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

func TestStrapScoreWithoutMeasurementsIsStillADay(t *testing.T) {
	s := newStack(t)
	strapUpload(t, s, "strap-only", strapDay.Add(12*time.Hour), strapReplyParts(100, 72, 59, 0xFF, 60, 12))
	if s.count(t, "daily_metrics") != 0 {
		t.Fatal("a strap score created a daily row")
	}
	day := strapServed(t, s)
	for key, want := range map[string]string{
		"readiness": "72", "verdict": `"Easy"`, "readinessBand": `"fair"`, "readinessStatus": `"scored"`,
		"steps": "null", "restingHr": "null", "trainingLoad": "null",
		"readinessComponents": `{"status":"scored","baselineNights":0,"components":[],"flags":[]}`,
	} {
		if string(day[key]) != want {
			t.Fatalf("%s = %s, want %s", key, day[key], want)
		}
	}
	var strap struct {
		HoldingBack []string `json:"holdingBack"`
	}
	if err := json.Unmarshal(day["strapReadiness"], &strap); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(strap.HoldingBack, []string{"hrv", "breathing"}) {
		t.Fatalf("holdingBack = %v", strap.HoldingBack)
	}

	var next recoveryBaselineBody
	seedReadinessDay(t, s, "2026-10-17", nil, `{}`)
	decodeRouteBody(t, s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-10-17&to=2026-10-17"), &next)
	if got := next.Days[0].RecoveryBaseline; got.NightsScored != 1 || *got.Average != 72 {
		t.Fatalf("recoveryBaseline = %+v", got)
	}
	_, _, trend := getYearTrend(t, s, "readiness", "range=year&to=2026-10-18")
	if p := trend.Points[0]; p.Avg == nil || *p.Avg != 72 || trend.Counts.Fair != 1 {
		t.Fatalf("trend week = %+v counts = %+v", p, trend.Counts)
	}

	var week struct {
		Days []struct {
			DayKey   string `json:"dayKey"`
			Recorded bool   `json:"recorded"`
		} `json:"days"`
	}
	decodeRouteBody(t, s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-10-12"), &week)
	for _, d := range week.Days {
		if d.Recorded != (d.DayKey == "2026-10-17") {
			t.Fatalf("week summary day = %+v", d)
		}
	}
}

func TestStoredRowsOfTheOldScoreServeOnlyReadings(t *testing.T) {
	s := newStack(t)
	seedReadinessDay(t, s, "2026-10-16", nil, `{"status":"scored","score":80,"raw":80.2,"baselineNights":20,
		"components":[{"name":"hrv","value":50,"x":3.9,"center":3.8,"sd":0.1,"sdPersonal":0.1,"n":20,"z":1,
		"sub":75,"weight":0.3,"points":22.5,"nights":null,"chronic":null,"ratio":null,"dev":null}],
		"flags":["missing:load","low_coverage"]}`)
	execute(t, s, `UPDATE daily_metrics SET readiness = 80`)
	day := strapServed(t, s)
	if string(day["readiness"]) != "null" {
		t.Fatalf("readiness = %s, want null without a strap score", day["readiness"])
	}
	var readings struct {
		Status     string                       `json:"status"`
		Components []map[string]json.RawMessage `json:"components"`
		Flags      []string                     `json:"flags"`
	}
	if err := json.Unmarshal(day["readinessComponents"], &readings); err != nil {
		t.Fatal(err)
	}
	if readings.Status != "no_data" || !slices.Equal(readings.Flags, []string{"missing:load"}) || len(readings.Components) != 1 {
		t.Fatalf("readings = %+v", readings)
	}
	keys := slices.Sorted(maps.Keys(readings.Components[0]))
	want := []string{"center", "delta", "effect", "n", "name", "nights", "sd", "series7", "value", "x", "z"}
	if !slices.Equal(keys, want) {
		t.Fatalf("component keys = %v, want %v", keys, want)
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
