package api

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// toolsAt builds the tools with a fixed clock.
func toolsAt(st *store.Store, now time.Time, reader toolReader) map[string]ai.Tool {
	clock := func() time.Time { return now }
	out := map[string]ai.Tool{}
	for _, tool := range newAITools(&metricsHandler{st: st, now: clock}, &yourNormalHandler{st: st, now: clock}, reader) {
		out[tool.Name] = tool
	}
	return out
}

// toolsNow is 26 December in IST and still the 25th in UTC.
var toolsNow = time.Date(2026, 12, 25, 20, 0, 0, 0, time.UTC)

func TestToolsExplainBadArguments(t *testing.T) {
	tools := toolsAt(offlineStore(t), toolsNow, forAsk)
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
	tools := toolsAt(st, toolsNow, forAsk)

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
	tool := toolsAt(st, toolsNow, forAsk)["get_temperature"]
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

func runTool(t *testing.T, tools map[string]ai.Tool, name, args string) (string, *ai.Source) {
	t.Helper()
	out, err := tools[name].Run(t.Context(), json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s %s: %v", name, args, err)
	}
	return string(out.Value.(json.RawMessage)), out.Source
}

// seedSleepDays gives 10 December a night and a nap, 11 December only a nap
// and 12 December nothing.
func seedSleepDays(t *testing.T, st *store.Store) {
	t.Helper()
	seedSession(t, st, "naps")
	seed(t, st, `INSERT INTO daily_metrics (day_key, sleep_mins, nap_count) VALUES ('2026-12-10', 385, 1), ('2026-12-11', NULL, 1)`)
	seed(t, st, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		SELECT at::timestamptz, at::timestamptz + mins * interval '1 minute', day::date, nap, mins, 0, 0, mins, 0, '[]'::jsonb, false, now(), 'naps'
		FROM (VALUES ('2026-12-10 00:15+05:30', '2026-12-10', false, 385), ('2026-12-10 16:05+05:30', '2026-12-10', true, 40),
			('2026-12-11 15:35+05:30', '2026-12-11', true, 25)) v(at, day, nap, mins)`)
	seed(t, st, `INSERT INTO goals (steps, sleep_min, active_hours, workouts_per_week, active_kcal) VALUES (8000, 465, 8, 3, 400)`)
}

const sleepRange = `{"metrics":["sleepWithNapsMins","sleepMins"],"from":"2026-12-10","to":"2026-12-12"}`

func TestSleepToolsGiveTheTotalWithNaps(t *testing.T) {
	st := testStore(t)
	seedSleepDays(t, st)
	ask, mcp := toolsAt(st, toolsNow, forAsk), toolsAt(st, toolsNow, forMCP)
	for _, tc := range []struct {
		tools      map[string]ai.Tool
		tool, args string
		want       string
	}{
		{ask, "get_day", `{"date":"2026-12-10"}`, `"asleepWithNaps":"7 h 5 min","asleepAtNight":"6 h 25 min"`},
		{ask, "get_day", `{"date":"2026-12-11"}`, `"asleepWithNaps":"25 min","asleepAtNight":null`},
		{ask, "get_night", `{"date":"2026-12-10"}`, `"asleepAtNight":"6 h 25 min","asleepWithNaps":"7 h 5 min"`},
		{ask, "get_night", `{"date":"2026-12-10"}`, `"asleep":"40 min"`},
		{ask, "get_night", `{"date":"2026-12-11"}`, `"asleepAtNight":null,"asleepWithNaps":"25 min","sleep":null`},
		{ask, "get_night", `{"date":"2026-12-12"}`, `"asleepAtNight":null,"asleepWithNaps":null,"sleep":null`},
		{ask, "get_days", sleepRange, `"rows":[["2026-12-10","7 h 5 min","6 h 25 min"],["2026-12-11","25 min",null],["2026-12-12",null,null]]`},
		{ask, "get_days", sleepRange, `"asleepWithNaps":{"avg":"3 h 45 min"`},
		{mcp, "get_days", sleepRange, `"columns":["day","sleepWithNapsMins","sleepMins"],"rows":[["2026-12-10",425,385],["2026-12-11",25,null],["2026-12-12",null,null]]`},
		{ask, "get_trend", `{"metric":"sleepWithNapsMins"}`, `["2026-12-07","3 h 45 min",2]`},
		{mcp, "get_trend", `{"metric":"sleepWithNapsMins"}`, `["2026-12-07",225,2]`},
		{mcp, "get_night", `{"date":"2026-12-10"}`, `"asleepMins":385,`},
	} {
		if got, _ := runTool(t, tc.tools, tc.tool, tc.args); !strings.Contains(got, tc.want) {
			t.Errorf("%s %s has no %s: %s", tc.tool, tc.args, tc.want, got)
		}
	}
	if _, source := runTool(t, ask, "get_days", sleepRange); source.Metric != "sleepWithNapsMins" {
		t.Errorf("source metric = %q", source.Metric)
	}

	// A week earlier: 300 minutes and a nap of 15, with no daily row.
	seed(t, st, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		SELECT at::timestamptz, at::timestamptz + mins * interval '1 minute', '2026-12-03', nap, mins, 0, 0, mins, 0,
		 '[]'::jsonb, false, now(), 'naps'
		FROM (VALUES ('2026-12-03 01:20+05:30', false, 300), ('2026-12-03 17:10+05:30', true, 15)) v(at, nap, mins)`)
	const compare = `{"metrics":["sleepWithNapsMins"],"from":"2026-12-10","to":"2026-12-11",
		"compareFrom":"2026-12-03","compareTo":"2026-12-04"}`
	for _, tc := range []struct {
		tools map[string]ai.Tool
		wants []string
	}{
		{ask, []string{`"period":{"avg":"3 h 45 min"`, `"comparison":{"avg":"5 h 15 min"`, `"avgChange":"-1 h 30 min"`}},
		{mcp, []string{`"period":{"avg":225,`, `"comparison":{"avg":315,`, `"avgChange":-90,`}},
	} {
		got, _ := runTool(t, tc.tools, "compare_periods", compare)
		for _, want := range tc.wants {
			if !strings.Contains(got, want) {
				t.Errorf("no %s in %s", want, got)
			}
		}
	}
}

func TestAsleepByDayCountsEverySegmentOfASplitNight(t *testing.T) {
	sleep := func(day string, nap bool, mins int) store.SleepMetric {
		return store.SleepMetric{DayKey: day, Row: health.SleepRow{IsNap: nap, TotalMins: mins}}
	}
	got := asleepByDay([]store.SleepMetric{
		sleep("2026-12-10", false, 240), sleep("2026-12-10", false, 150), sleep("2026-12-10", true, 30),
		sleep("2026-12-11", true, 0),
	})
	if want := map[string]int{"2026-12-10": 420, "2026-12-11": 0}; !maps.Equal(got, want) {
		t.Errorf("asleep = %v, want %v", got, want)
	}
}

func TestSleepToolsTellASplitNightFromItsLongestSession(t *testing.T) {
	st := testStore(t)
	seedSession(t, st, "split")
	seed(t, st, `INSERT INTO daily_metrics (day_key, sleep_mins, nap_count) VALUES ('2026-12-10', 390, 1)`)
	seed(t, st, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		SELECT at::timestamptz, at::timestamptz + mins * interval '1 minute', '2026-12-10', nap, mins, 0, 0, mins, 0,
		 '[]'::jsonb, false, now(), 'split'
		FROM (VALUES ('2026-12-10 00:10+05:30', false, 240), ('2026-12-10 05:20+05:30', false, 150),
			('2026-12-10 14:05+05:30', true, 30)) v(at, nap, mins)`)
	tools := toolsAt(st, toolsNow, forAsk)
	for _, tc := range []struct{ tool, args, want string }{
		{"get_day", `{"date":"2026-12-10"}`, `"asleepWithNaps":"7 h","asleepAtNight":"6 h 30 min"`},
		{"get_night", `{"date":"2026-12-10"}`, `"asleepAtNight":"6 h 30 min","asleepWithNaps":"7 h"`},
		{"get_night", `{"date":"2026-12-10"}`, `"asleep":"4 h"`},
		{"get_days", `{"metrics":["sleepWithNapsMins","sleepMins"],"from":"2026-12-10","to":"2026-12-10"}`,
			`["2026-12-10","7 h","6 h 30 min"]`},
	} {
		if got, _ := runTool(t, tools, tc.tool, tc.args); !strings.Contains(got, tc.want) {
			t.Errorf("%s has no %s: %s", tc.tool, tc.want, got)
		}
	}
}

// These are the names MCP clients already read.
func TestMCPToolsKeepTheirNames(t *testing.T) {
	st := testStore(t)
	seedSleepDays(t, st)
	tools := toolsAt(st, toolsNow, forMCP)
	for _, tc := range []struct {
		tool, args string
		path       []string
		keys       string
	}{
		{"get_profile", `{}`, nil,
			"ageYears goals heightCm preferredUnits sex sleepTargetBasis sleepTargetMins timezone today weekStart weightKg"},
		{"get_profile", `{}`, []string{"goals"},
			"activeHoursPerDay activeKcalPerDay sleepMinsPerNight stepsPerDay workoutsPerWeek"},
		{"get_day", `{"date":"2026-12-10"}`, []string{"sleep"},
			"asleepMins awakeMins band deepMins efficiencyPct inBedMins lightMins naps remMins score shortOfTargetMins"},
		{"get_night", `{"date":"2026-12-10"}`, nil, "breathing date naps scoreFactors sleep today vitals"},
		{"get_night", `{"date":"2026-12-10"}`, []string{"sleep"},
			"asleepMins awakeMins band deepMins efficiencyPct end lightMins remMins score start wakeCount wakes"},
		{"get_night", `{"date":"2026-12-10"}`, []string{"naps"}, "asleepMins end start"},
	} {
		text, _ := runTool(t, tools, tc.tool, tc.args)
		var value any
		if err := json.Unmarshal([]byte(text), &value); err != nil {
			t.Fatal(err)
		}
		for _, step := range tc.path {
			value = value.(map[string]any)[step]
		}
		if list, ok := value.([]any); ok {
			value = list[0]
		}
		if got := strings.Join(slices.Sorted(maps.Keys(value.(map[string]any))), " "); got != tc.keys {
			t.Errorf("%s %v has %q, want %q", tc.tool, tc.path, got, tc.keys)
		}
	}
}

// The usual band of the 15th ends at 401.5 minutes: 402 is above it as a
// number, and equal to it as Ask reads it, 6 h 42 min.
func TestUnusualSleepIsBeyondTheShownBound(t *testing.T) {
	st := testStore(t)
	seed(t, st, `INSERT INTO daily_metrics (day_key, sleep_mins)
		SELECT date '2026-11-01' + i, CASE WHEN i < 10 THEN 400 ELSE 402 END FROM generate_series(0, 13) i`)
	seed(t, st, `INSERT INTO daily_metrics (day_key, sleep_mins) VALUES ('2026-11-15', 402), ('2026-11-16', 403)`)
	for reader, want := range map[toolReader]string{
		forAsk: `"unusualDays":[["2026-11-16","6 h 43 min","6 h 40 min","6 h 42 min","above"]]`,
		forMCP: `"unusualDays":[["2026-11-15",402,400,401.5,"above"],["2026-11-16",403,400,402,"above"]]`,
	} {
		got, _ := runTool(t, toolsAt(st, toolsNow, reader), "find_unusual_days",
			`{"metric":"sleepMins","from":"2026-11-15","to":"2026-11-16"}`)
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

// 301.5 and 359.4 minutes: the change is that of the two averages as shown.
func TestSleepAveragesAreHoursAndMinutes(t *testing.T) {
	metric, err := (&aiTools{reader: forAsk}).metric("sleepMins")
	if err != nil {
		t.Fatal(err)
	}
	change := periodChange(metric, toolSummary{Avg: metric.number(new(301.5))}, toolSummary{Avg: metric.number(new(359.4))})
	got, err := json.Marshal(change)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"avg":"5 h 2 min"`, `"avg":"5 h 59 min"`, `"avgChange":"-57 min"`, `"min":null`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}

// A run of 45 min 30 s with zones, two splits and a slower one before it.
func TestWorkoutToolDurations(t *testing.T) {
	detail := &activityDetailResponse{
		StartedAt: "2026-12-10T01:30:00Z", EndedAt: "2026-12-10T02:15:30Z", DurationSec: 2730,
		DistanceM:     new(7000),
		Zones:         []activitydetail.Zone{{Zone: 2, Sec: 750}},
		Splits:        []activitydetail.Split{{Km: 1, Sec: 395}, {Km: 2, Sec: 360}},
		CompareToLast: &activitydetail.Compare{PaceDeltaSec: new(-12)},
	}
	for reader, wants := range map[toolReader][]string{
		forAsk: {`"duration":"45 min 30 s"`, `"avgPacePerKm":"6 min 30 s"`, `"timeInHrZone":{"2":"12 min 30 s"}`,
			`"timePerKm":["6 min 35 s","6 min"]`, `"paceChangePerKm":"-12 s"`},
		forMCP: {`"durationMins":45.5`, `"avgPaceSecPerKm":390`, `"minsInHrZone":{"2":12.5}`,
			`"secsPerKm":[395,360]`, `"paceChangeSecPerKm":-12`},
	} {
		out, _, err := workoutOf(detail, reader)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(got), want) {
				t.Errorf("no %s in %s", want, got)
			}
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
