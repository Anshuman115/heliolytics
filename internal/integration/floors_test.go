package integration

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/ingest"
)

type floorsRouteHour struct {
	Hour   int `json:"hour"`
	Floors int `json:"floors"`
}

type floorsRouteTotal struct {
	DayKey         string `json:"dayKey"`
	Floors         int    `json:"floors"`
	Classification string `json:"classification"`
}

type floorsRouteBody struct {
	DayKey    string             `json:"dayKey"`
	Total     *int               `json:"total"`
	Goal      int                `json:"goal"`
	GoalMetAt *string            `json:"goalMetAt"`
	AsOfAt    *string            `json:"asOfAt"`
	Hourly    []floorsRouteHour  `json:"hourly"`
	Totals30  []floorsRouteTotal `json:"totals30"`
}

func decodeFloorsRoute(t *testing.T, recorder *httptest.ResponseRecorder) floorsRouteBody {
	t.Helper()
	var body floorsRouteBody
	decodeRouteBody(t, recorder, &body)
	return body
}

func floorsMinuteRecord(floors byte) []byte {
	raw := make([]byte, 12)
	raw[0] = 1
	raw[2] = floors
	binary.LittleEndian.PutUint16(raw[10:], uint16(floors)*100)
	return raw
}

func floorsBlankRecord() []byte {
	raw := make([]byte, 12)
	for i := range raw {
		raw[i] = 0xFF
	}
	return raw
}

func floorsCatalogJSON(t *testing.T, header time.Time, cursor string) []byte {
	t.Helper()
	cursorField := ""
	if cursor != "" {
		cursorField = fmt.Sprintf(`,"cursor":%q`, cursor)
	}
	return fmt.Appendf(nil, `{"chunked":[{"code":"0x58","status":"ok"%s,"roundSegments":[{"byteOffset":0,"headerTime":%q}]}]}`,
		cursorField, header.UTC().Format(time.RFC3339))
}

func uploadFloors(t *testing.T, s *stack, id string, header, ended time.Time, cursor string, records ...[]byte) ingest.Result {
	t.Helper()
	catalog := floorsCatalogJSON(t, header, cursor)
	return s.uploadOK(t, sessionPart(t, id, header.Add(-time.Hour), ended), catalog,
		map[string][]byte{"0x58": slices.Concat(records...)})
}

func TestFloorsRunningTotalBackfillAndGoalMetAt(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, time.November, 30)
	header := day.Add(6 * time.Hour)
	res := uploadFloors(t, s, "floors-main", header, time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC),
		"2026-12-01T00:00:00Z", floorsMinuteRecord(9), floorsMinuteRecord(1), floorsMinuteRecord(2))
	part := res.Types["0x58"]
	if !res.Complete || part.Status != "accepted" || part.Rows != 3 || part.DataThrough != nil {
		t.Fatalf("upload result = %+v", res)
	}

	coverage := s.get(t, dashboardClient, "/api/metrics/coverage", "")
	var cov struct {
		Types   map[string]*string `json:"types"`
		Cursors map[string]string  `json:"cursors"`
	}
	decodeRouteBody(t, coverage, &cov)
	if len(cov.Types) != len(health.MeasuredTypes) || cov.Cursors["0x58"] != "2026-12-01T00:00:00Z" {
		t.Fatalf("coverage = %s", coverage.Body.String())
	}
	if _, present := cov.Types["0x58"]; present {
		t.Fatal("0x58 must not be a measured coverage key")
	}

	body := decodeFloorsRoute(t, s.get(t, dashboardClient, "/api/floors", "date=2026-11-30"))
	if body.DayKey != "2026-11-30" || body.Goal != 10 || body.Total == nil || *body.Total != 12 {
		t.Fatalf("first body = %+v", body)
	}
	if body.GoalMetAt == nil || *body.GoalMetAt != "2026-11-30T00:31:00Z" ||
		body.AsOfAt == nil || *body.AsOfAt != "2026-11-30T00:32:00Z" {
		t.Fatalf("first crossing = %+v", body)
	}
	if len(body.Hourly) != 24 || body.Hourly[6].Hour != 6 || body.Hourly[6].Floors != 12 {
		t.Fatalf("first hourly = %+v", body.Hourly)
	}

	backfillHeader := day.Add(5*time.Hour + 50*time.Minute)
	uploadFloors(t, s, "floors-backfill", backfillHeader, time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC),
		"", floorsMinuteRecord(1))

	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		got := decodeFloorsRoute(t, target.get(t, dashboardClient, "/api/floors", "date=2026-11-30"))
		if got.Total == nil || *got.Total != 13 {
			t.Fatalf("backfilled total = %+v", got)
		}
		if got.GoalMetAt == nil || *got.GoalMetAt != "2026-11-30T00:30:00Z" ||
			got.AsOfAt == nil || *got.AsOfAt != "2026-11-30T00:32:00Z" {
			t.Fatalf("backfill crossing = %+v", got)
		}
		if len(got.Hourly) != 24 || got.Hourly[5].Floors != 1 || got.Hourly[6].Floors != 12 {
			t.Fatalf("backfill hourly = %+v", got.Hourly)
		}
		if len(got.Totals30) != 1 || got.Totals30[0] != (floorsRouteTotal{DayKey: "2026-11-30", Floors: 13, Classification: "met"}) {
			t.Fatalf("backfill totals30 = %+v", got.Totals30)
		}
	}
}

func TestFloorsBlankMinuteAndRejectedPage(t *testing.T) {
	t.Run("0xFF minute adds nothing", func(t *testing.T) {
		s := newStack(t)
		day := health.Day(2026, time.November, 30)
		header := day.Add(7 * time.Hour)
		uploadFloors(t, s, "floors-blank", header, header.Add(time.Hour), "",
			floorsMinuteRecord(5), floorsBlankRecord())
		body := decodeFloorsRoute(t, s.get(t, dashboardClient, "/api/floors", "date=2026-11-30"))
		if body.Total == nil || *body.Total != 5 || body.AsOfAt == nil || *body.AsOfAt != "2026-11-30T01:30:00Z" {
			t.Fatalf("blank day = %+v", body)
		}
		if len(body.Hourly) != 24 || body.Hourly[7].Floors != 5 {
			t.Fatalf("blank hourly = %+v", body.Hourly)
		}
		if n := s.countWhere(t, "activity_detail_minutes", "blank"); n != 1 {
			t.Fatalf("stored blank rows = %d, want 1", n)
		}
		if n := s.countWhere(t, "activity_detail_minutes", "NOT blank AND NOT out_of_range"); n != 1 {
			t.Fatalf("served floor minutes = %d, want 1", n)
		}
	})

	t.Run("13 byte page rejects 0x58 with raw kept", func(t *testing.T) {
		s := newStack(t)
		day := health.Day(2026, time.November, 30)
		header := day.Add(8 * time.Hour)
		broken := append(floorsMinuteRecord(3), 0x01)
		catalog := floorsCatalogJSON(t, header, "2026-12-01T00:00:00Z")
		res := s.uploadOK(t, sessionPart(t, "floors-13", header.Add(-time.Hour), header.Add(time.Hour)),
			catalog, map[string][]byte{"0x58": broken})
		part := res.Types["0x58"]
		if res.Complete || part.Status != "partial" || part.Rows != 0 || part.DataThrough != nil ||
			!slices.Contains(part.Warnings, "type_rejected key=0x58 reason=invalid_framing offset=12") {
			t.Fatalf("upload = %+v", res)
		}
		for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
			if raw := target.rawHex(t, "floors-13"); raw["0x58"] != hex.EncodeToString(broken) {
				t.Fatalf("raw = %v", raw)
			}
			if target.count(t, "activity_detail_minutes") != 0 || target.countWhere(t, "transfer_cursors", "part_key = '0x58'") != 0 {
				t.Fatal("rejected floor type kept rows or cursor")
			}
		}
	})
}

func TestFloorsObservationPrecedence(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, time.November, 30)
	header := day.Add(7 * time.Hour)
	uploadFloors(t, s, "floors-a", header, time.Date(2026, 11, 30, 1, 0, 0, 0, time.UTC), "",
		floorsMinuteRecord(5), floorsBlankRecord())

	// The later episode stores a blank at 07:00 beside the earlier non-blank and
	// a non-blank at 07:01 that beats the earlier blank.
	uploadFloors(t, s, "floors-b", header, time.Date(2026, 11, 30, 2, 0, 0, 0, time.UTC), "",
		floorsBlankRecord(), floorsMinuteRecord(7))
	// An older observation of 07:01 must not replace the newer non-blank.
	uploadFloors(t, s, "floors-c", header.Add(time.Minute), time.Date(2026, 11, 30, 1, 30, 0, 0, time.UTC), "",
		floorsMinuteRecord(99))

	body := decodeFloorsRoute(t, s.get(t, dashboardClient, "/api/floors", "date=2026-11-30"))
	if body.Total == nil || *body.Total != 12 || body.AsOfAt == nil || *body.AsOfAt != "2026-11-30T01:31:00Z" {
		t.Fatalf("precedence body = %+v", body)
	}
	if n := s.countWhere(t, "activity_detail_minutes", "blank"); n != 2 {
		t.Fatalf("blank rows = %d, want 2", n)
	}
	if n := s.countWhere(t, "activity_detail_minutes", "NOT blank AND NOT out_of_range"); n != 2 {
		t.Fatalf("served floor minutes = %d, want 2", n)
	}
	if n := s.countWhere(t, "activity_detail_minutes", "floors = 99"); n != 0 {
		t.Fatal("older observation replaced the newer minute")
	}
}

func TestFloorsISTMidnightSplitAndNoData(t *testing.T) {
	s := newStack(t)
	empty := decodeFloorsRoute(t, s.get(t, dashboardClient, "/api/floors", "date=2026-11-30"))
	if empty.DayKey != "2026-11-30" || empty.Goal != 10 || empty.Total != nil ||
		empty.GoalMetAt != nil || empty.AsOfAt != nil ||
		empty.Hourly == nil || len(empty.Hourly) != 0 ||
		empty.Totals30 == nil || len(empty.Totals30) != 0 {
		t.Fatalf("empty body = %+v", empty)
	}

	day := health.Day(2026, time.November, 30)
	header := day.Add(-2 * time.Minute) // 23:58 IST on 29 November
	uploadFloors(t, s, "floors-midnight", header, day.Add(time.Hour), "",
		floorsMinuteRecord(1), floorsMinuteRecord(2), floorsMinuteRecord(3), floorsMinuteRecord(4))

	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		before := decodeFloorsRoute(t, target.get(t, dashboardClient, "/api/floors", "date=2026-11-29"))
		if before.Total == nil || *before.Total != 3 || before.AsOfAt == nil ||
			*before.AsOfAt != "2026-11-29T18:29:00Z" || len(before.Hourly) != 24 ||
			before.Hourly[23].Floors != 3 {
			t.Fatalf("29 November body = %+v", before)
		}
		after := decodeFloorsRoute(t, target.get(t, dashboardClient, "/api/floors", "date=2026-11-30"))
		if after.Total == nil || *after.Total != 7 || after.AsOfAt == nil ||
			*after.AsOfAt != "2026-11-29T18:31:00Z" || len(after.Hourly) != 24 ||
			after.Hourly[0].Floors != 7 {
			t.Fatalf("30 November body = %+v", after)
		}
		if got := target.queryStrings(t, `SELECT day_key::text || ':' || sum(floors)::text
			FROM activity_detail_minutes GROUP BY day_key ORDER BY day_key`); !slices.Equal(got, []string{"2026-11-29:3", "2026-11-30:7"}) {
			t.Fatalf("stored days = %v", got)
		}
	}
}

func TestFloorsTotals30ClassificationAndWindow(t *testing.T) {
	s := newStack(t)
	cases := []struct {
		day    time.Time
		floors byte
	}{
		{health.Day(2026, time.October, 31), 50},
		{health.Day(2026, time.November, 1), 14},
		{health.Day(2026, time.November, 2), 9},
		{health.Day(2026, time.November, 3), 8},
		{health.Day(2026, time.November, 4), 0},
		{health.Day(2026, time.November, 30), 12},
	}
	for i, tc := range cases {
		header := tc.day.Add(8 * time.Hour)
		var records [][]byte
		if i == 4 {
			records = [][]byte{floorsBlankRecord()}
		} else {
			records = [][]byte{floorsMinuteRecord(tc.floors)}
		}
		uploadFloors(t, s, fmt.Sprintf("floors-day-%d", i), header, header.Add(time.Hour), "", records...)
	}
	body := decodeFloorsRoute(t, s.get(t, dashboardClient, "/api/floors", "date=2026-11-30"))
	want := []floorsRouteTotal{
		{DayKey: "2026-11-01", Floors: 14, Classification: "met"},
		{DayKey: "2026-11-02", Floors: 9, Classification: "close"},
		{DayKey: "2026-11-03", Floors: 8, Classification: "close"},
		{DayKey: "2026-11-30", Floors: 12, Classification: "met"},
	}
	if !slices.Equal(body.Totals30, want) {
		t.Fatalf("totals30 = %+v, want %+v", body.Totals30, want)
	}
}

func TestFloorsRouteValidationAndAuth(t *testing.T) {
	s := newStack(t)
	for _, query := range []string{"date=2026-13-01", "date=nope", "date=2026-11-30&date=2026-11-29"} {
		rec := s.get(t, dashboardClient, "/api/floors", query)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("bad query %q = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/floors", "", nil, ""))
	if wrong.Code != http.StatusMethodNotAllowed || wrong.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("wrong method = %d allow=%q", wrong.Code, wrong.Header().Get("Allow"))
	}
	anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/floors?date=2026-11-30"))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
}
