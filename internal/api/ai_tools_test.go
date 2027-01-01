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
		{"get_temperature", `{"time":"3 pm"}`, "24-hour time as HH:MM"},
		{"get_temperature", `{"date":"2026-12-27","time":"15:00"}`, "Today is 2026-12-26"},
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

func TestTemperatureTool(t *testing.T) {
	st := testStore(t)
	seed(t, st, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('s', '02:00:00:00:00:01', '2026-01-01', '2026-12-31', '{"chunked":[]}'::jsonb)`)
	seed(t, st, `INSERT INTO daily_metrics (day_key, skin_temp_night_c, skin_temp_dev_c) VALUES ('2026-12-25', 34.56, 0.46)`)
	// The strap is off from 15:21 to 17:00, and one reading was not on the wrist.
	seed(t, st, `INSERT INTO temperature_samples (sampled_at, celsius, on_wrist, session_id, observed_at, out_of_range)
		SELECT at, 32 + extract(minute FROM at AT TIME ZONE 'Asia/Kolkata') / 100, true, 's', at, false
		FROM generate_series('2026-12-25 14:30+05:30'::timestamptz, '2026-12-25 15:20+05:30', interval '1 minute') at
		UNION ALL SELECT '2026-12-25 16:00+05:30', 21.5, false, 's', '2026-12-25 16:00+05:30', false
		UNION ALL SELECT '2026-12-25 17:00+05:30', 30.05, true, 's', '2026-12-25 17:00+05:30', false
		UNION ALL SELECT '2026-12-24 23:59+05:30', 39.99, true, 's', '2026-12-24 23:59+05:30', false`)
	tool := toolsAt(st, toolsNow)["get_temperature"]
	ask := func(args string) (toolTemperature, *ai.Source) {
		t.Helper()
		out, err := tool.Run(t.Context(), json.RawMessage(args))
		if err != nil {
			t.Fatalf("%s: %v", args, err)
		}
		var got toolTemperature
		if err := json.Unmarshal(out.Value.(json.RawMessage), &got); err != nil {
			t.Fatal(err)
		}
		return got, out.Source
	}

	day, source := ask(`{"date":"2026-12-25"}`)
	if day.Readings != 52 || *day.Lowest != (toolTemp{"17:00", 30.05}) || *day.Highest != (toolTemp{"14:59", 32.59}) ||
		*day.Latest != *day.Lowest || *day.NightAvg != 34.56 || *day.NightVsUsual != 0.46 || day.AskedTime != nil || day.TodayIsPartial {
		t.Errorf("day = %+v", day)
	}
	hours, _ := json.Marshal(day.Hours)
	if want := `[["14:00",32.45,32.3,32.59,30],["15:00",32.1,32,32.2,21],["17:00",30.05,30.05,30.05,1]]`; string(hours) != want {
		t.Errorf("hours = %s, want %s", hours, want)
	}
	if source.Label != "Skin temperature, 25 Dec" || source.Metric != "skinTempDeviationC" || source.To != "2026-12-25" {
		t.Errorf("source = %+v", source)
	}
	for _, tc := range []struct {
		time string
		want *toolTemp
		away int
	}{
		{"15:07", &toolTemp{"15:07", 32.07}, 0},
		{"15:50", &toolTemp{"15:20", 32.2}, 30},
		{"16:31", &toolTemp{"17:00", 30.05}, 29},
		{"16:00", nil, 0},
		{"00:05", nil, 0},
	} {
		got, _ := ask(`{"date":"2026-12-25","time":"` + tc.time + `"}`)
		asked := got.AskedTime
		if asked == nil || asked.Time != tc.time || (asked.Nearest == nil) != (tc.want == nil) {
			t.Errorf("%s: asked = %+v", tc.time, asked)
			continue
		}
		if tc.want != nil && (*asked.Nearest != *tc.want || *asked.MinsAway != tc.away) {
			t.Errorf("%s: %+v, %d minutes away", tc.time, *asked.Nearest, *asked.MinsAway)
		}
	}
	empty, _ := ask(`{"time":"01:00"}`)
	if empty.Readings != 0 || empty.Avg != nil || empty.Latest != nil || empty.AskedTime.Nearest != nil || !empty.TodayIsPartial {
		t.Errorf("an empty day = %+v", empty)
	}
}

// The night is 6 h 17 min and the nap 2 h 50 min. The next day has only a nap.
func TestSleepToolsGiveTheTotalWithNaps(t *testing.T) {
	st := testStore(t)
	seedSession(t, st, "naps")
	seed(t, st, `INSERT INTO daily_metrics (day_key, sleep_mins, nap_count) VALUES ('2026-12-24', 377, 1), ('2026-12-25', NULL, 1)`)
	seed(t, st, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		SELECT at::timestamptz, at::timestamptz + mins * interval '1 minute', day::date, nap, mins, 0, 0, mins, 0, '[]'::jsonb, false, now(), 'naps'
		FROM (VALUES ('2026-12-24 02:34+05:30', '2026-12-24', false, 377), ('2026-12-24 12:22+05:30', '2026-12-24', true, 170),
			('2026-12-25 14:00+05:30', '2026-12-25', true, 45)) v(at, day, nap, mins)`)
	tools := toolsAt(st, toolsNow)
	for _, tc := range []struct{ tool, args, want string }{
		{"get_day", `{"date":"2026-12-24"}`, `"asleepWithNaps":"9 h 7 min","asleepAtNight":"6 h 17 min"`},
		{"get_night", `{"date":"2026-12-24"}`, `"asleepWithNaps":"9 h 7 min"`},
		{"get_night", `{"date":"2026-12-24"}`, `"asleep":"2 h 50 min"`},
		{"get_day", `{"date":"2026-12-25"}`, `"asleepWithNaps":"45 min","asleepAtNight":null`},
		{"get_night", `{"date":"2026-12-25"}`, `"asleepWithNaps":"45 min","sleep":null`},
		{"get_night", `{"date":"2026-12-26"}`, `"asleepWithNaps":null,"sleep":null`},
	} {
		out, err := tools[tc.tool].Run(t.Context(), json.RawMessage(tc.args))
		if err != nil {
			t.Fatalf("%s %s: %v", tc.tool, tc.args, err)
		}
		if got := string(out.Value.(json.RawMessage)); !strings.Contains(got, tc.want) {
			t.Errorf("%s %s has no %s: %s", tc.tool, tc.args, tc.want, got)
		}
	}
}

// 367.5 and 440.4 minutes: the change is that of the two averages as shown.
func TestSleepAveragesAreHoursAndMinutes(t *testing.T) {
	metric, err := metricOf("sleepMins")
	if err != nil {
		t.Fatal(err)
	}
	change := periodChange(metric, toolSummary{Avg: metric.number(new(367.5))}, toolSummary{Avg: metric.number(new(440.4))})
	got, err := json.Marshal(change)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"avg":"6 h 8 min"`, `"avg":"7 h 20 min"`, `"avgChange":"-1 h 12 min"`, `"min":null`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("no %s in %s", want, got)
		}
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
