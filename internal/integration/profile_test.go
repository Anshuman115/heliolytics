package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
)

func putProfileReq(t *testing.T, s *stack, client auth.Client, body string) *http.Response {
	t.Helper()
	rec := s.serve(s.newRequest(t, client, http.MethodPut, "/api/profile", "", []byte(body), "application/json"))
	return rec.Result()
}

func getJSONMap(t *testing.T, s *stack, client auth.Client, path string) map[string]any {
	t.Helper()
	rec := s.get(t, client, path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s (%s) status = %d: %s", path, client, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return out
}

func TestProfileEmptyReadsAndAuthScopes(t *testing.T) {
	s := newStack(t)

	for _, client := range []auth.Client{appClient, dashboardClient} {
		prof := getJSONMap(t, s, client, "/api/profile")
		wantKeys := []string{
			"name", "birthDate", "sex", "heightCm", "weightKg",
			"units", "timeFormat", "weekStart", "activityLevel",
			"onBetaBlockers", "pregnant",
			"sleepNeedMin", "sleepNeedSource", "sleepNeedAgeRangeMin", "sleepNeedAgeRangeMax",
		}
		if len(prof) != len(wantKeys) {
			t.Fatalf("GET /api/profile (%s) keys = %d, want %d: %v", client, len(prof), len(wantKeys), prof)
		}
		for _, k := range wantKeys {
			if val, ok := prof[k]; !ok || val != nil {
				t.Fatalf("empty profile %s = %v (present=%v), want null", k, val, ok)
			}
		}

		zones := getJSONMap(t, s, client, "/api/hr-zones")
		if len(zones) != 6 || zones["maxHrBpm"] != 190.0 || zones["source"] != "fallback" ||
			zones["profileRevision"] != 0.0 || zones["modelVersion"] != "maxhr-1" {
			t.Fatalf("empty hr-zones (%s) = %v, want fallback 190 at revision 0", client, zones)
		}
	}

	resp := putProfileReq(t, s, dashboardClient, `{"units":"metric"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("web PUT /api/profile status = %d, want 403", resp.StatusCode)
	}
	if n := s.count(t, "profile"); n != 0 {
		t.Fatalf("profile rows = %d after forbidden write, want 0", n)
	}
}

func TestProfilePartialUpdatesExplicitClearsAndHRZones(t *testing.T) {
	s := newStack(t)

	for _, body := range []string{
		`{"units":"imperial"}`,
		`{"weightKg":74.5}`,
	} {
		rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "", []byte(body), "application/json"))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s status = %d: %s", body, rec.Code, rec.Body.String())
		}
	}

	prof := getJSONMap(t, s, appClient, "/api/profile")
	if prof["units"] != "imperial" || prof["weightKg"] != 74.5 || prof["name"] != nil || prof["birthDate"] != nil {
		t.Fatalf("after partial updates = %v", prof)
	}

	// Core profile write + preferences + extras with true then false booleans.
	for _, body := range []string{
		`{"name":"Anshuman","birthDate":"1990-02-03","sex":"male","heightCm":178,"weightKg":74.5}`,
		`{"units":"metric","timeFormat":"24h","weekStart":"monday"}`,
		`{"activityLevel":"mid","onBetaBlockers":true,"pregnant":true,"sleepNeedMin":450}`,
		`{"activityLevel":"high","onBetaBlockers":false,"pregnant":false,"sleepNeedMin":450}`,
	} {
		rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "", []byte(body), "application/json"))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("PUT %s status = %d: %s", body, rec.Code, rec.Body.String())
		}
	}

	prof = getJSONMap(t, s, dashboardClient, "/api/profile")
	if prof["name"] != "Anshuman" || prof["birthDate"] != "1990-02-03" || prof["sex"] != "male" ||
		prof["heightCm"] != 178.0 || prof["weightKg"] != 74.5 ||
		prof["units"] != "metric" || prof["timeFormat"] != "24h" || prof["weekStart"] != "monday" ||
		prof["activityLevel"] != "high" ||
		prof["onBetaBlockers"] != false || prof["pregnant"] != false ||
		prof["sleepNeedMin"] != 450.0 || prof["sleepNeedSource"] != "profile" ||
		prof["sleepNeedAgeRangeMin"] != 420.0 || prof["sleepNeedAgeRangeMax"] != 540.0 {
		t.Fatalf("populated profile = %v", prof)
	}

	// Invalid updates must not mutate persisted fields.
	for _, bad := range []struct {
		body   string
		status int
	}{
		{`{"units":null}`, http.StatusBadRequest},
		{`{"sleepNeedSource":"profile"}`, http.StatusBadRequest},
		{`{"maxHr":119}`, http.StatusUnprocessableEntity},
		{`{"maxHr":231}`, http.StatusUnprocessableEntity},
		{`{"sleepNeedMin":0}`, http.StatusUnprocessableEntity},
	} {
		rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "", []byte(bad.body), "application/json"))
		if rec.Code != bad.status {
			t.Fatalf("PUT %s status = %d, want %d", bad.body, rec.Code, bad.status)
		}
	}

	// Explicit null clears sleepNeedMin and activityLevel while preserving weight and birthDate.
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"sleepNeedMin":null,"activityLevel":null}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("clear extras status = %d: %s", rec.Code, rec.Body.String())
	}
	prof = getJSONMap(t, s, appClient, "/api/profile")
	if prof["activityLevel"] != nil || prof["sleepNeedMin"] != 480.0 || prof["sleepNeedSource"] != "age" ||
		prof["weightKg"] != 74.5 || prof["birthDate"] != "1990-02-03" ||
		prof["onBetaBlockers"] != false || prof["pregnant"] != false {
		t.Fatalf("after clearing extras = %v", prof)
	}

	// Verify GET /api/hr-zones lifecycle: age -> override -> age -> null.
	birth := health.Day(1990, time.February, 3)
	age := health.CompletedAge(health.DayOf(time.Now()), birth)
	wantAgeMaxHR := float64((2080 - 7*age + 5) / 10)

	zones := getJSONMap(t, s, dashboardClient, "/api/hr-zones")
	if zones["maxHrBpm"] != wantAgeMaxHR || zones["source"] != "age" {
		t.Fatalf("age hr-zones = %v, want (%v, age)", zones, wantAgeMaxHR)
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"maxHr":185}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("set maxHr status = %d: %s", rec.Code, rec.Body.String())
	}
	zones = getJSONMap(t, s, appClient, "/api/hr-zones")
	if zones["maxHrBpm"] != 185.0 || zones["source"] != "manual" {
		t.Fatalf("override hr-zones = %v, want (185, manual)", zones)
	}

	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"maxHr":null}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("clear maxHr status = %d: %s", rec.Code, rec.Body.String())
	}
	zones = getJSONMap(t, s, appClient, "/api/hr-zones")
	if zones["maxHrBpm"] != wantAgeMaxHR || zones["source"] != "age" {
		t.Fatalf("reverted hr-zones = %v, want (%v, age)", zones, wantAgeMaxHR)
	}

	// Clearing birthDate removes both age sleep guideline and age HR estimate.
	rec = s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "",
		[]byte(`{"birthDate":null}`), "application/json"))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("clear birthDate status = %d: %s", rec.Code, rec.Body.String())
	}
	prof = getJSONMap(t, s, appClient, "/api/profile")
	if prof["birthDate"] != nil || prof["sleepNeedMin"] != nil || prof["sleepNeedSource"] != nil ||
		prof["sleepNeedAgeRangeMin"] != nil || prof["sleepNeedAgeRangeMax"] != nil || prof["weightKg"] != 74.5 {
		t.Fatalf("after clearing birthDate = %v", prof)
	}
	zones = getJSONMap(t, s, appClient, "/api/hr-zones")
	if zones["maxHrBpm"] != 190.0 || zones["source"] != "fallback" {
		t.Fatalf("no-birthDate hr-zones = %v, want (190, fallback)", zones)
	}
}

func TestProfileConfirmationDates(t *testing.T) {
	s := newStack(t)
	type dates struct{ body, answer string }
	put := func(body string) dates {
		t.Helper()
		resp := putProfileReq(t, s, appClient, body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("PUT %s status = %d", body, resp.StatusCode)
		}
		column := func(name string) string {
			return s.queryText(t, `SELECT coalesce(to_char(`+name+` AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), '') FROM profile`)
		}
		return dates{column("body_confirmed_at"), column("activity_answered_at")}
	}
	if got := put(`{"name":"A"}`); got.body != "" || got.answer != "" {
		t.Fatalf("name only = %v", got)
	}
	if got := put(`{"weightKg":70,"heightCm":170}`); got.body == "" || got.answer != "" {
		t.Fatalf("body = %v", got)
	}
	if got := put(`{"activityLevel":"none"}`); got.answer == "" {
		t.Fatalf("answer = %v", got)
	}
	old := "2026-01-02T03:04:05Z"
	if _, err := s.sql.Exec(t.Context(),
		`UPDATE profile SET body_confirmed_at = $1::text::timestamptz, activity_answered_at = $1::text::timestamptz`, old); err != nil {
		t.Fatal(err)
	}
	if got := put(`{"name":"B"}`); got.body != old || got.answer != old {
		t.Fatalf("a name change moved a date: %v", got)
	}
	if got := put(`{"weightKg":70}`); got.body == old || got.answer != old {
		t.Fatalf("same weight again = %v", got)
	}
	if got := put(`{"activityLevel":null}`); got.answer != "" {
		t.Fatalf("cleared answer = %v", got)
	}
}

func TestProfilePreferencesAndMaxHRSurviveReplay(t *testing.T) {
	s := newStack(t)
	body := `{"name":"Replay","birthDate":"1990-02-03","sex":"female","heightCm":165,"weightKg":60,"units":"imperial","timeFormat":"12h","weekStart":"sunday","activityLevel":"light","onBetaBlockers":false,"pregnant":false,"sleepNeedMin":450,"maxHr":182}`
	for _, body := range []string{
		body,
		`{"units":"metric"}`,
	} {
		rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/profile", "", []byte(body), "application/json"))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("PUT profile %s status = %d: %s", body, rec.Code, rec.Body.String())
		}
	}

	replayed := replayIntoFreshDB(t, s)
	wantProf := getJSONMap(t, s, dashboardClient, "/api/profile")
	gotProf := getJSONMap(t, replayed, dashboardClient, "/api/profile")
	for k, wantVal := range wantProf {
		if gotProf[k] != wantVal {
			t.Fatalf("replayed profile %s = %v, want %v", k, gotProf[k], wantVal)
		}
	}
	wantZones := getJSONMap(t, s, dashboardClient, "/api/hr-zones")
	gotZones := getJSONMap(t, replayed, dashboardClient, "/api/hr-zones")
	if wantZones["profileRevision"] != 2.0 {
		t.Fatalf("source profileRevision = %v, want 2", wantZones["profileRevision"])
	}
	if gotZones["maxHrBpm"] != wantZones["maxHrBpm"] || gotZones["source"] != wantZones["source"] ||
		gotZones["profileRevision"] != wantZones["profileRevision"] {
		t.Fatalf("replayed hr-zones = %v, want %v", gotZones, wantZones)
	}
}
