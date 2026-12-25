package integration

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"testing"
	"time"
)

func seedReadinessDay(t *testing.T, s *stack, day string, score *int, components string) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics (day_key, readiness_components)
		VALUES ($1::date, $2::jsonb)`, day, components); err != nil {
		t.Fatalf("seed readiness day %s: %v", day, err)
	}
	if score != nil {
		seedStrapScore(t, s, day, *score)
	}
}

func scoredComponents(score int, components string) string {
	return fmt.Sprintf(`{"status":"scored","score":%d,"raw":%d.0,"baselineNights":20,"components":%s,"flags":[]}`,
		score, score, components)
}

type verdictBody struct {
	Days []struct {
		DayKey  string  `json:"dayKey"`
		Verdict *string `json:"verdict"`
		Band    *string `json:"readinessBand"`
		Status  string  `json:"readinessStatus"`
	} `json:"days"`
}

func TestDailyMetricsVerdictAndBandBoundaries(t *testing.T) {
	s := newStack(t)
	cases := []struct {
		day   string
		score *int
		want  *string
		band  *string
	}{
		{"2026-10-01", new(59), new("Rest"), new("low")},
		{"2026-10-02", new(60), new("Easy"), new("fair")},
		{"2026-10-03", new(74), new("Easy"), new("fair")},
		{"2026-10-04", new(75), new("Train"), new("good")},
		{"2026-10-05", new(87), new("Train"), new("good")},
		{"2026-10-06", new(88), new("Push"), new("good")},
		{"2026-10-07", nil, nil, nil},
	}
	for _, tc := range cases {
		if tc.score == nil {
			seedReadinessDay(t, s, tc.day, nil,
				`{"status":"calibrating","score":null,"raw":null,"baselineNights":5,"components":[],"flags":[]}`)
			continue
		}
		seedReadinessDay(t, s, tc.day, tc.score, scoredComponents(*tc.score, `[]`))
	}
	rec := s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-10-01&to=2026-10-07")
	if rec.Code != http.StatusOK {
		t.Fatalf("daily-metrics status %d: %s", rec.Code, rec.Body.String())
	}
	var body verdictBody
	decodeRouteBody(t, rec, &body)
	if len(body.Days) != len(cases) {
		t.Fatalf("days = %d, want %d: %s", len(body.Days), len(cases), rec.Body.String())
	}
	for i, tc := range cases {
		got := body.Days[i]
		if got.DayKey != tc.day {
			t.Fatalf("day[%d] = %s, want %s", i, got.DayKey, tc.day)
		}
		if (got.Verdict == nil) != (tc.want == nil) || (got.Verdict != nil && *got.Verdict != *tc.want) {
			t.Fatalf("%s verdict = %v, want %v", tc.day, formatOptional(got.Verdict), formatOptional(tc.want))
		}
		if formatOptional(got.Band) != formatOptional(tc.band) || (got.Status == "scored") != (tc.score != nil) {
			t.Fatalf("%s band = %s status = %s, want %s", tc.day, formatOptional(got.Band), got.Status, formatOptional(tc.band))
		}
	}
	var raw struct {
		Days []map[string]json.RawMessage `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	calibrating := raw.Days[6]
	if value, present := calibrating["verdict"]; !present || string(value) != "null" {
		t.Fatalf("calibrating verdict = %s (present=%v), want null", value, present)
	}
}

func formatOptional(v *string) string {
	if v == nil {
		return "null"
	}
	return *v
}

type recoveryBaselineBody struct {
	Days []struct {
		DayKey           string `json:"dayKey"`
		RecoveryBaseline struct {
			Average      *int `json:"average"`
			NightsScored int  `json:"nightsScored"`
		} `json:"recoveryBaseline"`
	} `json:"days"`
}

func TestDailyMetricsRecoveryBaselineWindow(t *testing.T) {
	s := newStack(t)
	target := time.Date(2026, 10, 15, 0, 0, 0, 0, istZone)
	dayKey := func(offset int) string { return target.AddDate(0, 0, offset).Format("2006-01-02") }
	seedReadinessDay(t, s, dayKey(-31), new(100), scoredComponents(100, `[]`))
	seedReadinessDay(t, s, dayKey(-30), new(50), scoredComponents(50, `[]`))
	seedReadinessDay(t, s, dayKey(-2), nil,
		`{"status":"calibrating","score":null,"raw":null,"baselineNights":5,"components":[],"flags":[]}`)
	seedReadinessDay(t, s, dayKey(-1), new(91), scoredComponents(91, `[]`))
	seedReadinessDay(t, s, dayKey(0), new(10), scoredComponents(10, `[]`))
	seedReadinessDay(t, s, "2030-01-01", nil,
		`{"status":"no_data","score":null,"raw":null,"baselineNights":0,"components":[],"flags":[]}`)

	rec := s.get(t, dashboardClient, "/api/daily-metrics", "from="+dayKey(0)+"&to="+dayKey(0))
	var body recoveryBaselineBody
	decodeRouteBody(t, rec, &body)
	if len(body.Days) != 1 {
		t.Fatalf("days = %s", rec.Body.String())
	}
	baseline := body.Days[0].RecoveryBaseline
	if baseline.NightsScored != 2 || baseline.Average == nil || *baseline.Average != 71 {
		t.Fatalf("baseline = %+v, want average 71 nights 2", baseline)
	}

	rec = s.get(t, dashboardClient, "/api/daily-metrics", "from=2030-01-01&to=2030-01-01")
	var empty recoveryBaselineBody
	decodeRouteBody(t, rec, &empty)
	if len(empty.Days) != 1 {
		t.Fatalf("empty days = %s", rec.Body.String())
	}
	zero := empty.Days[0].RecoveryBaseline
	if zero.NightsScored != 0 || zero.Average != nil {
		t.Fatalf("zero baseline = %+v, want null average and 0 nights", zero)
	}
	var raw struct {
		Days []map[string]json.RawMessage `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	if value, present := raw.Days[0]["recoveryBaseline"]; !present || string(value) == "" {
		t.Fatalf("recoveryBaseline missing: %s", value)
	}
	var baselineRaw map[string]json.RawMessage
	if err := json.Unmarshal(raw.Days[0]["recoveryBaseline"], &baselineRaw); err != nil {
		t.Fatalf("decode baseline raw: %v", err)
	}
	if average, present := baselineRaw["average"]; !present || string(average) != "null" {
		t.Fatalf("average = %s (present=%v), want null", average, present)
	}
}

type contributorBody struct {
	Name    string     `json:"name"`
	Value   *float64   `json:"value"`
	Delta   *float64   `json:"delta"`
	Z       *float64   `json:"z"`
	Series7 []*float64 `json:"series7"`
	Effect  *string    `json:"effect"`
}

type contributorsBody struct {
	Days []struct {
		DayKey              string `json:"dayKey"`
		ReadinessComponents *struct {
			Components []contributorBody `json:"components"`
		} `json:"readinessComponents"`
	} `json:"days"`
}

func TestDailyMetricsContributorEffectAndSeries7(t *testing.T) {
	s := newStack(t)
	seedReadinessDay(t, s, "2026-10-09", nil,
		`{"status":"calibrating","score":null,"raw":null,"baselineNights":5,"components":[{"name":"hrv","value":48}],"flags":[]}`)
	seedReadinessDay(t, s, "2026-10-10", nil,
		`{"status":"calibrating","score":null,"raw":null,"baselineNights":5,"components":[{"name":"hrv","value":49}],"flags":[]}`)
	seedReadinessDay(t, s, "2026-10-11", nil,
		`{"status":"calibrating","score":null,"raw":null,"baselineNights":5,"components":[{"name":"hrv","value":50}],"flags":[]}`)
	seedReadinessDay(t, s, "2026-10-13", nil,
		`{"status":"calibrating","score":null,"raw":null,"baselineNights":5,"components":[{"name":"hrv","value":52}],"flags":[]}`)
	seedReadinessDay(t, s, "2026-10-14", nil,
		`{"status":"calibrating","score":null,"raw":null,"baselineNights":5,"components":[{"name":"hrv","value":null}],"flags":[]}`)
	components := `[
		{"name":"hrv","value":50,"center":3.8,"z":0.5},
		{"name":"hrv_balance","value":1,"center":1.5,"z":-0.5},
		{"name":"sleeping_hr","value":60,"center":56,"z":1},
		{"name":"resp_rate","value":14,"center":14},
		{"name":"skin_temp","value":0.75,"center":0.25,"z":-0.7},
		{"name":"sleep","value":80},
		{"name":"load","value":20}
	]`
	seedReadinessDay(t, s, "2026-10-15", new(70), scoredComponents(70, components))

	rec := s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-10-15&to=2026-10-15")
	var body contributorsBody
	decodeRouteBody(t, rec, &body)
	if len(body.Days) != 1 || body.Days[0].ReadinessComponents == nil {
		t.Fatalf("daily = %s", rec.Body.String())
	}
	got := map[string]contributorBody{}
	for _, comp := range body.Days[0].ReadinessComponents.Components {
		got[comp.Name] = comp
	}
	checks := []struct {
		name   string
		delta  *float64
		effect *string
	}{
		{"hrv", new(50 - math.Exp(3.8)), new("helping")},
		{"hrv_balance", new(-0.5), new("holdingBackALittle")},
		{"sleeping_hr", new(4.0), new("holdingBack")},
		{"resp_rate", new(0.0), nil},
		{"skin_temp", new(0.5), new("holdingBackALittle")},
		{"sleep", nil, nil},
		{"load", nil, nil},
	}
	for _, tc := range checks {
		comp, ok := got[tc.name]
		if !ok {
			t.Fatalf("component %s missing: %s", tc.name, rec.Body.String())
		}
		if !equalFloatPtr(comp.Delta, tc.delta) {
			t.Fatalf("%s delta = %v, want %v", tc.name, formatFloatPtr(comp.Delta), formatFloatPtr(tc.delta))
		}
		if !equalString(comp.Effect, tc.effect) {
			t.Fatalf("%s effect = %v, want %v", tc.name, formatString(comp.Effect), formatString(tc.effect))
		}
	}
	hrv := got["hrv"]
	wantSeries := []*float64{new(48.0), new(49.0), new(50.0), nil, new(52.0), nil, new(50.0)}
	if len(hrv.Series7) != len(wantSeries) {
		t.Fatalf("hrv series7 = %v, want %v", hrv.Series7, wantSeries)
	}
	for i := range wantSeries {
		if !equalFloatPtr(hrv.Series7[i], wantSeries[i]) {
			t.Fatalf("hrv series7[%d] = %v, want %v", i,
				formatFloatPtr(hrv.Series7[i]), formatFloatPtr(wantSeries[i]))
		}
	}
}

func equalFloatPtr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func formatFloatPtr(v *float64) string {
	if v == nil {
		return "null"
	}
	return fmt.Sprintf("%v", *v)
}

func equalString(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func formatString(v *string) string {
	if v == nil {
		return "null"
	}
	return *v
}

type sleepDebtBody struct {
	Days []struct {
		DayKey       string `json:"dayKey"`
		SleepDebtMin *int   `json:"sleepDebtMin"`
	} `json:"days"`
}

func sleepDebtOf(t *testing.T, s *stack, dayKey string) *int {
	t.Helper()
	rec := s.get(t, dashboardClient, "/api/daily-metrics", "from="+dayKey+"&to="+dayKey)
	var body sleepDebtBody
	decodeRouteBody(t, rec, &body)
	if len(body.Days) != 1 {
		t.Fatalf("daily-metrics %s = %s", dayKey, rec.Body.String())
	}
	return body.Days[0].SleepDebtMin
}

func TestDailyMetricsSleepDebtFollowsSleepEdit(t *testing.T) {
	s := newStack(t)
	execute(t, s, `INSERT INTO profile (sleep_need_min) VALUES (480)`)
	day, dayKey, start, _, _ := sleepTrimFixture(t, s)
	id := sleepID(day, "m", start)
	execute(t, s, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, score, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		VALUES
		('2026-12-05T10:00:00Z', '2026-12-05T10:30:00Z', '2026-12-05', true, NULL, 30, 0, 0, 30, 0,
		 '[]'::jsonb, false, '2026-12-05T10:30:00Z', 'sleep-stages')`)

	debt := sleepDebtOf(t, s, dayKey)
	if debt == nil || *debt != 30 {
		t.Fatalf("sleepDebtMin before edit = %v, want 30", formatIntPtr(debt))
	}

	rec := patchSleep(t, s, appClient, id, `{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status %d: %s", rec.Code, rec.Body.String())
	}
	debt = sleepDebtOf(t, s, dayKey)
	if debt == nil || *debt != 150 {
		t.Fatalf("sleepDebtMin after trim = %v, want 150", formatIntPtr(debt))
	}

	execute(t, s, `INSERT INTO goals (steps, sleep_min, active_hours, workouts_per_week, active_kcal)
		VALUES (8000, 510, 8, 3, 400)`)
	debt = sleepDebtOf(t, s, dayKey)
	if debt == nil || *debt != 180 {
		t.Fatalf("sleepDebtMin with goal = %v, want 180", formatIntPtr(debt))
	}
}

func TestDailyMetricsSleepDebtNullWithoutTargetOrSleep(t *testing.T) {
	t.Run("no target", func(t *testing.T) {
		s := newStack(t)
		_, dayKey, _, _, _ := sleepTrimFixture(t, s)
		if debt := sleepDebtOf(t, s, dayKey); debt != nil {
			t.Fatalf("sleepDebtMin = %d, want null without target", *debt)
		}
	})
	t.Run("no sleep", func(t *testing.T) {
		s := newStack(t)
		execute(t, s, `INSERT INTO profile (sleep_need_min) VALUES (480)`)
		seedReadinessDay(t, s, "2026-12-05", nil,
			`{"status":"no_data","score":null,"raw":null,"baselineNights":0,"components":[],"flags":[]}`)
		if debt := sleepDebtOf(t, s, "2026-12-05"); debt != nil {
			t.Fatalf("sleepDebtMin = %d, want null without sleep", *debt)
		}
	})
}

func formatIntPtr(v *int) string {
	if v == nil {
		return "null"
	}
	return fmt.Sprintf("%d", *v)
}
