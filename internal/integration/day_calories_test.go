package integration

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func minuteUpload(t *testing.T, s *stack, id string, start time.Time, minutes int, bpm, steps byte) {
	t.Helper()
	raw := make([]byte, 0, minutes*8)
	for range minutes {
		raw = append(raw, activityMinute(bpm, steps)...)
	}
	end := start.Add(time.Duration(minutes) * time.Minute)
	catalog := catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(start)})
	if res := s.uploadOK(t, sessionPart(t, id, start, end), catalog, map[string][]byte{"0x01": raw}); !res.Complete {
		t.Fatalf("minute upload %s incomplete: %+v", id, res)
	}
}

func dailyCalories(t *testing.T, s *stack, from, to string) map[string]*int {
	t.Helper()
	rec := s.get(t, dashboardClient, "/api/daily-metrics", "from="+from+"&to="+to)
	if rec.Code != http.StatusOK {
		t.Fatalf("daily-metrics status %d: %s", rec.Code, rec.Body.String())
	}
	var raw struct {
		Days []map[string]json.RawMessage `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode daily metrics: %v", err)
	}
	out := make(map[string]*int, len(raw.Days))
	for _, day := range raw.Days {
		var key string
		if err := json.Unmarshal(day["dayKey"], &key); err != nil {
			t.Fatalf("decode dayKey: %v", err)
		}
		value, present := day["dayCaloriesKcal"]
		if !present {
			t.Fatalf("dayCaloriesKcal missing on %s", key)
		}
		var kcal *int
		if err := json.Unmarshal(value, &kcal); err != nil {
			t.Fatalf("decode dayCaloriesKcal on %s: %v", key, err)
		}
		out[key] = kcal
	}
	return out
}

func TestDailyMetricsDayCaloriesRouteAndNulls(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 10, 19, 8, 0, 0, 0, health.IST)
	minuteUpload(t, s, "calories-no-profile", day, 10, 60, 0)
	dayKey := "2026-10-19"

	before := dailyCalories(t, s, dayKey, dayKey)
	if got, ok := before[dayKey]; !ok || got != nil {
		t.Fatalf("without profile dayCaloriesKcal = %v (present=%v), want null", got, ok)
	}

	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"birthDate":"1996-01-01","sex":"male","heightCm":175,"weightKg":70}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT profile status = %d: %s", rec.Code, rec.Body.String())
	}
	withProfile := dailyCalories(t, s, dayKey, dayKey)
	kcal := withProfile[dayKey]
	if kcal == nil || *kcal <= 0 {
		t.Fatalf("with profile dayCaloriesKcal = %v, want positive integer", kcal)
	}

	emptyDay := time.Date(2026, 10, 21, 8, 0, 0, 0, health.IST)
	tempCatalog := catalogPart(t, catalogEntry{Code: "0x2E", RoundStart: istWallClock(emptyDay)})
	s.uploadOK(t, sessionPart(t, "calories-no-energy", emptyDay, emptyDay.Add(time.Minute)),
		tempCatalog, map[string][]byte{"0x2E": temperatureMinute(3212)})
	emptyKey := "2026-10-21"
	after := dailyCalories(t, s, emptyKey, emptyKey)
	if got, ok := after[emptyKey]; !ok || got != nil {
		t.Fatalf("data without energy inputs dayCaloriesKcal = %v (present=%v), want null", got, ok)
	}
}

func TestWeightChangeRecomputesEveryDayAndMatchesRebuild(t *testing.T) {
	s := newStack(t)
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"birthDate":"1996-01-01","sex":"male","heightCm":175,"weightKg":70}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("initial PUT profile status = %d: %s", rec.Code, rec.Body.String())
	}
	first := time.Date(2026, 10, 19, 8, 0, 0, 0, health.IST)
	second := time.Date(2026, 10, 21, 8, 0, 0, 0, health.IST)
	minuteUpload(t, s, "calories-day-a", first, 60, 60, 0)
	minuteUpload(t, s, "calories-day-b", second, 60, 60, 0)

	keysA, keysB := "2026-10-19", "2026-10-21"
	before := dailyCalories(t, s, keysA, keysB)
	for _, key := range []string{keysA, keysB} {
		if before[key] == nil {
			t.Fatalf("before weight change %s dayCaloriesKcal = nil", key)
		}
	}
	if n := s.count(t, "daily_metrics"); n != 2 {
		t.Fatalf("daily_metrics rows = %d, want 2", n)
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"weightKg":90}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("weight PUT status = %d: %s", rec.Code, rec.Body.String())
	}
	after := dailyCalories(t, s, keysA, keysB)
	for _, key := range []string{keysA, keysB} {
		if after[key] == nil || *after[key] == *before[key] {
			t.Fatalf("after weight change %s dayCaloriesKcal = %v, was %v; want recomputed change",
				key, after[key], before[key])
		}
	}
	if n := s.count(t, "daily_energy"); n != 2 {
		t.Fatalf("daily_energy rows = %d, want 2", n)
	}

	rebuilt := replayIntoFreshDB(t, s)
	rebuiltCalories := dailyCalories(t, rebuilt, keysA, keysB)
	if !reflect.DeepEqual(rebuiltCalories, after) {
		t.Fatalf("rebuilt dayCaloriesKcal = %v, want %v", rebuiltCalories, after)
	}
	query := `SELECT day_key::text || ':' || total_kcal || ':' || minutes_with_data
		FROM daily_energy ORDER BY day_key`
	if got, want := rebuilt.queryStrings(t, query), s.queryStrings(t, query); !reflect.DeepEqual(got, want) {
		t.Fatalf("rebuilt daily_energy = %v, want %v", got, want)
	}
}

func TestSleepEditRecomputesCaloriesOfTheEveningBefore(t *testing.T) {
	s := newStack(t)
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"birthDate":"1996-01-01","sex":"male","heightCm":175,"weightKg":70}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT profile status = %d: %s", rec.Code, rec.Body.String())
	}
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, istZone)
	start := time.Date(2026, 12, 5, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	stages := []sleepTestStage{{start, start.Add(4 * time.Hour), 4}, {start.Add(4 * time.Hour), end, 5}}
	uploadSleepRecord(t, s, "sleep-next-day", sleepStagedRecord(t, day, start, end, 81, stages), start, end)
	minuteUpload(t, s, "calories-evening", time.Date(2026, 12, 5, 20, 0, 0, 0, health.IST), 10, 60, 0)
	const evening = "2026-12-05"
	before := dailyCalories(t, s, evening, evening)[evening]

	rec = patchSleep(t, s, appClient, sleepID(day, "m", start),
		`{"start":"2026-12-05T18:00:00Z","end":"2026-12-06T00:00:00Z"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status %d: %s", rec.Code, rec.Body.String())
	}
	after := dailyCalories(t, s, evening, evening)[evening]
	if before == nil || after == nil || *after == *before {
		t.Fatalf("evening dayCaloriesKcal before %v after %v, want a changed value", before, after)
	}
	rebuilt := dailyCalories(t, replayIntoFreshDB(t, s), evening, evening)[evening]
	if rebuilt == nil || *rebuilt != *after {
		t.Fatalf("rebuilt evening dayCaloriesKcal = %v, want %d", rebuilt, *after)
	}
}
