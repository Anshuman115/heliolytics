package integration

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type onFeetHour struct {
	Hour     int `json:"hour"`
	RunMin   int `json:"runMin"`
	WalkMin  int `json:"walkMin"`
	StandMin int `json:"standMin"`
	SitMin   int `json:"sitMin"`
}

type onFeetTotals struct {
	WalkMin             int     `json:"walkMin"`
	StandMin            int     `json:"standMin"`
	RunMin              int     `json:"runMin"`
	SitMin              int     `json:"sitMin"`
	OnFeetMin           int     `json:"onFeetMin"`
	LongestSitMin       int     `json:"longestSitMin"`
	LongestSitStartedAt *string `json:"longestSitStartedAt"`
	LongSit             bool    `json:"longSit"`
}

type onFeetOffWrist struct {
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
}

type onFeetCoverage struct {
	RecordedMin int `json:"recordedMin"`
	OffWristMin int `json:"offWristMin"`
}

type onFeetBody struct {
	DayKey   string           `json:"dayKey"`
	Totals   *onFeetTotals    `json:"totals"`
	Coverage onFeetCoverage   `json:"coverage"`
	OffWrist []onFeetOffWrist `json:"offWrist"`
	Hourly   []onFeetHour     `json:"hourly"`
}

func decodeOnFeet(t *testing.T, s *stack, query string) onFeetBody {
	t.Helper()
	var body onFeetBody
	decodeRouteBody(t, s.get(t, dashboardClient, "/api/on-your-feet", query), &body)
	return body
}

func onFeetRecord(run, walk, stand, sit byte) []byte {
	raw := make([]byte, 12)
	raw[0] = 1
	raw[3] = run
	raw[5] = stand
	raw[6] = walk
	raw[7] = sit
	return raw
}

func onFeetWearRecord(offWrist bool) []byte {
	raw := activityMinute(75, 10)
	if offWrist {
		raw[0] = 3
	}
	return raw
}

func TestOnYourFeetRoutePopulatedAndOffWrist(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, time.November, 30)
	start := day.Add(9 * time.Hour)
	detail := slices.Concat(
		onFeetRecord(1, 0, 0, 1),
		onFeetRecord(0, 1, 0, 0),
		onFeetRecord(0, 0, 1, 0),
		onFeetRecord(0, 0, 0, 1),
		onFeetRecord(0, 0, 0, 1),
	)
	wear := slices.Concat(
		onFeetWearRecord(false),
		onFeetWearRecord(false),
		onFeetWearRecord(false),
		onFeetWearRecord(false),
		onFeetWearRecord(true),
	)
	catalog := catalogPart(t,
		catalogEntry{Code: "0x01", RoundStart: istWallClock(start)},
		catalogEntry{Code: "0x58", RoundStart: istWallClock(start)})
	res := s.uploadOK(t, sessionPart(t, "on-feet-main", start.Add(-time.Hour), start.Add(10*time.Minute)),
		catalog, map[string][]byte{"0x01": wear, "0x58": detail})
	if !res.Complete || res.Types["0x58"].Rows != 5 || res.Types["0x58"].Status != "accepted" {
		t.Fatalf("upload result = %+v", res)
	}

	body := decodeOnFeet(t, s, "date=2026-11-30")
	if body.DayKey != "2026-11-30" {
		t.Fatalf("dayKey = %q", body.DayKey)
	}
	if body.Totals == nil {
		t.Fatal("totals = nil")
	}
	totals := *body.Totals
	if totals.RunMin != 1 || totals.WalkMin != 1 || totals.StandMin != 1 || totals.SitMin != 1 ||
		totals.OnFeetMin != 3 || totals.LongestSitMin != 1 || totals.LongSit {
		t.Fatalf("totals = %+v", totals)
	}
	if totals.LongestSitStartedAt == nil || *totals.LongestSitStartedAt != "2026-11-30T03:33:00Z" {
		t.Fatalf("longestSitStartedAt = %v", totals.LongestSitStartedAt)
	}
	if body.Coverage != (onFeetCoverage{RecordedMin: 4, OffWristMin: 1}) {
		t.Fatalf("coverage = %+v", body.Coverage)
	}
	wantOffWrist := []onFeetOffWrist{{
		StartedAt: "2026-11-30T03:34:00Z",
		EndedAt:   "2026-11-30T03:35:00Z",
	}}
	if !slices.Equal(body.OffWrist, wantOffWrist) {
		t.Fatalf("offWrist = %+v, want %+v", body.OffWrist, wantOffWrist)
	}
	wantHourly := []onFeetHour{{Hour: 9, RunMin: 1, WalkMin: 1, StandMin: 1, SitMin: 1}}
	if !slices.Equal(body.Hourly, wantHourly) {
		t.Fatalf("hourly = %+v, want %+v", body.Hourly, wantHourly)
	}
}

func TestOnYourFeetRouteEmptyDay(t *testing.T) {
	s := newStack(t)
	rec := s.get(t, dashboardClient, "/api/on-your-feet", "date=2026-11-30")
	var raw map[string]json.RawMessage
	decodeRouteBody(t, rec, &raw)
	if string(raw["totals"]) != "null" || string(raw["offWrist"]) != "[]" || string(raw["hourly"]) != "[]" {
		t.Fatalf("empty body keys = totals %s offWrist %s hourly %s",
			raw["totals"], raw["offWrist"], raw["hourly"])
	}
	var body onFeetBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.DayKey != "2026-11-30" || body.Totals != nil || body.Coverage != (onFeetCoverage{}) {
		t.Fatalf("empty body = %+v", body)
	}
	if len(body.OffWrist) != 0 || len(body.Hourly) != 0 {
		t.Fatalf("empty collections = offWrist %v hourly %v", body.OffWrist, body.Hourly)
	}
}

func TestOnYourFeetRouteValidationAndAuth(t *testing.T) {
	s := newStack(t)
	for _, query := range []string{"date=2026-13-01", "date=nope", "date=2026-11-30&date=2026-11-29"} {
		rec := s.get(t, dashboardClient, "/api/on-your-feet", query)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("bad query %q = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/on-your-feet", "", nil, ""))
	if wrong.Code != http.StatusMethodNotAllowed || wrong.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("wrong method = %d allow=%q", wrong.Code, wrong.Header().Get("Allow"))
	}
	anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/on-your-feet?date=2026-11-30"))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
}
