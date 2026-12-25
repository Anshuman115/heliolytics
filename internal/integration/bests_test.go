package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

type bestBody struct {
	Kind       string  `json:"kind"`
	Value      float64 `json:"value"`
	Unit       string  `json:"unit"`
	DayKey     string  `json:"dayKey"`
	ActivityID *string `json:"activityId"`
	Label      *string `json:"label"`
}

func listBests(t *testing.T, s *stack) []bestBody {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/bests", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("bests status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Bests []bestBody `json:"bests"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode bests: %v", err)
	}
	return body.Bests
}

// putBestsWorkout stores a finished workout; marks are seconds and metres pairs.
func putBestsWorkout(t *testing.T, s *stack, clientID, sport string, start time.Time,
	events []any, marks ...[2]int) string {
	t.Helper()
	samples := []any{}
	seconds, metres := 3600, 0
	for _, mark := range marks {
		seconds, metres = mark[0], mark[1]
		samples = append(samples, map[string]any{
			"ts": formatUTC(start.Add(time.Duration(seconds) * time.Second)), "hr": 140, "distanceM": metres,
		})
	}
	fields := map[string]any{
		"clientId": clientID, "sportId": sport, "state": "finished",
		"startedAt": formatUTC(start), "endedAt": formatUTC(start.Add(time.Duration(seconds) * time.Second)),
		"plan":   map[string]any{"sets": 1, "reps": 5, "restSec": 60, "exercise": "Squat"},
		"events": events, "peakHrByRound": []any{}, "laps": []any{}, "pauses": []any{}, "samples": samples,
	}
	if metres > 0 {
		fields["distanceM"] = metres
	}
	id, _ := workoutReply(t, s, workoutBody(t, fields), clientID)["id"].(string)
	if id == "" {
		t.Fatalf("workout %s has no id", clientID)
	}
	return id
}

func wantBests(t *testing.T, s *stack, want ...bestBody) {
	t.Helper()
	got := listBests(t, s)
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(append([]bestBody{}, want...))
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("bests = %s\nwant %s", gotJSON, wantJSON)
	}
}

func TestBestsRoute(t *testing.T) {
	s := newStack(t)
	wantBests(t, s)
	if rec := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/bests", "", nil, "")); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST bests status %d", rec.Code)
	}

	first := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	second := first.AddDate(0, 0, 1)
	third := first.AddDate(0, 0, 2)
	set := func(reps, kg int) map[string]any {
		return map[string]any{"type": "set", "n": 1, "reps": reps, "kg": kg, "at": "2026-12-07T07:00:00Z"}
	}
	// 1 km at 600 s, a 5 km block at 240 s a km, then 1 km at 600 s.
	long := putBestsWorkout(t, s, "bests_long", "run", first, []any{},
		[2]int{0, 0}, [2]int{600, 1000}, [2]int{1800, 6000}, [2]int{2400, 7000})
	slow := putBestsWorkout(t, s, "bests_slow", "trail_run", second, []any{},
		[2]int{0, 0}, [2]int{1800, 6000})
	putBestsWorkout(t, s, "bests_tread", "treadmill", third, []any{}, [2]int{0, 0}, [2]int{60, 9000})
	lift := putBestsWorkout(t, s, "bests_lift", "strength", second.Add(3*time.Hour),
		[]any{set(5, 80), set(0, 200)})
	putBestsWorkout(t, s, "bests_tie", "strength", third.Add(3*time.Hour), []any{set(3, 80)})
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics (day_key, steps)
		VALUES ('2026-11-01', 0), ('2026-12-02', 12000), ('2026-12-03', 12000)
		ON CONFLICT (day_key) DO UPDATE SET steps = EXCLUDED.steps`); err != nil {
		t.Fatalf("seed steps: %v", err)
	}
	squat := "Squat"
	heaviest := bestBody{Kind: "heaviestLift", Value: 80, Unit: "kg", DayKey: "2026-12-07", ActivityID: &lift, Label: &squat}
	steps := bestBody{Kind: "mostSteps", Value: 12000, Unit: "steps", DayKey: "2026-12-02"}
	wantBests(t, s,
		bestBody{Kind: "longestRun", Value: 7000, Unit: "m", DayKey: "2026-12-06", ActivityID: &long},
		bestBody{Kind: "fastest1k", Value: 240, Unit: "s", DayKey: "2026-12-06", ActivityID: &long},
		bestBody{Kind: "fastest5k", Value: 1200, Unit: "s", DayKey: "2026-12-06", ActivityID: &long},
		heaviest, steps)

	trim := `{"start":"2026-12-06T04:00:00Z","end":"2026-12-06T04:10:00Z"}`
	if rec := patchActivity(t, s, appClient, long, trim); rec.Code != http.StatusNoContent {
		t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
	}
	trimmed := listBests(t, s)
	if len(trimmed) < 3 || *trimmed[1].ActivityID != slow || trimmed[1].Value != 300 ||
		*trimmed[2].ActivityID != slow || trimmed[2].Value != 1500 {
		t.Fatalf("trimmed bests = %+v", trimmed)
	}

	if rec := deleteActivity(t, s, appClient, long); rec.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", rec.Code, rec.Body.String())
	}
	wantBests(t, s,
		bestBody{Kind: "longestRun", Value: 6000, Unit: "m", DayKey: "2026-12-07", ActivityID: &slow},
		bestBody{Kind: "fastest1k", Value: 300, Unit: "s", DayKey: "2026-12-07", ActivityID: &slow},
		bestBody{Kind: "fastest5k", Value: 1500, Unit: "s", DayKey: "2026-12-07", ActivityID: &slow},
		heaviest, steps)
}
