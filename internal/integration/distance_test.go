package integration

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type distanceRouteHour struct {
	Hour   int     `json:"hour"`
	RouteM float64 `json:"routeM"`
	StrapM float64 `json:"strapM"`
}

type distanceRouteTotal struct {
	DayKey         string   `json:"dayKey"`
	M              *float64 `json:"m"`
	Classification *string  `json:"classification"`
}

type distanceRouteBody struct {
	DayKey   string               `json:"dayKey"`
	TotalM   *float64             `json:"totalM"`
	Hourly   []distanceRouteHour  `json:"hourly"`
	RouteIDs []string             `json:"routeIds"`
	Totals30 []distanceRouteTotal `json:"totals30"`
}

func decodeDistanceRoute(t *testing.T, s *stack, query string) distanceRouteBody {
	t.Helper()
	var body distanceRouteBody
	decodeRouteBody(t, s.get(t, dashboardClient, "/api/distance", query), &body)
	return body
}

func distanceRecord(cm uint16) []byte {
	raw := make([]byte, 12)
	raw[0] = 1
	binary.LittleEndian.PutUint16(raw[10:], cm)
	return raw
}

func TestDistanceRoutePopulated(t *testing.T) {
	s := newStack(t)
	day := health.Day(2026, time.November, 30)
	uploadFloors(t, s, "distance-strap", day.Add(10*time.Hour), day.Add(12*time.Hour), "",
		distanceRecord(7038))

	workoutStart := day.Add(11 * time.Hour)
	workoutEnd := workoutStart.Add(2 * time.Minute)
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_distance", "sportId": "run", "sportFamily": "distance",
		"state":     "finished",
		"startedAt": workoutStart.UTC().Format(time.RFC3339),
		"endedAt":   workoutEnd.UTC().Format(time.RFC3339),
		"pauses":    []any{},
		"samples": []any{
			map[string]any{
				"ts":  workoutStart.UTC().Format(time.RFC3339),
				"lat": 12.97, "lng": 77.59, "distanceM": 0,
			},
			map[string]any{
				"ts": workoutStart.Add(30 * time.Second).UTC().Format(time.RFC3339),
				"hr": 140,
			},
			map[string]any{
				"ts":  workoutStart.Add(time.Minute).UTC().Format(time.RFC3339),
				"lat": 12.98, "lng": 77.59, "distanceM": 90,
			},
		},
	}), "w_distance")
	id, _ := reply["id"].(string)
	if id == "" {
		t.Fatalf("workout id missing in %+v", reply)
	}
	uploadFloors(t, s, "distance-covered", workoutStart, workoutStart.Add(time.Hour), "",
		distanceRecord(4000))

	body := decodeDistanceRoute(t, s, "date=2026-11-30")
	if body.DayKey != "2026-11-30" || body.TotalM == nil || *body.TotalM != 160.38 {
		t.Fatalf("day = %+v", body)
	}
	wantHourly := []distanceRouteHour{
		{Hour: 10, RouteM: 0, StrapM: 70.38},
		{Hour: 11, RouteM: 90, StrapM: 0},
	}
	if !slices.Equal(body.Hourly, wantHourly) {
		t.Fatalf("hourly = %+v, want %+v", body.Hourly, wantHourly)
	}
	if !slices.Equal(body.RouteIDs, []string{id}) {
		t.Fatalf("routeIds = %v, want [%s]", body.RouteIDs, id)
	}
	if len(body.Totals30) != 30 || body.Totals30[0].DayKey != "2026-11-01" {
		t.Fatalf("totals30 = %+v", body.Totals30)
	}
	last := body.Totals30[len(body.Totals30)-1]
	if last.DayKey != "2026-11-30" || last.M == nil || *last.M != 160.38 || last.Classification != nil {
		t.Fatalf("last total = %+v", last)
	}
	if body.Totals30[0].M != nil || body.Totals30[0].Classification != nil {
		t.Fatalf("empty prior day = %+v", body.Totals30[0])
	}
}

func TestDistanceRouteEmptyDay(t *testing.T) {
	s := newStack(t)
	rec := s.get(t, dashboardClient, "/api/distance", "date=2026-11-30")
	var raw map[string]json.RawMessage
	decodeRouteBody(t, rec, &raw)
	if string(raw["totalM"]) != "null" || string(raw["hourly"]) != "[]" ||
		string(raw["routeIds"]) != "[]" {
		t.Fatalf("empty keys = totalM %s hourly %s routeIds %s",
			raw["totalM"], raw["hourly"], raw["routeIds"])
	}
	var body distanceRouteBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.DayKey != "2026-11-30" || body.TotalM != nil || len(body.Hourly) != 0 ||
		len(body.RouteIDs) != 0 || len(body.Totals30) != 30 {
		t.Fatalf("empty body = %+v", body)
	}
	for _, total := range body.Totals30 {
		if total.M != nil || total.Classification != nil {
			t.Fatalf("empty total = %+v", total)
		}
	}
}

func TestDistanceRouteValidationAndAuth(t *testing.T) {
	s := newStack(t)
	for _, query := range []string{"date=2026-13-01", "date=nope", "date=2026-11-30&date=2026-11-29"} {
		rec := s.get(t, dashboardClient, "/api/distance", query)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("bad query %q = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/distance", "", nil, ""))
	if wrong.Code != http.StatusMethodNotAllowed || wrong.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("wrong method = %d allow=%q", wrong.Code, wrong.Header().Get("Allow"))
	}
	anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/distance?date=2026-11-30"))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
}
