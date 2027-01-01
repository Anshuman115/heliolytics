package integration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpTransport struct{}

func (mcpTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	authorize(r, auth.ClientMCP)
	return http.DefaultTransport.RoundTrip(r)
}

// toolCaller asks the tools over /mcp and keeps every answer.
type toolCaller struct {
	session *mcp.ClientSession
	answers []string
}

func newToolCaller(t *testing.T, s *stack) *toolCaller {
	t.Helper()
	if err := s.db.AddDevice(t.Context(), "Claude", auth.ClientMCP,
		sha256.Sum256([]byte(testToken(auth.ClientMCP)))); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(s.handler)
	t.Cleanup(server.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: mcpTransport{}}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return &toolCaller{session: session}
}

func (c *toolCaller) call(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	result, err := c.session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if result.IsError {
		t.Fatalf("%s %v: %s", name, args, text)
	}
	c.answers = append(c.answers, text)
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: %v (%s)", name, err, text)
	}
	return out
}

// dig walks decoded JSON by key or index. A null on the way gives nil.
func dig(value any, path ...any) any {
	for _, step := range path {
		switch step := step.(type) {
		case string:
			object, _ := value.(map[string]any)
			value = object[step]
		case int:
			list, _ := value.([]any)
			if step >= len(list) {
				return nil
			}
			value = list[step]
		}
	}
	return value
}

func has(value any, key string) bool {
	object, _ := value.(map[string]any)
	_, ok := object[key]
	return ok
}

// sameValues checks pairs of a tool path and a route path. present demands a
// value on both sides.
func sameValues(t *testing.T, what string, tool, route any, present bool, pairs map[string]string) {
	t.Helper()
	for toolKey, routeKey := range pairs {
		if !has(tool, toolKey) || !has(route, routeKey) {
			t.Errorf("%s: %s or %s is not in the answer", what, toolKey, routeKey)
			continue
		}
		got, want := dig(tool, toolKey), dig(route, routeKey)
		if !reflect.DeepEqual(got, want) || present && got == nil {
			t.Errorf("%s: %s = %v, the route's %s = %v", what, toolKey, got, routeKey, want)
		}
	}
}

const (
	toolFullDay    = "2026-12-05"
	toolNightless  = "2026-12-06"
	toolSecretName = "Zanthippe Q"
)

func seedToolDays(t *testing.T, s *stack) (runID string) {
	t.Helper()
	putProfileOK(t, s, fmt.Sprintf(`{"name":%q,"birthDate":"1996-01-01","sex":"male","heightCm":175,"weightKg":70}`,
		toolSecretName), http.StatusNoContent)
	sleepTrimFixture(t, s)
	runID = seedRouteRun(t, s)
	execute(t, s, `UPDATE phone_workouts SET distance_m = 2100`)
	seedSampleSession(t, s, "tool-samples")
	night := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	for minute := range 8 * 60 {
		seedMinuteHR(t, s, "tool-samples", "0x01", night.Add(time.Duration(minute)*time.Minute), 50+minute%7)
	}
	seedHRV(t, s, "tool-samples", night.Add(3*time.Hour), 48.25)
	for offset := 1; offset <= 25; offset++ {
		day := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -offset).Format(health.DateLayout)
		execute(t, s, fmt.Sprintf(`INSERT INTO daily_metrics
			(day_key, hrv_rmssd_ms, resting_hr, resp_rate, skin_temp_dev_c, sleep_score, steps)
			VALUES ('%s', %d.37, %d, 14.5, 0.12, %d, %d)`, day, 40+offset%9, 52+offset%5, 70+offset%11, 5000+97*offset))
		seedStrapScore(t, s, day, 60+offset)
	}
	execute(t, s, `UPDATE daily_metrics SET steps = 9876, avg_hr = 71.26, resting_hr = 51.4, hrv_rmssd_ms = 62.37,
		resp_rate = 13.27, spo2_avg = 96.44, stress_avg = 28.31, skin_temp_dev_c = -0.27, trimp = 83.19
		WHERE day_key = '2026-12-05'`)
	execute(t, s, `INSERT INTO daily_energy (day_key, total_kcal) VALUES ('2026-12-05', 2311)
		ON CONFLICT (day_key) DO UPDATE SET total_kcal = 2311`)
	execute(t, s, `INSERT INTO check_ins (day_key, score, answered_at) VALUES ('2026-12-05', 4, now())`)
	execute(t, s, `INSERT INTO goals (steps, sleep_min, active_hours, workouts_per_week, active_kcal)
		VALUES (9000, 450, 9, 4, 500)`)
	seedStrapScore(t, s, toolFullDay, 71)
	return runID
}

// dayPairs maps a day row to the keys of get_day.
var (
	dayRecoveryPairs = map[string]string{"score": "readiness", "band": "readinessBand", "verdict": "verdict"}
	daySleepPairs    = map[string]string{
		"score": "sleepScore", "asleepMins": "sleepMins", "deepMins": "sleepDeepMins", "remMins": "sleepRemMins",
		"lightMins": "sleepLightMins", "awakeMins": "sleepWakeMins", "inBedMins": "timeInBedMins",
		"efficiencyPct": "sleepEfficiencyPct",
	}
	dayActivityPairs = map[string]string{
		"steps": "steps", "dayCaloriesKcal": "dayCaloriesKcal", "trainingLoad": "trainingLoad",
		"stressAvg": "stressAvg", "avgHrBpm": "avgHr", "spo2AvgPct": "spo2Avg",
	}
	metricRowKeys = map[string]string{
		"readiness": "readiness", "sleepScore": "sleepScore", "hrv": "hrvRmssd", "restingHr": "restingHr", "stressAvg": "stressAvg",
		"steps": "steps", "sleepMins": "sleepMins", "sleepDeepMins": "sleepDeepMins", "sleepRemMins": "sleepRemMins",
		"timeInBedMins": "timeInBedMins", "sleepEfficiencyPct": "sleepEfficiencyPct", "respRate": "respRate", "spo2Avg": "spo2Avg",
		"skinTempDeviationC": "skinTempDeviationC", "avgHr": "avgHr", "trainingLoad": "trainingLoad", "dayCaloriesKcal": "dayCaloriesKcal",
	}
)

func TestToolsMatchTheScreens(t *testing.T) {
	s := newStack(t)
	runID := seedToolDays(t, s)
	tools := newToolCaller(t, s)
	route := func(path, query string) map[string]any {
		t.Helper()
		var out map[string]any
		decodeRouteBody(t, s.get(t, dashboardClient, path, query), &out)
		return out
	}

	for _, day := range []string{toolFullDay, toolNightless} {
		full := day == toolFullDay
		row := dig(route("/api/daily-metrics", "from="+day+"&to="+day), "days", 0)
		got := tools.call(t, "get_day", map[string]any{"date": day})
		sameValues(t, day+" recovery", got["recovery"], row, full, dayRecoveryPairs)
		sameValues(t, day+" recovery", got["recovery"], dig(row, "recoveryBaseline"), true,
			map[string]string{"averageOf30DaysBefore": "average", "daysInAverage": "nightsScored"})
		sameValues(t, day+" sleep", got["sleep"], row, full, daySleepPairs)
		sameValues(t, day+" activity", got["activity"], row, full, dayActivityPairs)
		normal := route("/api/your-normal", "date="+day)
		for i, signal := range dig(normal, "signals").([]any) {
			sameValues(t, day+" overnight", dig(got, "overnight", i), signal, full,
				map[string]string{"signal": "label", "value": "today", "usualLow": "low", "usualHigh": "high", "nightsInUsual": "nightsCounted"})
		}

		night := tools.call(t, "get_night", map[string]any{"date": day})
		if !full {
			if dig(got, "sleep", "score") != nil || night["sleep"] != nil || night["vitals"] != nil {
				t.Errorf("a missing night has values: %v / %v", got["sleep"], night)
			}
			continue
		}
		if dig(got, "checkInFeeling1to5") != 4.0 || dig(got, "activity", "stepsGoal") != 9000.0 {
			t.Errorf("check-in or goal is wrong: %v", got)
		}
		score := route("/api/sleep/"+day+"/score", "")
		sameValues(t, "night score", night["sleep"], score, true, map[string]string{"score": "score", "band": "band"})
		factors := dig(score, "factors").([]any)
		for i, factor := range factors {
			sameValues(t, "night factor", dig(night, "scoreFactors", i), factor, true,
				map[string]string{"factor": "key", "mins": "value", "rating": "rating"})
		}
		sameValues(t, "night vitals", night["vitals"], route("/api/nights/"+day+"/vitals", ""), true,
			map[string]string{"hrvMs": "hrv", "avgHrAsleepBpm": "hrAvgAsleep", "lowestHrBpm": "hrMin"})
		main := dig(route("/api/sleep", "from="+day+"&to="+day), "days", 0, "main")
		sameValues(t, "night stages", night["sleep"], main, true,
			map[string]string{"asleepMins": "totalMins", "deepMins": "deepMins", "remMins": "remMins", "lightMins": "lightMins", "awakeMins": "wakeMins"})
		if pct := dig(night, "sleep", "efficiencyPct"); pct == nil || pct != dig(got, "sleep", "efficiencyPct") {
			t.Errorf("night efficiency = %v, the day has %v", pct, dig(got, "sleep", "efficiencyPct"))
		}
		if dig(night, "sleep", "start") != "2026-12-05 22:30" || dig(night, "sleep", "end") != "2026-12-06 06:30" ||
			dig(night, "sleep", "wakeCount") != 1.0 || dig(night, "sleep", "wakes", 0, "at") != "04:30" ||
			dig(night, "sleep", "wakes", 0, "mins") != 60.0 {
			t.Errorf("night times = %v", night["sleep"])
		}
	}

	checkToolRanges(t, tools, route)
	checkToolWorkout(t, tools, route, runID)

	profile := tools.call(t, "get_profile", nil)
	sameValues(t, "profile", profile, route("/api/profile", ""), true,
		map[string]string{"heightCm": "heightCm", "weightKg": "weightKg", "sex": "sex"})
	// Only the target the sleep score uses, or a model quotes the wrong one.
	if _, extra := profile["sleepNeedMins"]; extra || profile["sleepTargetMins"] != dig(route("/api/goals", ""), "sleepMin") {
		t.Errorf("profile sleep target = %v", profile)
	}
	if profile["ageYears"] == nil || dig(profile, "goals", "stepsPerDay") != 9000.0 {
		t.Errorf("profile = %v", profile)
	}

	answers := strings.Join(tools.answers, "\n")
	for _, secret := range []string{"Zanthippe", "1996-01-01", "12.97", "77.59", "02:00:00:00:00:01", "w_route_run"} {
		if strings.Contains(answers, secret) {
			t.Errorf("a tool answer has %q", secret)
		}
	}
}

func checkToolRanges(t *testing.T, tools *toolCaller, route func(path, query string) map[string]any) {
	t.Helper()
	const from, to = "2026-11-28", toolNightless
	rows := map[string]any{}
	for _, row := range dig(route("/api/daily-metrics", "from=2026-10-20&to="+to), "days").([]any) {
		rows[dig(row, "dayKey").(string)] = row
	}
	for metric, rowKey := range metricRowKeys {
		days := tools.call(t, "get_days", map[string]any{"metrics": []string{metric}, "from": from, "to": to})
		listed := days["rows"].([]any)
		if len(listed) != 9 || days["daysInRange"] != 9.0 {
			t.Fatalf("%s: %d rows for 9 days", metric, len(listed))
		}
		counted := 0.0
		for _, entry := range listed {
			day := dig(entry, 0).(string)
			if got, want := dig(entry, 1), dig(rows[day], rowKey); !reflect.DeepEqual(got, want) {
				t.Errorf("get_days %s on %s = %v, the day row has %v", metric, day, got, want)
			}
			if dig(entry, 1) != nil {
				counted++
			}
		}
		key := dig(days, "columns", 1).(string)
		if dig(days, "summary", key, "daysWithData") != counted || counted == 0 {
			t.Errorf("%s: %v days counted, want %v", metric, dig(days, "summary", key, "daysWithData"), counted)
		}
	}

	// The total with naps is the night and the naps that the sleep route lists.
	slept := map[string]float64{}
	for _, day := range dig(route("/api/sleep", "from="+from+"&to="+to), "days").([]any) {
		sessions := dig(day, "naps").([]any)
		if main := dig(day, "main"); main != nil {
			sessions = append(sessions, main)
		}
		for _, session := range sessions {
			slept[dig(day, "dayKey").(string)] += dig(session, "totalMins").(float64)
		}
	}
	if len(slept) == 0 {
		t.Fatal("the route has no sleep")
	}
	withNaps := tools.call(t, "get_days", map[string]any{"metrics": []string{"sleepWithNapsMins"}, "from": from, "to": to})
	for _, entry := range withNaps["rows"].([]any) {
		var want any
		if total, ok := slept[dig(entry, 0).(string)]; ok {
			want = total
		}
		if got := dig(entry, 1); got != want {
			t.Errorf("get_days with naps on %v = %v, the sleep route has %v", dig(entry, 0), got, want)
		}
	}

	// A Monday to Sunday week has the average of the year trend.
	const monday, sunday = "2026-11-23", "2026-11-29"
	for _, metric := range []string{"readiness", "hrv", "restingHr", "sleepScore", "steps"} {
		trend := route("/api/metrics/"+metric+"/trend", "range=year")
		weeks := dig(tools.call(t, "get_trend", map[string]any{"metric": metric}), "weeksOldestFirst").([]any)
		points := trend["points"].([]any)
		if len(weeks) != len(points) {
			t.Fatalf("%s: %d weeks, the route has %d", metric, len(weeks), len(points))
		}
		var weekAvg any
		for i, point := range points {
			want := []any{dig(point, "weekStart"), dig(point, "avg"), dig(point, "daysWithData")}
			if got := weeks[len(weeks)-1-i]; !reflect.DeepEqual(got, want) {
				t.Errorf("%s week = %v, the route has %v", metric, got, want)
			}
			if dig(point, "weekStart") == monday {
				weekAvg = dig(point, "avg")
			}
		}
		compared := dig(tools.call(t, "compare_periods", map[string]any{
			"metrics": []string{metric}, "from": monday, "to": sunday, "compareFrom": "2026-11-16", "compareTo": "2026-11-22",
		}), "metrics", 0)
		if weekAvg == nil || dig(compared, "period", "avg") != weekAvg || dig(compared, "comparison", "daysWithData") != 7.0 {
			t.Errorf("%s: compared week = %v, the trend has %v", metric, compared, weekAvg)
		}
	}

	states := map[string]string{}
	for _, entry := range dig(tools.call(t, "find_unusual_days",
		map[string]any{"metric": "hrv", "from": "2026-11-28", "to": toolFullDay}), "unusualDays").([]any) {
		states[dig(entry, 0).(string)] = dig(entry, 4).(string)
	}
	if states[toolFullDay] != "above" {
		t.Errorf("unusual days = %v, want %s above", states, toolFullDay)
	}
}

func checkToolWorkout(t *testing.T, tools *toolCaller, route func(path, query string) map[string]any, id string) {
	t.Helper()
	listed := tools.call(t, "list_workouts", map[string]any{"from": toolNightless, "to": toolNightless, "sport": "run"})
	row := dig(route("/api/activities", "from="+toolNightless+"&to="+toolNightless), "activities", 0)
	entry := map[string]any{}
	for i, column := range listed["columns"].([]any) {
		entry[column.(string)] = dig(listed, "workouts", 0, i)
	}
	sameValues(t, "workout row", entry, row, false, map[string]string{
		"id": "id", "day": "dayKey", "avgHrBpm": "avgHr", "maxHrBpm": "maxHr", "caloriesKcal": "calories",
		"trainingLoad": "trainingLoad", "loadVsUsual": "loadVsUsual",
	})
	if entry["id"] != id || entry["sport"] != "Run" || entry["start"] != "09:30" || dig(listed, "totalsBySport", 0, "count") != 1.0 {
		t.Errorf("listed workout = %v", listed)
	}

	detail := route("/api/activities/"+id, "")
	workout := tools.call(t, "get_workout", map[string]any{"id": id})
	sameValues(t, "workout", workout, detail, false, map[string]string{
		"avgHrBpm": "avgHr", "maxHrBpm": "maxHr", "caloriesKcal": "calories", "trainingLoad": "trainingLoad",
		"usualTrainingLoad": "loadUsual", "recoveryHours": "recoveryHours", "hrDropAfterBpm": "hrDropBpm",
	})
	if seconds := dig(detail, "durationSec").(float64); dig(workout, "durationMins") != seconds/60 ||
		dig(workout, "distanceKm") != dig(detail, "distanceM").(float64)/1000 || workout["avgPaceSecPerKm"] == nil {
		t.Errorf("workout = %v, the route has %v", workout, detail)
	}
	splits := detail["splits"].([]any)
	if len(splits) == 0 {
		t.Fatal("the route has no splits")
	}
	for i, split := range splits {
		if dig(workout, "secsPerKm", i) != dig(split, "sec") {
			t.Errorf("split %d = %v, want %v", i, dig(workout, "secsPerKm", i), dig(split, "sec"))
		}
	}
}

func TestToolsOnAnEmptyDatabase(t *testing.T) {
	tools := newToolCaller(t, newStack(t))
	day := tools.call(t, "get_day", nil)
	if day["hasData"] != false || day["recovery"] != nil || day["sleep"] != nil || day["checkInFeeling1to5"] != nil {
		t.Errorf("get_day = %v", day)
	}
	if night := tools.call(t, "get_night", nil); night["sleep"] != nil || night["vitals"] != nil {
		t.Errorf("get_night = %v", night)
	}
	dates := map[string]any{"from": "2026-12-01", "to": "2026-12-07"}
	with := func(extra map[string]any) map[string]any {
		for key, value := range dates {
			extra[key] = value
		}
		return extra
	}
	days := tools.call(t, "get_days", with(map[string]any{"metrics": []string{"hrv", "dayCaloriesKcal", "regularity"}}))
	if dig(days, "summary", "hrvMs", "avg") != nil || dig(days, "summary", "hrvMs", "daysWithData") != 0.0 ||
		len(days["rows"].([]any)) != 7 || dig(days, "rows", 0, 1) != nil {
		t.Errorf("get_days = %v", days)
	}
	compared := tools.call(t, "compare_periods", with(map[string]any{
		"metrics": []string{"steps"}, "compareFrom": "2026-11-01", "compareTo": "2026-11-07"}))
	if dig(compared, "metrics", 0, "avgChange") != nil || dig(compared, "metrics", 0, "avgChangePct") != nil {
		t.Errorf("compare_periods = %v", compared)
	}
	if trend := tools.call(t, "get_trend", map[string]any{"metric": "readiness"}); trend["weeksWithData"] != 0.0 {
		t.Errorf("get_trend = %v", trend)
	}
	if unusual := tools.call(t, "find_unusual_days", with(map[string]any{"metric": "hrv"})); unusual["daysChecked"] != 0.0 {
		t.Errorf("find_unusual_days = %v", unusual)
	}
	if workouts := tools.call(t, "list_workouts", with(map[string]any{})); workouts["count"] != 0.0 {
		t.Errorf("list_workouts = %v", workouts)
	}
	profile := tools.call(t, "get_profile", nil)
	if profile["ageYears"] != nil || profile["goals"] != nil || profile["today"] != health.DayOf(time.Now()).Format(health.DateLayout) {
		t.Errorf("get_profile = %v", profile)
	}
}
