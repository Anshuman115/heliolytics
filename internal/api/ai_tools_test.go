package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// toolsAt builds the tools with a fixed clock.
func toolsAt(st *store.Store, now time.Time) map[string]ai.Tool {
	clock := func() time.Time { return now }
	out := map[string]ai.Tool{}
	for _, tool := range newAITools(&metricsHandler{st: st, now: clock}, &yourNormalHandler{st: st, now: clock}) {
		out[tool.Name] = tool
	}
	return out
}

// toolsNow is 26 December in IST and still the 25th in UTC.
var toolsNow = time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)

func TestToolsExplainBadArguments(t *testing.T) {
	tools := toolsAt(offlineStore(t), toolsNow)
	for _, tc := range []struct{ tool, args, want string }{
		{"get_day", `{"date":"2026-12-27"}`, "Today is 2026-12-26"},
		{"get_day", `{"date":"2026-02-30"}`, "real date"},
		{"get_day", `{"day":"2026-12-01"}`, "unknown argument. Use only: date"},
		{"get_day", `{"date":5}`, "date must be text"},
		{"get_day", `[]`, "one JSON object"},
		{"get_day", `{"date":`, "not valid JSON"},
		{"get_day", `{} {}`, "one JSON object"},
		{"get_profile", `{"x":1}`, "takes no arguments"},
		{"get_days", `{"metrics":["hrv"],"from":"2026-12-10","to":"2026-12-01"}`, "from is after to"},
		{"get_days", `{"metrics":["hrv"],"from":"2026-09-25","to":"2026-12-26"}`, "The most is 92 days"},
		{"get_days", `{"metrics":["hrv"],"to":"2026-12-01"}`, "from is missing"},
		{"get_days", `{"metrics":[],"from":"2026-12-01","to":"2026-12-02"}`, "1 to 8 metrics"},
		{"get_days", `{"metrics":"hrv","from":"2026-12-01","to":"2026-12-02"}`, "metrics must be a list"},
		{"get_days", `{"metrics":["hrv","hrv"],"from":"2026-12-01","to":"2026-12-02"}`, "twice"},
		{"get_trend", `{"metric":"mood"}`, "Unknown metric. Use one of: readiness, sleepScore"},
		{"find_unusual_days", `{"metric":"hrv","from":"2026-12-01","to":"2026-12-30"}`, "to is in the future"},
		{"compare_periods", `{"metrics":["hrv"],"from":"2026-12-01","to":"2026-12-02","compareFrom":"2026-11-02","compareTo":"2026-11-01"}`,
			"compareFrom is after compareTo"},
		{"list_workouts", `{"from":"2025-12-01","to":"2026-12-26"}`, "The most is 366"},
		{"list_workouts", `{"from":"2026-12-01","to":"2026-12-26","includeDetected":"yes"}`, "includeDetected must be true or false"},
		{"get_workout", `{}`, "list_workouts"},
	} {
		_, err := tools[tc.tool].Run(t.Context(), json.RawMessage(tc.args))
		var invalid *ai.InputError
		if !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, tc.want) {
			t.Errorf("%s %s: error = %v, want %q", tc.tool, tc.args, err, tc.want)
		}
	}
}

func TestToolLimits(t *testing.T) {
	st := testStore(t)
	seed(t, st, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('s', '02:00:00:00:00:01', '2026-01-01', '2026-12-31', '{"chunked":[]}'::jsonb)`)
	seed(t, st, `INSERT INTO activities (started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id)
		SELECT at, 'workout', at + interval '30 minutes', 1, 'Outdoor running', false, at, 's'
		FROM generate_series('2026-10-01T02:00:00Z'::timestamptz, '2026-11-30T02:00:00Z', interval '1 day') at`)
	seed(t, st, `INSERT INTO daily_metrics (day_key, steps, avg_hr, resting_hr, hrv_rmssd_ms, resp_rate, stress_avg, sleep_mins, skin_temp_dev_c)
		SELECT day, 12345, 101.23, 101.23, 123.45, 15.55, 33.33, 1234, -10.25
		FROM generate_series('2026-09-01'::date, '2026-12-26', interval '1 day') day`)
	tools := toolsAt(st, toolsNow)

	out, err := tools["get_days"].Run(t.Context(), json.RawMessage(`{"from":"2026-09-26","to":"2026-12-26",
		"metrics":["steps","avgHr","restingHr","hrv","respRate","stressAvg","sleepMins","skinTempDeviationC"]}`))
	if err != nil {
		t.Fatalf("the largest allowed request failed: %v", err)
	}
	if size := len(out.Value.(json.RawMessage)); size > maxToolResult {
		t.Errorf("result is %d bytes", size)
	}
	if out.Source.Label != "Steps and 7 more, 26 Sep to 26 Dec" {
		t.Errorf("label = %q", out.Source.Label)
	}

	_, err = tools["list_workouts"].Run(t.Context(), json.RawMessage(`{"from":"2026-10-01","to":"2026-11-30"}`))
	var invalid *ai.InputError
	if !errors.As(err, &invalid) || !strings.Contains(invalid.Reason, "more than 60 workouts") {
		t.Errorf("61 workouts: error = %v", err)
	}
	out, err = tools["list_workouts"].Run(t.Context(), json.RawMessage(`{"from":"2026-10-02","to":"2026-11-30","sport":"RUN"}`))
	if err != nil {
		t.Fatal(err)
	}
	if size := len(out.Value.(json.RawMessage)); size > maxToolResult || !strings.Contains(string(out.Value.(json.RawMessage)), `"count":60`) {
		t.Errorf("60 workouts: %d bytes", size)
	}
}

func TestRangeLabel(t *testing.T) {
	today := health.DayOf(toolsNow)
	for _, tc := range []struct{ from, to, want string }{
		{"2026-12-14", "2026-12-26", "14 to 26 Dec"},
		{"2026-11-28", "2026-12-05", "28 Nov to 5 Dec"},
		{"2026-12-26", "2026-12-26", "26 Dec"},
		{"2025-12-28", "2026-01-03", "28 Dec 2025 to 3 Jan 2026"},
		{"2025-03-01", "2025-03-09", "1 to 9 Mar 2025"},
	} {
		from, _ := health.ParseDay(tc.from)
		to, _ := health.ParseDay(tc.to)
		if got := rangeLabel(from, to, today); got != tc.want {
			t.Errorf("%s..%s = %q, want %q", tc.from, tc.to, got, tc.want)
		}
	}
}
