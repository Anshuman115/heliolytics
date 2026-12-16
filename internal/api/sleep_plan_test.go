package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func TestSleepPlanClockDeltaThresholds(t *testing.T) {
	cases := []struct {
		name      string
		plan      int
		actual    int
		wantDelta int
	}{
		{"same time", 22*60 + 30, 22*60 + 30, 0},
		{"late", 22*60 + 30, 23*60 + 4, 34},
		{"early", 22*60 + 30, 22*60 + 10, -20},
		{"late across midnight", 22*60 + 30, 10, 100},
		{"early across midnight", 23*60 + 55, 5, 10},
		{"half day apart", 6*60 + 30, 18*60 + 30, 720},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortestClockDelta(tc.plan, tc.actual); got != tc.wantDelta {
				t.Fatalf("delta = %d, want %d", got, tc.wantDelta)
			}
		})
	}
}

func TestSleepPlanResultForDaysAndMidnight(t *testing.T) {
	plan := &store.SleepPlan{WakeWeekday: "06:30", WakeWeekend: "07:30", DaysMask: "1111111"}
	target := 480
	friday := health.Day(2026, 12, 4)
	sunday := health.Day(2026, 12, 6)
	cases := []struct {
		name  string
		day   time.Time
		onset time.Time
		want  string
		ok    bool
	}{
		{"weekday hit", friday, time.Date(2026, 12, 4, 22, 35, 0, 0, health.IST), "hit", true},
		{"weekday fifteen late is hit", friday, time.Date(2026, 12, 4, 22, 45, 0, 0, health.IST), "hit", true},
		{"weekday near", friday, time.Date(2026, 12, 4, 23, 4, 0, 0, health.IST), "near", true},
		{"weekday forty six late is miss", friday, time.Date(2026, 12, 4, 23, 16, 0, 0, health.IST), "miss", true},
		{"weekday miss across midnight", friday, time.Date(2026, 12, 4, 0, 10, 0, 0, health.IST), "miss", true},
		{"weekend uses weekend wake", sunday, time.Date(2026, 12, 6, 23, 25, 0, 0, health.IST), "hit", true},
		{"weekend near", sunday, time.Date(2026, 12, 6, 23, 0, 0, 0, health.IST), "near", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := sleepPlanResult(plan, &target, tc.day, tc.onset)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("result = %q ok=%v, want %q ok=%v", got, ok, tc.want, tc.ok)
			}
		})
	}
	disabled := &store.SleepPlan{WakeWeekday: "06:30", WakeWeekend: "07:30", DaysMask: "1111100"}
	if _, ok := sleepPlanResult(disabled, &target, sunday, time.Date(2026, 12, 6, 23, 30, 0, 0, health.IST)); ok {
		t.Fatal("disabled day produced a plan result")
	}
	noTarget := &store.SleepPlan{WakeWeekday: "06:30", WakeWeekend: "07:30", DaysMask: "1111111"}
	if _, ok := sleepPlanResult(noTarget, nil, friday, time.Date(2026, 12, 4, 22, 30, 0, 0, health.IST)); ok {
		t.Fatal("missing target produced a plan result")
	}
}

func TestSleepPlanBedtimeUsesTomorrowsWake(t *testing.T) {
	cases := []struct {
		name string
		now  time.Time
		mask string
		need bool
		want *string
	}{
		{"tomorrow weekday", time.Date(2026, 12, 3, 12, 0, 0, 0, health.IST), "1111111", true, new("22:30")},
		{"tomorrow Saturday", time.Date(2026, 12, 4, 12, 0, 0, 0, health.IST), "1111111", true, new("23:30")},
		{"tomorrow disabled", time.Date(2026, 12, 4, 12, 0, 0, 0, health.IST), "1111100", true, nil},
		{"target missing", time.Date(2026, 12, 3, 12, 0, 0, 0, health.IST), "1111111", false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := testStore(t)
			if tc.need {
				seed(t, st, `INSERT INTO profile (singleton, sleep_need_min) VALUES (true, 480)`)
			}
			if err := st.PutSleepPlan(t.Context(), store.SleepPlan{
				WakeWeekday: "06:30", WakeWeekend: "07:30", DaysMask: tc.mask,
				UpdatedAt: tc.now.UTC(),
			}); err != nil {
				t.Fatal(err)
			}
			h := &sleepPlanHandler{st: st, now: func() time.Time { return tc.now }}
			rec := httptest.NewRecorder()
			h.get(rec, httptest.NewRequest(http.MethodGet, "/api/sleep-plan", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
			}
			var body sleepPlanResponse
			decodeJSON(t, rec, &body)
			switch {
			case tc.want == nil && body.Bedtime != nil:
				t.Fatalf("bedtime = %q, want null", *body.Bedtime)
			case tc.want != nil && (body.Bedtime == nil || *body.Bedtime != *tc.want):
				t.Fatalf("bedtime = %v, want %q", body.Bedtime, *tc.want)
			}
		})
	}
}

func TestSleepPlanEmptyAndPopulatedShapes(t *testing.T) {
	st := testStore(t)
	h := &sleepPlanHandler{st: st, now: func() time.Time { return time.Now() }}

	rec := httptest.NewRecorder()
	h.get(rec, httptest.NewRequest(http.MethodGet, "/api/sleep-plan", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("empty status = %d body = %s", rec.Code, rec.Body.String())
	}
	var empty map[string]any
	decodeJSON(t, rec, &empty)
	wantKeys := []string{"bedtime", "daysMask", "nights", "nightsWorn", "sleepNeedMin",
		"targetMin", "targetSource", "updatedAt", "wakeWeekday", "wakeWeekend", "windDownLeadMin"}
	if len(empty) != len(wantKeys) {
		t.Fatalf("empty keys = %v", empty)
	}
	for _, key := range wantKeys {
		if value, present := empty[key]; !present || value != nil {
			t.Fatalf("empty %s = %v present=%v, want null", key, value, present)
		}
	}

	seed(t, st, `INSERT INTO profile (singleton, sleep_need_min) VALUES (true, 480)`)
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, health.IST)
	lead := 45
	if err := st.PutSleepPlan(t.Context(), store.SleepPlan{
		WakeWeekday: "06:30", WakeWeekend: "07:30", DaysMask: "1111111",
		WindDownLeadMin: &lead, UpdatedAt: now.UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	seedSession(t, st, "sleep-plan-nights")
	for _, row := range []struct {
		day   string
		start time.Time
		end   time.Time
	}{
		{"2026-12-02", time.Date(2026, 12, 1, 18, 40, 0, 0, time.UTC), time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)},
		{"2026-12-03", time.Date(2026, 12, 2, 17, 5, 0, 0, time.UTC), time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)},
		{"2026-12-04", time.Date(2026, 12, 3, 17, 34, 0, 0, time.UTC), time.Date(2026, 12, 4, 1, 11, 0, 0, time.UTC)},
		{"2026-12-05", time.Date(2026, 12, 4, 17, 55, 0, 0, time.UTC), time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)},
	} {
		seed(t, st, `INSERT INTO sleep_sessions
			(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
			 stages, stages_truncated, observed_at, session_id)
			VALUES ($1, $2, $3, false, 60, 0, 0, 60, 0, '[]'::jsonb, false, $1, 'sleep-plan-nights')`,
			row.start, row.end, row.day)
	}
	h.now = func() time.Time { return now }

	rec = httptest.NewRecorder()
	h.get(rec, httptest.NewRequest(http.MethodGet, "/api/sleep-plan", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("populated status = %d body = %s", rec.Code, rec.Body.String())
	}
	var body sleepPlanResponse
	decodeJSON(t, rec, &body)
	if body.SleepNeedMin == nil || *body.SleepNeedMin != 480 ||
		body.TargetMin == nil || *body.TargetMin != 480 ||
		body.TargetSource == nil || *body.TargetSource != "need" ||
		body.Bedtime == nil || *body.Bedtime != "23:30" ||
		body.WindDownLeadMin == nil || *body.WindDownLeadMin != 45 ||
		body.NightsWorn == nil || body.NightsWorn.N != 4 || body.NightsWorn.Of != 14 {
		t.Fatalf("populated plan = %+v", body)
	}
	wantNights := []sleepPlanNight{
		{"2026-12-02", "miss"},
		{"2026-12-03", "hit"},
		{"2026-12-04", "near"},
		{"2026-12-05", "hit"},
	}
	if len(body.Nights) != len(wantNights) {
		t.Fatalf("nights = %+v", body.Nights)
	}
	for i, want := range wantNights {
		if body.Nights[i] != want {
			t.Fatalf("nights[%d] = %+v, want %+v", i, body.Nights[i], want)
		}
	}
}

func TestSleepPlanNightsWornIsLastFourteenDays(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, health.IST)
	today := health.DayOf(now)
	run := func(t *testing.T, backs []int) sleepPlanNights {
		t.Helper()
		st := testStore(t)
		seed(t, st, `INSERT INTO profile (singleton, sleep_need_min) VALUES (true, 480)`)
		lead := 45
		if err := st.PutSleepPlan(t.Context(), store.SleepPlan{
			WakeWeekday: "06:30", WakeWeekend: "07:30", DaysMask: "1111111",
			WindDownLeadMin: &lead, UpdatedAt: now.UTC(),
		}); err != nil {
			t.Fatal(err)
		}
		seedSession(t, st, "sleep-plan-worn")
		for _, back := range backs {
			day := today.AddDate(0, 0, -back)
			start := day.AddDate(0, 0, -1).Add(22*time.Hour + 30*time.Minute)
			end := day.Add(6*time.Hour + 30*time.Minute)
			seed(t, st, `INSERT INTO sleep_sessions
				(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
				 stages, stages_truncated, observed_at, session_id)
				VALUES ($1, $2, $3, false, 480, 0, 0, 480, 0, '[]'::jsonb, false, $1, 'sleep-plan-worn')`,
				start, end, day.Format(health.DateLayout))
		}
		h := &sleepPlanHandler{st: st, now: func() time.Time { return now }}
		rec := httptest.NewRecorder()
		h.get(rec, httptest.NewRequest(http.MethodGet, "/api/sleep-plan", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
		}
		var body sleepPlanResponse
		decodeJSON(t, rec, &body)
		if body.NightsWorn == nil {
			t.Fatal("nightsWorn is null")
		}
		return *body.NightsWorn
	}

	backs := make([]int, 29)
	for i := range backs {
		backs[i] = i
	}
	if got := run(t, backs); got.N != 14 || got.Of != 14 {
		t.Fatalf("29 main sleeps in 30 days = %+v, want n 14 of 14", got)
	}
	if got := run(t, []int{15, 13}); got.N != 1 || got.Of != 14 {
		t.Fatalf("nights 15 and 13 days back = %+v, want only the 13-day-back night counted", got)
	}
}

func TestSleepPlanPrepareAndValidateRejections(t *testing.T) {
	for _, body := range []string{
		`not json`, `[]`, `{}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","extra":1}`,
		`{"wakeWeekday":null,"wakeWeekend":"07:30","daysMask":"1111111"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":null}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":4.5}`,
	} {
		_, err := prepareSleepPlan(nil, []byte(body))
		var failure *middleware.Error
		if !errors.As(err, &failure) || failure.Status != http.StatusBadRequest ||
			failure.Code != middleware.CodeInvalidBody {
			t.Fatalf("%s error = %v, want 400 invalid_body", body, err)
		}
	}

	valid, err := prepareSleepPlan(nil, []byte(
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111100"}`))
	if err != nil {
		t.Fatal(err)
	}
	if failure := valid.(*sleepPlanPayload).validate(); failure != nil {
		t.Fatalf("valid payload rejected: %+v", failure)
	}
	for _, body := range []string{
		`{"wakeWeekday":"24:00","wakeWeekend":"07:30","daysMask":"1111111"}`,
		`{"wakeWeekday":"6:30","wakeWeekend":"07:30","daysMask":"1111111"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"06:60","daysMask":"1111111"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"111111"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111112"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":-1}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":1441}`,
	} {
		payload, err := prepareSleepPlan(nil, []byte(body))
		if err != nil {
			t.Fatalf("%s prepare error = %v, want validation error", body, err)
		}
		failure := payload.(*sleepPlanPayload).validate()
		if failure == nil || failure.Status != http.StatusUnprocessableEntity ||
			failure.Code != middleware.CodeInvalidSleepPlan {
			t.Fatalf("%s failure = %+v, want 422 invalid_sleep_plan", body, failure)
		}
	}
}
