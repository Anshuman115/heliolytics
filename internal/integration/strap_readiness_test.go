package integration

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/schema"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/jackc/pgx/v5"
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
		(scored_at, strap_updated_at, sleep_hrv_ms, sleep_rhr_bpm, score, session_id, observed_at)
		VALUES ('%[1]s'::timestamp AT TIME ZONE 'Asia/Kolkata', 1, 60, 55, %[2]d, 'strap-seed', '%[1]s'::timestamptz)`, day, score))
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

// strapReplyNoHRV is a reply whose night had no HRV value or HRV sub-score.
func strapReplyNoHRV(updatedAt uint32, score byte) []byte {
	raw := strapReplyParts(updatedAt, score, 0xFF, 100, 86, 100)
	raw[3+10] = 0xFF
	return raw
}

const strapWithoutHRV = `{"dayKey":"2026-10-16","score":91,"sleepHrvMs":null,"sleepRhrBpm":66,` +
	`"components":{"hrv":null,"skinTemp":100,"restingHr":86,"breathing":100},"holdingBack":[]}`

func TestStrapScoreWithoutHRV(t *testing.T) {
	ended := strapDay.Add(12 * time.Hour)
	older, newer := strapReply(100, 70), strapReplyNoHRV(200, 91)
	for name, order := range map[string][][]byte{"alone": {newer}, "older first": {older, newer}, "newer first": {newer, older}} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			for i, raw := range order {
				strapUpload(t, s, fmt.Sprint("upload-", i), ended.Add(time.Duration(i)*time.Hour), raw)
			}
			strapUpload(t, s, "high", ended.Add(2*time.Hour), strapReplyNoHRV(300, 101))
			for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
				day := strapServed(t, target)
				if string(day["strapReadiness"]) != strapWithoutHRV || string(day["readiness"]) != "91" {
					t.Fatalf("strapReadiness = %s readiness = %s", day["strapReadiness"], day["readiness"])
				}
			}
		})
	}
}

func TestAveragesSkipTheMissingHRV(t *testing.T) {
	s := newStack(t)
	strapUpload(t, s, "no-hrv", strapDay.Add(12*time.Hour), strapReplyNoHRV(100, 91))
	seedStrapScore(t, s, "2026-10-14", 71)
	seedStrapScore(t, s, "2026-10-15", 81)
	execute(t, s, `INSERT INTO daily_metrics (day_key, hrv_rmssd_ms)
		VALUES ('2026-10-14', 40), ('2026-10-15', 60)`)

	for metric, want := range map[string]float64{"hrv": 50, "readiness": 81} {
		_, _, trend := getYearTrend(t, s, metric, "range=year&to=2026-10-18")
		if p := trend.Points[0]; p.Avg == nil || *p.Avg != want {
			t.Fatalf("%s week = %+v", metric, p)
		}
	}
}

// A database that stored the row as flagged before 255 meant unset.
func TestStrapRowFlaggedBeforeTheUpgradeIsReplacedOnReread(t *testing.T) {
	dsn := testutil.NewEmptyDB(t)
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	applyMigrationsBefore(t, conn, "_readiness_without_hrv.sql")
	raw := strapReplyNoHRV(100, 91)
	at := strapDay.Add(12 * time.Hour)
	if _, err := conn.Exec(t.Context(), `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('old', '02:00:00:00:00:01', $1, $1, '{"chunked":[]}'::jsonb)`, at); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(t.Context(), `INSERT INTO strap_readiness (scored_at, strap_updated_at,
		sleep_hrv_ms, sleep_rhr_bpm, score, skin_temp_score, resting_hr_score, breathing_score,
		out_of_range, session_id, observed_at)
		VALUES ($1, 100, 255, 66, 91, 100, 86, 100, true, 'old', $2)`, strapDay, at); err != nil {
		t.Fatal(err)
	}
	if _, err := schema.Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}

	s := stackOn(t, openStore(t, dsn), dsn)
	if before := s.get(t, dashboardClient, "/api/daily-metrics", strapDayQuery).Body.String(); !strings.Contains(before, `"days":[]`) {
		t.Fatalf("flagged row served = %s", before)
	}
	for range 2 {
		strapUpload(t, s, "reread", at.Add(time.Hour), raw)
		if day := strapServed(t, s); string(day["strapReadiness"]) != strapWithoutHRV {
			t.Fatalf("strapReadiness = %s", day["strapReadiness"])
		}
	}
	if n := s.countWhere(t, "strap_readiness", "NOT out_of_range"); n != 1 {
		t.Fatalf("served rows = %d", n)
	}
}

// applyMigrationsBefore leaves conn at the schema that precedes the named file.
func applyMigrationsBefore(t *testing.T, conn *pgx.Conn, suffix string) {
	t.Helper()
	files, err := filepath.Glob("../schema/migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(t.Context(), `CREATE TABLE schema_versions (
		version INT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	for i, file := range files {
		if strings.HasSuffix(file, suffix) {
			return
		}
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(t.Context(), string(content)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if _, err := conn.Exec(t.Context(), "INSERT INTO schema_versions (version) VALUES ($1)", i+1); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatalf("no migration ends in %s", suffix)
}
