package integration

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

type sleepScoreFactorJSON struct {
	Key    string  `json:"key"`
	Label  *string `json:"label"`
	Value  *int    `json:"value"`
	Unit   *string `json:"unit"`
	Need   *int    `json:"need"`
	Rating *string `json:"rating"`
}

type sleepScoreThresholdsJSON struct {
	OnTrackPct     *int `json:"onTrackPct"`
	HoldingBackPct *int `json:"holdingBackPct"`
	Awake          *struct {
		HelpingMaxMin     *int `json:"helpingMaxMin"`
		OnTrackMaxMin     *int `json:"onTrackMaxMin"`
		HoldingBackMaxMin *int `json:"holdingBackMaxMin"`
	} `json:"awake"`
}

type sleepScoreRouteJSON struct {
	DayKey     string                    `json:"dayKey"`
	Score      *int                      `json:"score"`
	Band       *string                   `json:"band"`
	Factors    []sleepScoreFactorJSON    `json:"factors"`
	Thresholds *sleepScoreThresholdsJSON `json:"thresholds"`
}

type nightVitalsPointJSON struct {
	Ts    string  `json:"ts"`
	Value float64 `json:"value"`
}

type nightVitalsRouteJSON struct {
	DayKey       string                 `json:"dayKey"`
	SleepStart   *string                `json:"sleepStart"`
	SleepEnd     *string                `json:"sleepEnd"`
	HrMin        *int                   `json:"hrMin"`
	HrMinAt      *string                `json:"hrMinAt"`
	HrAvgAsleep  *int                   `json:"hrAvgAsleep"`
	Hrv          *float64               `json:"hrv"`
	HrSeries     []nightVitalsPointJSON `json:"hrSeries"`
	BreathSeries []nightVitalsPointJSON `json:"breathSeries"`
}

func getSleepScore(t *testing.T, s *stack, client auth.Client, day string) sleepScoreRouteJSON {
	t.Helper()
	rec := s.get(t, client, "/api/sleep/"+day+"/score", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sleep/%s/score status %d: %s", day, rec.Code, rec.Body.String())
	}
	var body sleepScoreRouteJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode sleep score: %v", err)
	}
	return body
}

func getNightVitals(t *testing.T, s *stack, client auth.Client, day string) nightVitalsRouteJSON {
	t.Helper()
	rec := s.get(t, client, "/api/nights/"+day+"/vitals", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET nights/%s/vitals status %d: %s", day, rec.Code, rec.Body.String())
	}
	var body nightVitalsRouteJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode night vitals: %v", err)
	}
	return body
}

func seedSampleSession(t *testing.T, s *stack, id string) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO sync_sessions
		(session_id, device_mac, started_at, ended_at, catalog)
		VALUES ($1, '02:00:00:00:00:01', '2026-01-01T00:00:00Z', '2027-01-01T00:00:00Z',
		        '{"chunked":[]}'::jsonb)`, id); err != nil {
		t.Fatalf("seed sync session: %v", err)
	}
}

func seedMinuteHR(t *testing.T, s *stack, sessionID, source string, at time.Time, bpm int) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO heart_rate_samples
		(sampled_at, source, bpm, session_id, observed_at)
		VALUES ($1, $2, $3, $4, $1)`, at, source, bpm, sessionID); err != nil {
		t.Fatalf("seed heart rate: %v", err)
	}
}

func seedHRV(t *testing.T, s *stack, sessionID string, at time.Time, rmssd float64) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO hrv_samples
		(sampled_at, rmssd_ms, session_id, observed_at)
		VALUES ($1, $2, $3, $1)`, at, rmssd, sessionID); err != nil {
		t.Fatalf("seed hrv: %v", err)
	}
}

func seedResp(t *testing.T, s *stack, sessionID string, at time.Time, brMin float64) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO resp_samples
		(sampled_at, br_min, session_id, observed_at)
		VALUES ($1, $2, $3, $1)`, at, brMin, sessionID); err != nil {
		t.Fatalf("seed respiration: %v", err)
	}
}

func factorByKey(t *testing.T, score sleepScoreRouteJSON, key string) sleepScoreFactorJSON {
	t.Helper()
	for _, factor := range score.Factors {
		if factor.Key == key {
			return factor
		}
	}
	t.Fatalf("factor %q missing in %+v", key, score.Factors)
	return sleepScoreFactorJSON{}
}

func assertEmptyNightRaw(t *testing.T, s *stack, day string) {
	t.Helper()
	rec := s.get(t, dashboardClient, "/api/nights/"+day+"/vitals", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty vitals status %d: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode empty vitals: %v", err)
	}
	if string(raw["dayKey"]) != `"`+day+`"` {
		t.Fatalf("empty dayKey = %s", raw["dayKey"])
	}
	for _, key := range []string{"sleepStart", "sleepEnd", "hrMin", "hrMinAt", "hrAvgAsleep", "hrv"} {
		if string(raw[key]) != "null" {
			t.Fatalf("empty %s = %s, want null", key, raw[key])
		}
	}
	for _, key := range []string{"hrSeries", "breathSeries"} {
		if string(raw[key]) != "[]" {
			t.Fatalf("empty %s = %s, want []", key, raw[key])
		}
	}
}

func TestNightVitalsLowAwakeHRExcludedAndDeletedEmpty(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, istZone)
	start := time.Date(2026, 12, 5, 23, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 6, 0, 0, 0, time.UTC)
	assertEmptyNightRaw(t, s, "2026-12-06")

	stages := []sleepTestStage{
		{start, start.Add(30 * time.Minute), 7},
		{start.Add(30 * time.Minute), start.Add(60 * time.Minute), 4},
		{start.Add(60 * time.Minute), start.Add(90 * time.Minute), 5},
		{start.Add(90 * time.Minute), start.Add(120 * time.Minute), 8},
		{start.Add(120 * time.Minute), start.Add(138 * time.Minute), 7},
		{start.Add(138 * time.Minute), end, 4},
	}
	uploadSleepRecord(t, s, "vitals-night",
		sleepStagedRecord(t, day, start, end, 81, stages), start, end)
	id := sleepID(day, "m", start)

	seedSampleSession(t, s, "vitals-samples")
	seedMinuteHR(t, s, "vitals-samples", "0x01", time.Date(2026, 12, 5, 23, 10, 0, 0, time.UTC), 40)
	seedMinuteHR(t, s, "vitals-samples", "0x01", time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC), 60)
	seedMinuteHR(t, s, "vitals-samples", "0x01", time.Date(2026, 12, 5, 23, 31, 0, 0, time.UTC), 62)
	seedMinuteHR(t, s, "vitals-samples", "0x01", time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC), 54)
	seedMinuteHR(t, s, "vitals-samples", "0x01", time.Date(2026, 12, 6, 0, 1, 0, 0, time.UTC), 52)
	seedMinuteHR(t, s, "vitals-samples", "0x01", time.Date(2026, 12, 6, 0, 2, 0, 0, time.UTC), 52)
	seedMinuteHR(t, s, "vitals-samples", "0x01", time.Date(2026, 12, 6, 1, 5, 0, 0, time.UTC), 41)
	seedMinuteHR(t, s, "vitals-samples", "0x57", time.Date(2026, 12, 6, 0, 5, 0, 0, time.UTC), 30)
	seedHRV(t, s, "vitals-samples", time.Date(2026, 12, 5, 23, 45, 0, 0, time.UTC), 50)
	seedHRV(t, s, "vitals-samples", time.Date(2026, 12, 6, 0, 15, 0, 0, time.UTC), 54)
	seedHRV(t, s, "vitals-samples", time.Date(2026, 12, 6, 1, 20, 0, 0, time.UTC), 52)
	seedResp(t, s, "vitals-samples", time.Date(2026, 12, 5, 23, 5, 0, 0, time.UTC), 20)
	seedResp(t, s, "vitals-samples", time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC), 14.2)
	seedResp(t, s, "vitals-samples", time.Date(2026, 12, 5, 23, 31, 0, 0, time.UTC), 14.4)
	seedResp(t, s, "vitals-samples", time.Date(2026, 12, 6, 0, 5, 0, 0, time.UTC), 15.0)
	seedResp(t, s, "vitals-samples", time.Date(2026, 12, 6, 1, 5, 0, 0, time.UTC), 9.0)

	body := getNightVitals(t, s, dashboardClient, "2026-12-06")
	if body.DayKey != "2026-12-06" || body.SleepStart == nil || *body.SleepStart != "2026-12-05T23:00:00Z" ||
		body.SleepEnd == nil || *body.SleepEnd != "2026-12-06T06:00:00Z" {
		t.Fatalf("sleep bounds = %+v", body)
	}
	if body.HrMin == nil || *body.HrMin != 52 || body.HrMinAt == nil || *body.HrMinAt != "2026-12-06T00:01:00Z" {
		t.Fatalf("hrMin = %v at %v, want 52 at 00:01", body.HrMin, body.HrMinAt)
	}
	if body.HrAvgAsleep == nil || *body.HrAvgAsleep != 56 {
		t.Fatalf("hrAvgAsleep = %v, want 56", body.HrAvgAsleep)
	}
	if body.Hrv == nil || *body.Hrv != 52 {
		t.Fatalf("hrv = %v, want 52", body.Hrv)
	}
	wantHR := []nightVitalsPointJSON{
		{Ts: "2026-12-05T23:30:00Z", Value: 61},
		{Ts: "2026-12-06T00:00:00Z", Value: 52.7},
	}
	if !reflect.DeepEqual(body.HrSeries, wantHR) {
		t.Fatalf("hrSeries = %+v, want %+v", body.HrSeries, wantHR)
	}
	wantBreath := []nightVitalsPointJSON{
		{Ts: "2026-12-05T23:30:00Z", Value: 14.3},
		{Ts: "2026-12-06T00:05:00Z", Value: 15},
	}
	if !reflect.DeepEqual(body.BreathSeries, wantBreath) {
		t.Fatalf("breathSeries = %+v, want %+v", body.BreathSeries, wantBreath)
	}

	rec := deleteSleep(t, s, appClient, id)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status %d: %s", rec.Code, rec.Body.String())
	}
	assertEmptyNightRaw(t, s, "2026-12-06")
	score := getSleepScore(t, s, dashboardClient, "2026-12-06")
	if score.Score != nil || score.Band != nil {
		t.Fatalf("deleted sleep score = %+v, want null score and band", score)
	}
}

func TestSleepScoreAndNightVitalsKeepMidnightSpanningSleepDay(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, istZone)
	start := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	stages := []sleepTestStage{
		{start, start.Add(5 * time.Hour), 4},
		{start.Add(5 * time.Hour), start.Add(7 * time.Hour), 5},
		{start.Add(7 * time.Hour), end, 8},
	}
	uploadSleepRecord(t, s, "midnight-night",
		sleepStagedRecord(t, day, start, end, 81, stages), start, end)
	id := sleepID(day, "m", start)

	score := getSleepScore(t, s, dashboardClient, "2026-12-06")
	if score.DayKey != "2026-12-06" || score.Score == nil || *score.Score != 81 ||
		score.Band == nil || *score.Band != "good" {
		t.Fatalf("score on sleep day = %+v", score)
	}
	vitals := getNightVitals(t, s, dashboardClient, "2026-12-06")
	if vitals.DayKey != "2026-12-06" || vitals.SleepStart == nil ||
		*vitals.SleepStart != "2026-12-05T17:00:00Z" || vitals.SleepEnd == nil ||
		*vitals.SleepEnd != "2026-12-06T01:00:00Z" {
		t.Fatalf("vitals on sleep day = %+v", vitals)
	}
	if prev := getNightVitals(t, s, dashboardClient, "2026-12-05"); prev.SleepStart != nil || len(prev.HrSeries) != 0 {
		t.Fatalf("previous day vitals = %+v, want empty", prev)
	}

	rec := s.get(t, dashboardClient, "/api/sleep", "from=2026-12-06&to=2026-12-06")
	list := sleepJSON(t, rec.Code, rec.Body.Bytes())
	if len(list.Days) != 1 || list.Days[0].DayKey != "2026-12-06" ||
		list.Days[0].Main == nil || list.Days[0].Main.ID != id ||
		list.Days[0].Main.StartedAt != "2026-12-05T17:00:00Z" ||
		list.Days[0].Main.EndedAt != "2026-12-06T01:00:00Z" {
		t.Fatalf("sleep day = %+v", list.Days)
	}
	rec = s.get(t, dashboardClient, "/api/sleep", "from=2026-12-05&to=2026-12-05")
	if prev := sleepJSON(t, rec.Code, rec.Body.Bytes()); len(prev.Days) != 0 {
		t.Fatalf("previous sleep day = %+v, want none", prev.Days)
	}

	session := sleepTimesOf(t, s, dashboardClient, id)
	if session.DayKey != "2026-12-06" || session.Start != "2026-12-05T17:00:00Z" ||
		session.End != "2026-12-06T01:00:00Z" {
		t.Fatalf("GET /api/sleep/<id> = %+v", session)
	}
}

func TestSleepScoreRatingsUnscoredNullAndBadDate(t *testing.T) {
	s := newStack(t)
	goals := `{"steps":10000,"sleepMin":480,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/goals", "", []byte(goals), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT goals status %d: %s", rec.Code, rec.Body.String())
	}
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, istZone)
	start := time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 6, 0, 0, 0, time.UTC)
	stages := []sleepTestStage{
		{start, start.Add(3 * time.Hour), 4},
		{start.Add(3 * time.Hour), start.Add(5 * time.Hour), 5},
		{start.Add(5 * time.Hour), start.Add(7*time.Hour + 42*time.Minute), 8},
		{start.Add(7*time.Hour + 42*time.Minute), end, 7},
	}
	uploadSleepRecord(t, s, "score-night",
		sleepStagedRecord(t, day, start, end, 81, stages), start, end)

	score := getSleepScore(t, s, dashboardClient, "2026-12-06")
	if score.DayKey != "2026-12-06" || score.Score == nil || *score.Score != 81 ||
		score.Band == nil || *score.Band != "good" {
		t.Fatalf("scored night = %+v", score)
	}
	asleep := factorByKey(t, score, "asleep")
	if asleep.Label == nil || *asleep.Label != "Time asleep" || asleep.Value == nil || *asleep.Value != 462 ||
		asleep.Unit == nil || *asleep.Unit != "min" || asleep.Need == nil || *asleep.Need != 480 ||
		asleep.Rating == nil || *asleep.Rating != "onTrack" {
		t.Fatalf("asleep factor = %+v", asleep)
	}
	awake := factorByKey(t, score, "awakeAfterOnset")
	if awake.Label == nil || *awake.Label != "Staying asleep" || awake.Value == nil || *awake.Value != 18 ||
		awake.Unit == nil || *awake.Unit != "min" || awake.Rating == nil || *awake.Rating != "helping" {
		t.Fatalf("awake factor = %+v", awake)
	}
	if score.Thresholds == nil || score.Thresholds.OnTrackPct == nil || *score.Thresholds.OnTrackPct != 90 ||
		score.Thresholds.HoldingBackPct == nil || *score.Thresholds.HoldingBackPct != 75 ||
		score.Thresholds.Awake == nil || score.Thresholds.Awake.HelpingMaxMin == nil ||
		*score.Thresholds.Awake.HelpingMaxMin != 20 || score.Thresholds.Awake.OnTrackMaxMin == nil ||
		*score.Thresholds.Awake.OnTrackMaxMin != 30 || score.Thresholds.Awake.HoldingBackMaxMin == nil ||
		*score.Thresholds.Awake.HoldingBackMaxMin != 45 {
		t.Fatalf("thresholds = %+v", score.Thresholds)
	}

	unscoredDay := time.Date(2026, 12, 7, 0, 0, 0, 0, istZone)
	unscoredStart := time.Date(2026, 12, 6, 22, 0, 0, 0, time.UTC)
	unscoredEnd := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	uploadSleepRecord(t, s, "unscored-night",
		sleepStagedRecord(t, unscoredDay, unscoredStart, unscoredEnd, 0,
			[]sleepTestStage{{unscoredStart, unscoredEnd, 4}}), unscoredStart, unscoredEnd)
	unscored := getSleepScore(t, s, dashboardClient, "2026-12-07")
	if unscored.DayKey != "2026-12-07" || unscored.Score != nil || unscored.Band != nil {
		t.Fatalf("unscored night = %+v, want null score and band", unscored)
	}

	trimDay := time.Date(2026, 12, 8, 0, 0, 0, 0, istZone)
	trimStart := time.Date(2026, 12, 7, 22, 0, 0, 0, time.UTC)
	trimEnd := time.Date(2026, 12, 8, 4, 0, 0, 0, time.UTC)
	uploadSleepRecord(t, s, "trimmed-score-night",
		sleepStagedRecord(t, trimDay, trimStart, trimEnd, 75,
			[]sleepTestStage{{trimStart, trimEnd, 4}}), trimStart, trimEnd)
	trimID := sleepID(trimDay, "m", trimStart)
	rec = patchSleep(t, s, appClient, trimID,
		`{"start":"2026-12-07T23:00:00Z","end":"2026-12-08T03:00:00Z"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH trimmed score night status %d: %s", rec.Code, rec.Body.String())
	}
	trimmed := getSleepScore(t, s, dashboardClient, "2026-12-08")
	if trimmed.Score != nil || trimmed.Band != nil {
		t.Fatalf("trimmed night = %+v, want null score and band", trimmed)
	}

	badCases := []struct {
		name string
		path string
	}{
		{"score bad date", "/api/sleep/bad/score"},
		{"score impossible date", "/api/sleep/2026-13-01/score"},
		{"vitals bad date", "/api/nights/bad/vitals"},
		{"vitals impossible date", "/api/nights/2026-13-01/vitals"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := s.get(t, dashboardClient, tc.path, "")
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
				t.Fatalf("status %d body %s, want 400 invalid_date", rec.Code, rec.Body.String())
			}
		})
	}
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/sleep/2026-12-06/score"},
		{http.MethodPut, "/api/nights/2026-12-06/vitals"},
	} {
		rec := s.serve(s.newRequest(t, appClient, tc.method, tc.path, "", nil, ""))
		if rec.Code != http.StatusMethodNotAllowed || errorCode(t, rec) != "method_not_allowed" {
			t.Fatalf("%s %s = %d %s, want 405", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
			t.Fatalf("%s %s Allow = %q", tc.method, tc.path, allow)
		}
	}
}

func TestSleepScoreProfileNeedFallbackAndEmptyRoute(t *testing.T) {
	s := newStack(t)
	emptyScore := getSleepScore(t, s, dashboardClient, "2026-12-06")
	if emptyScore.DayKey != "2026-12-06" || emptyScore.Score != nil || emptyScore.Band != nil ||
		len(emptyScore.Factors) != 2 {
		t.Fatalf("empty score = %+v", emptyScore)
	}
	for _, factor := range emptyScore.Factors {
		if factor.Rating != nil || factor.Value != nil {
			t.Fatalf("empty factor = %+v", factor)
		}
	}
	assertEmptyNightRaw(t, s, "2026-12-06")

	day := time.Date(2026, 12, 6, 0, 0, 0, 0, istZone)
	start := time.Date(2026, 12, 5, 22, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 6, 0, 0, 0, time.UTC)
	uploadSleepRecord(t, s, "profile-need-night",
		sleepStagedRecord(t, day, start, end, 81,
			[]sleepTestStage{{start, end, 4}}), start, end)

	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"sleepNeedMin":450}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT profile status %d: %s", rec.Code, rec.Body.String())
	}
	fromProfile := factorByKey(t, getSleepScore(t, s, dashboardClient, "2026-12-06"), "asleep")
	if fromProfile.Need == nil || *fromProfile.Need != 450 {
		t.Fatalf("profile need = %v, want 450", fromProfile.Need)
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"sleepNeedMin":null}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("clear profile sleepNeed status %d: %s", rec.Code, rec.Body.String())
	}
	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"birthDate":"1990-02-03"}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT birthDate status %d: %s", rec.Code, rec.Body.String())
	}
	fromAge := factorByKey(t, getSleepScore(t, s, dashboardClient, "2026-12-06"), "asleep")
	if fromAge.Need == nil || *fromAge.Need != 480 {
		t.Fatalf("age need = %v, want 480", fromAge.Need)
	}

	goals := `{"steps":10000,"sleepMin":420,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`
	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/goals", "", []byte(goals), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT goals status %d: %s", rec.Code, rec.Body.String())
	}
	fromGoals := factorByKey(t, getSleepScore(t, s, dashboardClient, "2026-12-06"), "asleep")
	if fromGoals.Need == nil || *fromGoals.Need != 420 {
		t.Fatalf("goals need = %v, want 420", fromGoals.Need)
	}
}
