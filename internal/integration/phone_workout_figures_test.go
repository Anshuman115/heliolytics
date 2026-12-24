package integration

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestPhoneWorkoutPausesAndCaloriesAgreeAcrossRoutes(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"birthDate":"1996-01-01","sex":"male","weightKg":70,"maxHr":190}`, http.StatusNoContent)

	workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_paused_prior", "sportId": "run", "state": "finished",
		"startedAt": "2026-11-27T04:00:00Z", "endedAt": "2026-11-27T04:25:00Z", "distanceM": 4000,
		"pauses": []any{map[string]any{"startedAt": "2026-11-27T04:10:00Z", "endedAt": "2026-11-27T04:15:00Z"}},
	}), "w_paused_prior")

	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	samples := make([]any, 0, 60)
	for i := range 60 {
		samples = append(samples, map[string]any{
			"ts": start.Add(time.Duration(i) * time.Second).Format(time.RFC3339), "hr": 140,
		})
	}
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_paused_run", "sportId": "run", "state": "finished",
		"startedAt": "2026-12-06T04:00:00Z", "endedAt": "2026-12-06T04:40:00Z", "distanceM": 5000,
		"pauses":  []any{map[string]any{"startedAt": "2026-12-06T04:10:00Z", "endedAt": "2026-12-06T04:20:00Z"}},
		"samples": samples,
	}), "w_paused_run")
	id, _ := reply["id"].(string)

	listed := func() activityRowJSON {
		t.Helper()
		row, ok := activityByID(t, activityList(t, s, appClient, "2026-12-06"), id)
		if !ok {
			t.Fatalf("workout %s is not listed", id)
		}
		return row
	}

	body, _ := decodeActivityDetail(t, s, id)
	if row := listed(); body.DurationSec != 1800 || row.DurationSec != 1800 {
		t.Fatalf("duration detail %d list %d, want 1800 without the 10 minute pause", body.DurationSec, row.DurationSec)
	}
	// 1800 s over 5 km against 1200 s over 4 km: 360 - 300 s/km.
	if body.CompareToLast == nil || body.CompareToLast.PaceDeltaSec == nil || *body.CompareToLast.PaceDeltaSec != 60 {
		t.Fatalf("compare = %+v, want pace +60 from active time", body.CompareToLast)
	}
	// 59 one-second samples plus the last one's 5 second cap, at 12.71 kcal a minute.
	if body.Calories == nil || !body.CaloriesEstimated {
		t.Fatalf("calories = %v estimated %v, want an estimate", body.Calories, body.CaloriesEstimated)
	}
	if *body.Calories != 14 {
		t.Fatalf("calories = %d, want 14", *body.Calories)
	}
	if row := listed(); row.Calories != nil {
		t.Fatalf("list calories = %d, want null while the day total leaves phone workouts out", *row.Calories)
	}

	trim := fmt.Sprintf(`{"start":%q,"end":%q}`, "2026-12-06T04:15:00Z", "2026-12-06T04:40:00Z")
	if rec := patchActivity(t, s, appClient, id, trim); rec.Code != http.StatusNoContent {
		t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
	}
	body, _ = decodeActivityDetail(t, s, id)
	if row := listed(); body.DurationSec != 1200 || row.DurationSec != 1200 {
		t.Fatalf("trimmed duration detail %d list %d, want 1200", body.DurationSec, row.DurationSec)
	}
	if body.Calories != nil {
		t.Fatalf("calories without samples in the trim = %d, want null", *body.Calories)
	}
}

func TestWeekSummaryFollowsTheProfileWeekStart(t *testing.T) {
	s := newStack(t)
	// One day outside each edge of the two weeks before and after Sunday 29 Nov.
	execute(t, s, `INSERT INTO daily_metrics (day_key, steps) VALUES
		('2026-11-20', 1), ('2026-11-21', 10), ('2026-11-22', 100), ('2026-11-28', 1000),
		('2026-11-29', 10000), ('2026-12-05', 20000), ('2026-12-06', 40000)`)
	cases := []struct {
		name, start, last string
		lastSteps         int
		busiest           string
	}{
		{"sunday", "2026-11-29", "2026-12-05", 1100, "2026-12-05"},
		{"saturday", "2026-11-28", "2026-12-04", 110, "2026-11-29"},
		{"monday", "2026-11-30", "2026-12-06", 11000, "2026-12-06"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := decodeWeekSummary(t, s.get(t, appClient, "/api/week-summary", "weekStart="+tc.start), http.StatusOK)
			if body.WeekStart != tc.start || len(body.Days) != 7 ||
				body.Days[0].DayKey != tc.start || body.Days[6].DayKey != tc.last {
				t.Fatalf("week = %+v, want %s to %s", body, tc.start, tc.last)
			}
			if body.LastWeek == nil || body.LastWeek.Steps == nil || *body.LastWeek.Steps != tc.lastSteps {
				t.Fatalf("lastWeek = %+v, want %d steps", body.LastWeek, tc.lastSteps)
			}
			if body.BusiestDay == nil || *body.BusiestDay != tc.busiest {
				t.Fatalf("busiestDay = %v, want %s", body.BusiestDay, tc.busiest)
			}
		})
	}
	for day := 1; day <= 4; day++ {
		query := fmt.Sprintf("weekStart=2026-12-%02d", day)
		if rec := s.get(t, appClient, "/api/week-summary", query); rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("%s = %d %s, want 400 invalid_date", query, rec.Code, rec.Body.String())
		}
	}
}
