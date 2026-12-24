package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type sleepPlanNightJSON struct {
	DayKey string `json:"dayKey"`
	Result string `json:"result"`
}

type sleepPlanNightsJSON struct {
	N  int `json:"n"`
	Of int `json:"of"`
}

type sleepPlanJSON struct {
	SleepNeedMin    *int                 `json:"sleepNeedMin"`
	TargetMin       *int                 `json:"targetMin"`
	TargetSource    *string              `json:"targetSource"`
	WakeWeekday     *string              `json:"wakeWeekday"`
	WakeWeekend     *string              `json:"wakeWeekend"`
	DaysMask        *string              `json:"daysMask"`
	WindDownLeadMin *int                 `json:"windDownLeadMin"`
	Bedtime         *string              `json:"bedtime"`
	NightsWorn      *sleepPlanNightsJSON `json:"nightsWorn"`
	Nights          []sleepPlanNightJSON `json:"nights"`
	UpdatedAt       *string              `json:"updatedAt"`
}

type morningSummaryPlanJSON struct {
	Bed          *string `json:"bed"`
	Wake         *string `json:"wake"`
	SleepNeedMin *int    `json:"sleepNeedMin"`
	TargetMin    *int    `json:"targetMin"`
}

type morningSummaryActualJSON struct {
	Bed       *string `json:"bed"`
	Wake      *string `json:"wake"`
	AsleepMin *int    `json:"asleepMin"`
}

type morningSummaryDeltasJSON struct {
	BedMin  *int `json:"bedMin"`
	WakeMin *int `json:"wakeMin"`
}

type morningSummaryJSON struct {
	DayKey string                   `json:"dayKey"`
	Plan   morningSummaryPlanJSON   `json:"plan"`
	Actual morningSummaryActualJSON `json:"actual"`
	Deltas morningSummaryDeltasJSON `json:"deltas"`
	Alarm  any                      `json:"alarm"`
	Streak int                      `json:"streak"`
}

func putSleepPlan(t *testing.T, s *stack, client auth.Client, body string) *httptest.ResponseRecorder {
	t.Helper()
	return s.serve(s.newRequest(t, client, http.MethodPut, "/api/sleep-plan", "",
		[]byte(body), "application/json"))
}

func sleepPlanOf(t *testing.T, s *stack, client auth.Client) sleepPlanJSON {
	t.Helper()
	rec := s.get(t, client, "/api/sleep-plan", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET sleep-plan status %d: %s", rec.Code, rec.Body.String())
	}
	var body sleepPlanJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode sleep-plan: %v", err)
	}
	return body
}

func morningSummaryOf(t *testing.T, s *stack, client auth.Client, date string) morningSummaryJSON {
	t.Helper()
	rec := s.get(t, client, "/api/morning-summary", "date="+date)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET morning-summary status %d: %s", rec.Code, rec.Body.String())
	}
	var body morningSummaryJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode morning-summary: %v", err)
	}
	return body
}

func seedSleepNeed(t *testing.T, s *stack, need int) {
	t.Helper()
	if _, err := s.sql.Exec(context.Background(),
		`INSERT INTO profile (singleton, sleep_need_min) VALUES (true, $1)
		 ON CONFLICT (singleton) DO UPDATE SET sleep_need_min = EXCLUDED.sleep_need_min`, need); err != nil {
		t.Fatalf("seed sleep need: %v", err)
	}
}

func TestSleepPlanPutGetKeepsLeadRestartsAndRebuild(t *testing.T) {
	s := newStack(t)

	rec := s.get(t, dashboardClient, "/api/sleep-plan", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty GET status = %d: %s", rec.Code, rec.Body.String())
	}
	wantKeys := []string{"bedtime", "daysMask", "nights", "nightsWorn", "sleepNeedMin",
		"targetMin", "targetSource", "updatedAt", "wakeWeekday", "wakeWeekend", "windDownLeadMin"}
	if got := sortedJSONKeys(t, rec.Body.Bytes()); !reflect.DeepEqual(got, wantKeys) {
		t.Fatalf("empty plan keys = %v, want %v", got, wantKeys)
	}
	var empty map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("decode empty plan: %v", err)
	}
	for _, key := range wantKeys {
		if value, present := empty[key]; !present || value != nil {
			t.Fatalf("empty %s = %v present=%v, want null", key, value, present)
		}
	}

	rec = s.get(t, dashboardClient, "/api/morning-summary", "date=2026-12-06")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty morning summary status = %d: %s", rec.Code, rec.Body.String())
	}
	var emptySummary map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &emptySummary); err != nil {
		t.Fatalf("decode empty morning summary: %v", err)
	}
	if emptySummary["dayKey"] != "2026-12-06" || emptySummary["alarm"] != nil {
		t.Fatalf("empty morning summary = %v", emptySummary)
	}
	for _, key := range []string{"plan", "actual", "deltas"} {
		object, ok := emptySummary[key].(map[string]any)
		if !ok {
			t.Fatalf("%s = %v, want object", key, emptySummary[key])
		}
		for field, value := range object {
			if value != nil {
				t.Fatalf("%s.%s = %v, want null", key, field, value)
			}
		}
	}
	if emptySummary["streak"] != float64(0) {
		t.Fatalf("empty streak = %v, want 0", emptySummary["streak"])
	}

	rec = putSleepPlan(t, s, appClient,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":45}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	var first sleepPlanJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	if first.WakeWeekday == nil || *first.WakeWeekday != "06:30" ||
		first.WakeWeekend == nil || *first.WakeWeekend != "07:30" ||
		first.DaysMask == nil || *first.DaysMask != "1111111" ||
		first.WindDownLeadMin == nil || *first.WindDownLeadMin != 45 ||
		first.UpdatedAt == nil || first.NightsWorn == nil || first.NightsWorn.Of != 14 {
		t.Fatalf("PUT plan = %+v", first)
	}
	if _, err := time.Parse(time.RFC3339, *first.UpdatedAt); err != nil {
		t.Fatalf("updatedAt %q: %v", *first.UpdatedAt, err)
	}

	rec = putSleepPlan(t, s, appClient,
		`{"wakeWeekday":"06:45","wakeWeekend":"08:00","daysMask":"1111100"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT without lead status = %d: %s", rec.Code, rec.Body.String())
	}
	var second sleepPlanJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second PUT: %v", err)
	}
	if second.WakeWeekday == nil || *second.WakeWeekday != "06:45" ||
		second.WakeWeekend == nil || *second.WakeWeekend != "08:00" ||
		second.DaysMask == nil || *second.DaysMask != "1111100" ||
		second.WindDownLeadMin == nil || *second.WindDownLeadMin != 45 {
		t.Fatalf("PUT without lead changed the stored lead: %+v", second)
	}
	if got := sleepPlanOf(t, s, dashboardClient); !reflect.DeepEqual(got, second) {
		t.Fatalf("GET plan = %+v, want %+v", got, second)
	}

	rec = putSleepPlan(t, s, dashboardClient,
		`{"wakeWeekday":"06:45","wakeWeekend":"08:00","daysMask":"1111100"}`)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
		t.Fatalf("web PUT status = %d body = %s", rec.Code, rec.Body.String())
	}

	dsn := s.sql.Config().ConnString()
	reopened, err := store.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(reopened.Close)
	restarted := &stack{handler: newHandler(reopened), db: reopened}
	if got := sleepPlanOf(t, restarted, dashboardClient); !reflect.DeepEqual(got, second) {
		t.Fatalf("plan after restart = %+v, want %+v", got, second)
	}

	rebuilt := replayIntoFreshDB(t, s)
	if got := sleepPlanOf(t, rebuilt, dashboardClient); !reflect.DeepEqual(got, second) {
		t.Fatalf("rebuilt plan = %+v, want %+v", got, second)
	}
}

func TestSleepPlanMorningSummaryBedtimeWeekendAndDisabled(t *testing.T) {
	s := newStack(t)
	seedSleepNeed(t, s, 480)

	rec := putSleepPlan(t, s, appClient,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}

	tomorrow := health.DayOf(time.Now()).AddDate(0, 0, 1)
	wantBed, wantGoalBed := "22:30", "22:00"
	if tomorrow.Weekday() == time.Saturday || tomorrow.Weekday() == time.Sunday {
		wantBed, wantGoalBed = "23:30", "23:00"
	}
	plan := sleepPlanOf(t, s, dashboardClient)
	if plan.SleepNeedMin == nil || *plan.SleepNeedMin != 480 ||
		plan.TargetMin == nil || *plan.TargetMin != 480 ||
		plan.TargetSource == nil || *plan.TargetSource != "need" ||
		plan.Bedtime == nil || *plan.Bedtime != wantBed {
		t.Fatalf("plan = %+v, want need 480 and bedtime %s", plan, wantBed)
	}

	sunday := morningSummaryOf(t, s, dashboardClient, "2026-12-06")
	if sunday.Plan.Wake == nil || *sunday.Plan.Wake != "07:30" ||
		sunday.Plan.Bed == nil || *sunday.Plan.Bed != "23:30" ||
		sunday.Plan.SleepNeedMin == nil || *sunday.Plan.SleepNeedMin != 480 {
		t.Fatalf("Sunday summary plan = %+v, want weekend wake 07:30 and bed 23:30", sunday.Plan)
	}

	friday := morningSummaryOf(t, s, dashboardClient, "2026-12-04")
	if friday.Plan.Wake == nil || *friday.Plan.Wake != "06:30" ||
		friday.Plan.Bed == nil || *friday.Plan.Bed != "22:30" {
		t.Fatalf("Friday summary plan = %+v, want weekday wake 06:30 and bed 22:30", friday.Plan)
	}

	rec = putSleepPlan(t, s, appClient,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111100"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disabled PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	disabled := morningSummaryOf(t, s, dashboardClient, "2026-12-06")
	if disabled.Plan.Bed != nil || disabled.Plan.Wake != nil {
		t.Fatalf("disabled Sunday plan = %+v, want no bed or wake", disabled.Plan)
	}
	if enabled := morningSummaryOf(t, s, dashboardClient, "2026-12-04"); enabled.Plan.Bed == nil ||
		*enabled.Plan.Bed != "22:30" {
		t.Fatalf("enabled Friday plan = %+v, want bed 22:30", enabled.Plan)
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/goals", "",
		[]byte(`{"steps":8000,"sleepMin":510,"activeHours":8,"workoutsPerWeek":4,"activeKcal":500}`),
		"application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT goals status = %d: %s", rec.Code, rec.Body.String())
	}
	goalPlan := sleepPlanOf(t, s, dashboardClient)
	if goalPlan.TargetMin == nil || *goalPlan.TargetMin != 510 ||
		goalPlan.TargetSource == nil || *goalPlan.TargetSource != "goal" ||
		goalPlan.SleepNeedMin == nil || *goalPlan.SleepNeedMin != 480 {
		t.Fatalf("goal plan = %+v, want target 510 from goal and profile need 480", goalPlan)
	}
	goalNight := morningSummaryOf(t, s, dashboardClient, "2026-12-04")
	if goalNight.Plan.TargetMin == nil || *goalNight.Plan.TargetMin != 510 ||
		goalNight.Plan.SleepNeedMin == nil || *goalNight.Plan.SleepNeedMin != 480 {
		t.Fatalf("goal night plan = %+v, want target 510 and need 480", goalNight.Plan)
	}
	// The mask above switched the weekend off, so tonight has no bedtime when
	// tomorrow is a Saturday or Sunday.
	weekend := tomorrow.Weekday() == time.Saturday || tomorrow.Weekday() == time.Sunday
	if weekend && goalPlan.Bedtime != nil {
		t.Fatalf("goal plan bedtime = %s, want none before a disabled weekend wake", *goalPlan.Bedtime)
	}
	if !weekend && (goalPlan.Bedtime == nil || *goalPlan.Bedtime != wantGoalBed) {
		t.Fatalf("goal plan = %+v, want bed %s", goalPlan, wantGoalBed)
	}
}

func TestSleepPlanMorningSummaryDeltasNoSleepAndAlarm(t *testing.T) {
	s := newStack(t)
	seedSleepNeed(t, s, 480)
	rec := putSleepPlan(t, s, appClient,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", rec.Code, rec.Body.String())
	}

	uploadHit := func(day time.Time, start, end time.Time) {
		t.Helper()
		record := sleepStagedRecord(t, day, start, end, 70,
			[]sleepTestStage{{start, end, 4}})
		uploadSleepRecord(t, s, "plan-"+day.Format("2006-01-02"), record, start, end)
	}
	uploadHit(time.Date(2026, 12, 2, 0, 0, 0, 0, istZone),
		time.Date(2026, 12, 1, 22, 40, 0, 0, istZone),
		time.Date(2026, 12, 2, 6, 30, 0, 0, istZone))
	uploadHit(time.Date(2026, 12, 3, 0, 0, 0, 0, istZone),
		time.Date(2026, 12, 2, 22, 35, 0, 0, istZone),
		time.Date(2026, 12, 3, 6, 30, 0, 0, istZone))
	uploadHit(time.Date(2026, 12, 4, 0, 0, 0, 0, istZone),
		time.Date(2026, 12, 3, 23, 4, 0, 0, istZone),
		time.Date(2026, 12, 4, 6, 41, 0, 0, istZone))

	streakDay := morningSummaryOf(t, s, dashboardClient, "2026-12-03")
	if streakDay.Actual.Bed == nil || *streakDay.Actual.Bed != "22:35" ||
		streakDay.Actual.Wake == nil || *streakDay.Actual.Wake != "06:30" ||
		streakDay.Actual.AsleepMin == nil || *streakDay.Actual.AsleepMin != 475 ||
		streakDay.Deltas.BedMin == nil || *streakDay.Deltas.BedMin != 5 ||
		streakDay.Deltas.WakeMin == nil || *streakDay.Deltas.WakeMin != 0 ||
		streakDay.Streak != 2 || streakDay.Alarm != nil {
		t.Fatalf("2026-12-03 summary = %+v, want streak 2 and hit deltas", streakDay)
	}

	night := morningSummaryOf(t, s, dashboardClient, "2026-12-04")
	if night.Plan.Bed == nil || *night.Plan.Bed != "22:30" ||
		night.Plan.Wake == nil || *night.Plan.Wake != "06:30" ||
		night.Plan.SleepNeedMin == nil || *night.Plan.SleepNeedMin != 480 ||
		night.Actual.Bed == nil || *night.Actual.Bed != "23:04" ||
		night.Actual.Wake == nil || *night.Actual.Wake != "06:41" ||
		night.Actual.AsleepMin == nil || *night.Actual.AsleepMin != 457 ||
		night.Deltas.BedMin == nil || *night.Deltas.BedMin != 34 ||
		night.Deltas.WakeMin == nil || *night.Deltas.WakeMin != 11 ||
		night.Alarm != nil || night.Streak != 0 {
		t.Fatalf("2026-12-04 summary = %+v, want +34 bed delta and null alarm", night)
	}

	rec = s.get(t, dashboardClient, "/api/morning-summary", "date=2026-12-05")
	if rec.Code != http.StatusOK {
		t.Fatalf("no-sleep summary status = %d: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode no-sleep summary: %v", err)
	}
	actual, ok := raw["actual"].(map[string]any)
	if !ok || actual["bed"] != nil || actual["wake"] != nil || actual["asleepMin"] != nil {
		t.Fatalf("no-sleep actual = %v, want null fields", raw["actual"])
	}
	deltas, ok := raw["deltas"].(map[string]any)
	if !ok || deltas["bedMin"] != nil || deltas["wakeMin"] != nil {
		t.Fatalf("no-sleep deltas = %v, want null fields", raw["deltas"])
	}
	if raw["alarm"] != nil {
		t.Fatalf("no-sleep alarm = %v, want null", raw["alarm"])
	}
	if raw["streak"] != float64(0) {
		t.Fatalf("no-sleep streak = %v, want 0", raw["streak"])
	}
}

func TestSleepPlanValidationMethodsAndBadDates(t *testing.T) {
	s := newStack(t)
	seedSleepNeed(t, s, 480)
	if rec := putSleepPlan(t, s, appClient,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":45}`); rec.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	baseline := sleepPlanOf(t, s, dashboardClient)

	for _, body := range []string{
		`not json`,
		`[]`,
		`{}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","extra":1}`,
		`{"wakeWeekday":null,"wakeWeekend":"07:30","daysMask":"1111111"}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":null}`,
		`{"wakeWeekday":"06:30","wakeWeekend":"07:30","daysMask":"1111111","windDownLeadMin":4.5}`,
	} {
		rec := putSleepPlan(t, s, appClient, body)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_body" {
			t.Fatalf("%s status = %d body = %s, want 400 invalid_body", body, rec.Code, rec.Body.String())
		}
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
		rec := putSleepPlan(t, s, appClient, body)
		if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_sleep_plan" {
			t.Fatalf("%s status = %d body = %s, want 422 invalid_sleep_plan", body, rec.Code, rec.Body.String())
		}
	}
	if got := sleepPlanOf(t, s, dashboardClient); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("rejected writes changed plan: %+v, want %+v", got, baseline)
	}

	rec := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/sleep-plan", "", nil, ""))
	if rec.Code != http.StatusMethodNotAllowed || errorCode(t, rec) != "method_not_allowed" ||
		rec.Header().Get("Allow") != "GET, PUT" {
		t.Fatalf("POST sleep-plan status = %d Allow = %q body = %s",
			rec.Code, rec.Header().Get("Allow"), rec.Body.String())
	}
	rec = s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/morning-summary", "", nil, ""))
	if rec.Code != http.StatusMethodNotAllowed || errorCode(t, rec) != "method_not_allowed" ||
		rec.Header().Get("Allow") != "GET" {
		t.Fatalf("POST morning-summary status = %d Allow = %q body = %s",
			rec.Code, rec.Header().Get("Allow"), rec.Body.String())
	}
	for _, query := range []string{
		"date=2026-13-01", "date=nope", "date=2026-12-06&date=2026-12-07",
	} {
		rec = s.get(t, dashboardClient, "/api/morning-summary", query)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("%s status = %d body = %s, want 400 invalid_date", query, rec.Code, rec.Body.String())
		}
	}
}
