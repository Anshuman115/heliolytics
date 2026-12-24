package integration

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/habitage"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// seedHabitDays stores days of steady wear: 7,000 steps, 75 bpm awake and a
// 23:00 to 06:00 sleep at 55 bpm, ending on each day from first to last.
func seedHabitDays(t *testing.T, s *stack, first, last time.Time) {
	t.Helper()
	seedActivityDetailSession(t, s)
	from, to := first.UTC().Format(time.RFC3339), last.AddDate(0, 0, 1).UTC().Format(time.RFC3339)
	execute(t, s, fmt.Sprintf(`INSERT INTO heart_rate_samples (sampled_at, source, bpm, session_id, observed_at)
		SELECT m, '0x01', CASE WHEN extract(hour FROM m AT TIME ZONE 'Asia/Kolkata') IN (23, 0, 1, 2, 3, 4, 5) THEN 55 ELSE 75 END,
			'detail-session', m
		FROM generate_series('%s'::timestamptz - interval '1 hour', '%s'::timestamptz - interval '61 minutes', interval '1 minute') m`, from, to))
	execute(t, s, fmt.Sprintf(`INSERT INTO step_samples (sampled_at, steps, session_id, observed_at)
		SELECT m, 10, 'detail-session', m
		FROM generate_series('%s'::timestamptz, '%s'::timestamptz - interval '1 minute', interval '1 minute') m
		WHERE (m AT TIME ZONE 'Asia/Kolkata')::time >= '09:00' AND (m AT TIME ZONE 'Asia/Kolkata')::time < '20:40'`, from, to))
	execute(t, s, fmt.Sprintf(`INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		SELECT d - interval '1 hour', d + interval '6 hours', (d AT TIME ZONE 'Asia/Kolkata')::date, false,
			420, 60, 60, 300, 0, '[]'::jsonb, false, d, 'detail-session'
		FROM generate_series('%s'::timestamptz, '%s'::timestamptz - interval '1 day', interval '1 day') d`, from, to))
	execute(t, s, fmt.Sprintf(`INSERT INTO hrv_samples (sampled_at, rmssd_ms, session_id, observed_at)
		SELECT m, 50, 'detail-session', m
		FROM generate_series('%s'::timestamptz, '%s'::timestamptz, interval '5 minutes') m
		WHERE extract(hour FROM m AT TIME ZONE 'Asia/Kolkata') < 6`, from, to))
}

// storeDaily gives every seeded day its daily row, as a server from before the
// habit tables has, without habit rows.
func storeDaily(t *testing.T, s *stack) {
	t.Helper()
	execute(t, s, `INSERT INTO daily_metrics (day_key) SELECT day_key FROM canonical_day_keys ON CONFLICT DO NOTHING`)
}

func fillHabits(t *testing.T, s *stack, want int) {
	t.Helper()
	filled, err := rollup.FillHabits(t.Context(), s.db)
	if err != nil || filled != want {
		t.Fatalf("filled %d days, want %d: %v", filled, want, err)
	}
}

func upload(t *testing.T, s *stack, days ...time.Time) {
	t.Helper()
	if err := s.db.WithTx(t.Context(), func(tx *store.Tx) error {
		return rollup.Run(t.Context(), tx, rollup.RunInput{
			TouchedDays: days,
			Auto:        &rollup.AutoTrigger{SessionID: "detail-session", ObservedAt: time.Now()},
		})
	}); err != nil {
		t.Fatal(err)
	}
}

func at(t *testing.T, body map[string]any, path ...string) any {
	t.Helper()
	var value any = body
	for _, key := range path {
		inner, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("%v: no object at %q in %v", path, key, body)
		}
		if value, ok = inner[key]; !ok {
			t.Fatalf("%v: key %q missing in %v", path, key, body)
		}
	}
	return value
}

func wantAt(t *testing.T, body map[string]any, want any, path ...string) {
	t.Helper()
	if got := at(t, body, path...); got != want {
		t.Fatalf("%v = %v, want %v", path, got, want)
	}
}

func habitOf(t *testing.T, body map[string]any, key string) map[string]any {
	t.Helper()
	for _, item := range at(t, body, "habits").([]any) {
		if habit := item.(map[string]any); habit["key"] == key {
			return habit
		}
	}
	t.Fatalf("habit %s missing in %v", key, body)
	return nil
}

func habitProfile(today time.Time) string {
	return fmt.Sprintf(`{"birthDate":%q,"sex":"male","heightCm":178,"weightKg":74,"activityLevel":"light"}`,
		today.AddDate(-35, 0, -20).Format(health.DateLayout))
}

func TestVO2MaxAndHabitAgeWithoutData(t *testing.T) {
	s := newStack(t)
	vo2 := getJSONMap(t, s, dashboardClient, "/api/vo2max")
	for _, key := range []string{"source", "value", "low", "high", "valueDay", "activityId", "band", "scale"} {
		wantAt(t, vo2, nil, key)
	}
	wantAt(t, vo2, "needs_birth_date", "profile", "withheld", "reason")
	if sources, totals := at(t, vo2, "sources").([]any), at(t, vo2, "totals30").([]any); len(sources) != 0 || len(totals) != 30 {
		t.Fatalf("empty vo2max sources/totals = %v / %v", sources, totals)
	}
	age := getJSONMap(t, s, dashboardClient, "/api/habit-age")
	wantAt(t, age, "needs_birth_date", "withheld", "reason")
	wantAt(t, age, nil, "age")
	if habits := at(t, age, "habits").([]any); len(habits) != 0 {
		t.Fatalf("withheld habits = %v", habits)
	}

	for _, path := range []string{"/api/vo2max", "/api/habit-age"} {
		for _, query := range []string{"date=2026-13-01", "date=", "date=2026-12-01&date=2026-12-02"} {
			if rec := s.get(t, appClient, path, query); rec.Code != http.StatusBadRequest {
				t.Fatalf("%s?%s status = %d", path, query, rec.Code)
			}
		}
		if rec := s.serve(s.newRequest(t, appClient, http.MethodPost, path, "", nil, "")); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST %s status = %d", path, rec.Code)
		}
	}
}

func TestVO2MaxRoute(t *testing.T) {
	s := newStack(t)
	today := health.DayOf(time.Now())
	seedHabitDays(t, s, today.AddDate(0, 0, -20), today.AddDate(0, 0, -1))
	putProfileOK(t, s, habitProfile(today), http.StatusNoContent)
	wantAt(t, getJSONMap(t, s, dashboardClient, "/api/vo2max"), "preparing", "profile", "withheld", "reason")
	fillHabits(t, s, s.count(t, "daily_metrics")-s.count(t, "habit_days"))

	body := getJSONMap(t, s, dashboardClient, "/api/vo2max")
	wantAt(t, body, "profile", "source")
	wantAt(t, body, 42.0, "value")
	wantAt(t, body, 37.0, "low")
	wantAt(t, body, 47.0, "high")
	wantAt(t, body, at(t, body, "profile", "asOf"), "valueDay")
	wantAt(t, body, "Good", "band", "label")
	wantAt(t, body, 39.7, "band", "low")
	wantAt(t, body, "FOR MEN 30–39", "scale", "caption")
	wantAt(t, body, 55.0, "profile", "restingHrBpm")
	wantAt(t, body, 7.0, "profile", "nights", "n")
	wantAt(t, body, nil, "profile", "withheld")

	execute(t, s, `UPDATE profile SET body_confirmed_at = now() - interval '100 days'`)
	body = getJSONMap(t, s, dashboardClient, "/api/vo2max")
	wantAt(t, body, nil, "source")
	wantAt(t, body, "confirm_body", "profile", "withheld", "reason")

	start := today.AddDate(0, 0, -3).Add(7 * time.Hour)
	end := start.Add(time.Hour)
	seedDetailWorkout(t, s, start, end, 1, nil, nil, nil, false)
	execute(t, s, fmt.Sprintf(`INSERT INTO workout_effects
		(effect_time, end_time, last_valid_vo2max, vo2max, fields, session_id, observed_at)
		VALUES ('%[1]s', extract(epoch FROM '%[1]s'::timestamptz)::bigint, 53, 0, '{}'::jsonb, 'detail-session', '%[1]s')`,
		end.UTC().Format(time.RFC3339)))
	body = getJSONMap(t, s, dashboardClient, "/api/vo2max")
	wantAt(t, body, "strap_last_valid", "source")
	wantAt(t, body, 53.0, "value")
	wantAt(t, body, nil, "low")
	wantAt(t, body, start.In(health.IST).Format(health.DateLayout), "valueDay")

	execute(t, s, `UPDATE workout_effects SET vo2max = 46.3`)
	body = getJSONMap(t, s, dashboardClient, "/api/vo2max")
	wantAt(t, body, "strap_workout", "source")
	wantAt(t, body, 46.0, "value")
	wantAt(t, body, "Good", "band", "label")
	wantAt(t, body, fmt.Sprintf("w%d", start.Unix()), "activityId")
	totals := at(t, body, "totals30").([]any)
	for i, want := range map[int]any{25: nil, 26: "new", 27: "carried", 29: "carried"} {
		if got := totals[i].(map[string]any)["classification"]; got != want {
			t.Fatalf("totals30[%d] = %v, want %v", i, got, want)
		}
	}
	before := getJSONMap(t, s, dashboardClient, "/api/vo2max?date="+today.AddDate(0, 0, -4).Format(health.DateLayout))
	wantAt(t, before, nil, "source")
}

func TestHabitAgeRouteAndSavedWeeks(t *testing.T) {
	s := newStack(t)
	today := health.DayOf(time.Now())
	sunday := habitage.Sunday(today)
	previous := sunday.AddDate(0, 0, -7)
	seedHabitDays(t, s, sunday.AddDate(0, 0, -45), today.AddDate(0, 0, -1))
	storeDaily(t, s)
	putProfileOK(t, s, habitProfile(today), http.StatusNoContent)

	body := getJSONMap(t, s, dashboardClient, "/api/habit-age")
	wantAt(t, body, "preparing", "withheld", "reason")
	wantAt(t, body, 46.0, "withheld", "need")
	if n := s.count(t, "habit_age_weeks"); n != 0 {
		t.Fatalf("a week was saved from half the days: %d", n)
	}
	upload(t, s, today.AddDate(0, 0, -1))
	wantAt(t, getJSONMap(t, s, dashboardClient, "/api/habit-age"), "preparing", "withheld", "reason")
	fillHabits(t, s, s.count(t, "daily_metrics")-s.count(t, "habit_days"))
	fillHabits(t, s, 0)

	body = getJSONMap(t, s, dashboardClient, "/api/habit-age")
	wantAt(t, body, sunday.Format(health.DateLayout), "asOf")
	wantAt(t, body, nil, "withheld")
	wantAt(t, body, 35.0, "chronologicalAge")
	wantAt(t, body, true, "early")
	wantAt(t, body, nil, "changeFromLastWeek")
	wantAt(t, body, 45.0, "coverage", "spanDays")
	wantAt(t, body, 45.0, "coverage", "steps", "n")
	for key, input := range map[string]any{
		"resting_hr": "55 bpm", "steps": "7,000 a day", "regularity": "100",
		"sleep": "7h 0m", "strength": "0 min a week", "vo2max": nil,
	} {
		if got := habitOf(t, body, key)["input"]; got != input {
			t.Fatalf("%s input = %v, want %v", key, got, input)
		}
	}
	habits := at(t, body, "habits").([]any)
	if last := habits[len(habits)-1].(map[string]any); last["key"] != "vo2max" || last["reason"] != "not_enough_workouts" {
		t.Fatalf("last habit = %v", last)
	}

	if n := s.count(t, "habit_age_weeks"); n != 1 {
		t.Fatalf("saved weeks = %d, want the current one", n)
	}
	pastPath := "/api/habit-age?date=" + previous.Format(health.DateLayout)
	wantAt(t, getJSONMap(t, s, appClient, pastPath), previous.Format(health.DateLayout), "asOf")
	if n := s.count(t, "habit_age_weeks"); n != 1 {
		t.Fatalf("a read saved a week: %d", n)
	}

	if err := s.db.WithTx(t.Context(), func(tx *store.Tx) error {
		return tx.SaveHabitWeek(t.Context(), previous)
	}); err != nil {
		t.Fatal(err)
	}
	shown := at(t, getJSONMap(t, s, dashboardClient, pastPath), "age")
	wantAt(t, getJSONMap(t, s, dashboardClient, "/api/habit-age"), 0.0, "changeFromLastWeek")

	execute(t, s, `UPDATE habit_age_weeks SET model_version = model_version - 1, reply = jsonb_set(reply, '{age}', '99')`)
	wantAt(t, getJSONMap(t, s, dashboardClient, pastPath), shown, "age")
	execute(t, s, fmt.Sprintf(`DELETE FROM habit_days WHERE day_key = '%s'`, sunday.AddDate(0, 0, -40).Format(health.DateLayout)))
	upload(t, s, today.AddDate(0, 0, -1))
	if n := s.countWhere(t, "habit_age_weeks", "reply->>'age' = '99'"); n != 1 {
		t.Fatalf("weeks kept while the server prepares = %d, want the earlier one", n)
	}
	fillHabits(t, s, 1)
	if n := s.countWhere(t, "habit_age_weeks", fmt.Sprintf("model_version = %d AND reply->>'age' <> '99'", habitage.Version)); n != 2 {
		t.Fatalf("weeks saved again under the new rules = %d, want 2", n)
	}
	wantAt(t, getJSONMap(t, s, dashboardClient, pastPath), shown, "age")

	execute(t, s, `UPDATE step_samples SET steps = 2`)
	var all []time.Time
	for d := sunday.AddDate(0, 0, -45); d.Before(today); d = d.AddDate(0, 0, 1) {
		all = append(all, d)
	}
	upload(t, s, all...)
	wantAt(t, getJSONMap(t, s, dashboardClient, pastPath), shown, "age")
	if got := habitOf(t, getJSONMap(t, s, dashboardClient, "/api/habit-age"), "steps")["input"]; got != "1,400 a day" {
		t.Fatalf("current steps = %v", got)
	}

	seedHabitDays(t, s, sunday.AddDate(0, 0, -55), sunday.AddDate(0, 0, -47))
	all = all[:0]
	for d := sunday.AddDate(0, 0, -56); d.Before(sunday.AddDate(0, 0, -45)); d = d.AddDate(0, 0, 1) {
		all = append(all, d)
	}
	upload(t, s, all...)
	past := getJSONMap(t, s, dashboardClient, pastPath)
	wantAt(t, past, 48.0, "coverage", "spanDays")
	if got := habitOf(t, past, "steps")["input"]; got == "7,000 a day" {
		t.Fatalf("past week kept %v after its history arrived", got)
	}

	putProfileOK(t, s, `{"onBetaBlockers":true}`, http.StatusNoContent)
	body = getJSONMap(t, s, dashboardClient, "/api/habit-age")
	wantAt(t, body, "not_applicable", "withheld", "reason")
	if n := s.countWhere(t, "habit_age_weeks", fmt.Sprintf("as_of = '%s'", sunday.Format(health.DateLayout))); n != 0 {
		t.Fatal("the withheld current week is still saved")
	}
	wantAt(t, getJSONMap(t, s, dashboardClient, pastPath), nil, "withheld")
	replayIntoFreshDB(t, s)
}

func TestHabitDaysFollowHeartRateSourcesAndSleepEdits(t *testing.T) {
	s := newStack(t)
	today := health.DayOf(time.Now())
	day := today.AddDate(0, 0, -2)
	key := day.Format(health.DateLayout)
	seedHabitDays(t, s, day, day)
	execute(t, s, fmt.Sprintf(`INSERT INTO heart_rate_samples (sampled_at, source, bpm, session_id, observed_at)
		SELECT x, '0x57', 48, 'detail-session', x
		FROM generate_series('%[1]s'::timestamptz, '%[1]s'::timestamptz + interval '40 minutes', interval '1 second') x`,
		day.Add(2*time.Hour).UTC().Format(time.RFC3339)))
	upload(t, s, day)

	row := func() string {
		return s.queryText(t, `SELECT concat_ws('|', steps, coalesce(night_low_bpm::text, 'null'), night_rmssd_n,
			bit_count(worn_minutes)) FROM habit_days WHERE day_key = $1::date`, key)
	}
	if got := row(); got != "7000|48|72|1380" {
		t.Fatalf("habit day = %s", got)
	}

	id := health.SleepSessionID(health.SleepRow{DayKey: day, StartedAt: day.Add(-time.Hour)}, false)
	rec := s.serve(s.newRequest(t, appClient, http.MethodDelete, "/api/sleep/"+id, "", nil, ""))
	if rec.Code >= 300 {
		t.Fatalf("delete sleep %s status = %d: %s", id, rec.Code, rec.Body.String())
	}
	if got := row(); got != "7000|null|0|1380" {
		t.Fatalf("habit day after the sleep was deleted = %s", got)
	}
}
