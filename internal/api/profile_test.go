package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func profileMux(t *testing.T, keys auth.KeySet, nonces *fakeNonces, profile *stubProfile) http.Handler {
	t.Helper()
	return newMux(offlineStore(t), testConfig(keys), (&stubIngest{}).run, profile.update, nonces)
}

func putProfile(t *testing.T, handler http.Handler, keys auth.KeySet, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/profile", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	signRequest(t, keys, "phone", req, body)
	return serve(handler, req)
}

func putHRZones(t *testing.T, handler http.Handler, keys auth.KeySet, kid string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/hr-zones", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	signRequest(t, keys, kid, req, body)
	return serve(handler, req)
}

func TestHRZonesPutStructuralAndSemanticFailuresAre400(t *testing.T) {
	keys := testKeys()
	cases := map[string]string{
		"empty body":        ``,
		"missing starts":    `{"maxHrBpm":185}`,
		"missing max":       `{"zoneStartsPct":[50,60,70,80,90]}`,
		"unknown key":       `{"maxHrBpm":185,"zoneStartsPct":[50,60,70,80,90],"x":1}`,
		"max as text":       `{"maxHrBpm":"185","zoneStartsPct":[50,60,70,80,90]}`,
		"max fractional":    `{"maxHrBpm":185.5,"zoneStartsPct":[50,60,70,80,90]}`,
		"max low":           `{"maxHrBpm":119,"zoneStartsPct":[50,60,70,80,90]}`,
		"max high":          `{"maxHrBpm":231,"zoneStartsPct":[50,60,70,80,90]}`,
		"starts four":       `{"maxHrBpm":185,"zoneStartsPct":[50,60,70,80]}`,
		"starts text":       `{"maxHrBpm":185,"zoneStartsPct":"50,60,70,80,90"}`,
		"starts fractional": `{"maxHrBpm":185,"zoneStartsPct":[50,60,70.5,80,90]}`,
		"starts not rising": `{"maxHrBpm":185,"zoneStartsPct":[50,60,60,80,90]}`,
		"starts first low":  `{"maxHrBpm":185,"zoneStartsPct":[29,50,60,70,90]}`,
		"starts last high":  `{"maxHrBpm":185,"zoneStartsPct":[40,55,65,78,100]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			nonces := newFakeNonces()
			profile := &stubProfile{}
			handler := profileMux(t, keys, nonces, profile)
			recorder := putHRZones(t, handler, keys, "phone", []byte(body))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if message := errorMessage(t, recorder); message == "" {
				t.Fatalf("error message empty in %s", recorder.Body.String())
			}
			if profile.calls != 0 {
				t.Fatalf("callback called %d times", profile.calls)
			}
		})
	}
}

func TestProfileFullReplacementCallsCallbackOnce(t *testing.T) {
	keys := testKeys()
	nonces := newFakeNonces()
	profile := &stubProfile{}
	handler := profileMux(t, keys, nonces, profile)
	body := []byte(`{"name":"Anshuman","birthDate":"1995-04-12","sex":"male","heightCm":178.0,"weightKg":74.5}`)

	recorder := putProfile(t, handler, keys, body)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Body.Len() != 0 {
		t.Fatalf("204 carried a body: %q", recorder.Body.String())
	}
	if profile.calls != 1 {
		t.Fatalf("callback calls = %d, want 1", profile.calls)
	}
	got := profile.patch
	if !got.Name.Set || got.Name.Value == nil || *got.Name.Value != "Anshuman" {
		t.Fatalf("name = %+v", got.Name)
	}
	if !got.BirthDate.Set || got.BirthDate.Value == nil || got.BirthDate.Value.Format("2006-01-02") != "1995-04-12" {
		t.Fatalf("birthDate = %+v", got.BirthDate)
	}
	if !got.Sex.Set || got.Sex.Value == nil || *got.Sex.Value != "male" {
		t.Fatalf("sex = %+v", got.Sex)
	}
	if !got.HeightCm.Set || got.HeightCm.Value == nil || *got.HeightCm.Value != 178 ||
		!got.WeightKg.Set || got.WeightKg.Value == nil || *got.WeightKg.Value != 74.5 {
		t.Fatalf("height/weight = %+v/%+v", got.HeightCm, got.WeightKg)
	}
	if got.Units.Set || got.TimeFormat.Set || got.WeekStart.Set || got.ActivityLevel.Set ||
		got.OnBetaBlockers.Set || got.Pregnant.Set || got.SleepNeedMin.Set || got.MaxHR.Set {
		t.Fatalf("omitted preferences marked Set: %+v", got)
	}
	if nonces.consumeCount() != 1 {
		t.Fatalf("nonce consumed %d times", nonces.consumeCount())
	}
}

func TestProfileNullsClearOnlySuppliedFields(t *testing.T) {
	keys := testKeys()
	profile := &stubProfile{}
	handler := profileMux(t, keys, newFakeNonces(), profile)
	body := []byte(`{"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":null}`)

	recorder := putProfile(t, handler, keys, body)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	got := profile.patch
	if !got.Name.Set || got.Name.Value != nil ||
		!got.BirthDate.Set || got.BirthDate.Value != nil ||
		!got.Sex.Set || got.Sex.Value != nil ||
		!got.HeightCm.Set || got.HeightCm.Value != nil ||
		!got.WeightKg.Set || got.WeightKg.Value != nil {
		t.Fatalf("cleared fields = %+v", got)
	}
	if got.Units.Set || got.ActivityLevel.Set || got.SleepNeedMin.Set || got.MaxHR.Set {
		t.Fatalf("omitted fields marked Set = %+v", got)
	}
}

func TestProfilePartialUpdatesAndExplicitClears(t *testing.T) {
	keys := testKeys()

	t.Run("units only", func(t *testing.T) {
		profile := &stubProfile{}
		handler := profileMux(t, keys, newFakeNonces(), profile)
		recorder := putProfile(t, handler, keys, []byte(`{"units":"imperial"}`))
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
		}
		if !profile.patch.Units.Set || *profile.patch.Units.Value != "imperial" {
			t.Fatalf("units = %+v", profile.patch.Units)
		}
		if profile.patch.Name.Set || profile.patch.WeightKg.Set || profile.patch.TimeFormat.Set {
			t.Fatalf("unexpected set fields: %+v", profile.patch)
		}
	})

	t.Run("false booleans preserved", func(t *testing.T) {
		profile := &stubProfile{}
		handler := profileMux(t, keys, newFakeNonces(), profile)
		recorder := putProfile(t, handler, keys, []byte(`{"onBetaBlockers":false,"pregnant":false}`))
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
		}
		if !profile.patch.OnBetaBlockers.Set || profile.patch.OnBetaBlockers.Value == nil || *profile.patch.OnBetaBlockers.Value {
			t.Fatalf("onBetaBlockers = %+v", profile.patch.OnBetaBlockers)
		}
		if !profile.patch.Pregnant.Set || profile.patch.Pregnant.Value == nil || *profile.patch.Pregnant.Value {
			t.Fatalf("pregnant = %+v", profile.patch.Pregnant)
		}
	})

	t.Run("explicit null clears extras", func(t *testing.T) {
		profile := &stubProfile{}
		handler := profileMux(t, keys, newFakeNonces(), profile)
		recorder := putProfile(t, handler, keys, []byte(`{"activityLevel":null,"sleepNeedMin":null,"maxHr":null}`))
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
		}
		if !profile.patch.ActivityLevel.Set || profile.patch.ActivityLevel.Value != nil {
			t.Fatalf("activityLevel = %+v", profile.patch.ActivityLevel)
		}
		if !profile.patch.SleepNeedMin.Set || profile.patch.SleepNeedMin.Value != nil {
			t.Fatalf("sleepNeedMin = %+v", profile.patch.SleepNeedMin)
		}
		if !profile.patch.MaxHR.Set || profile.patch.MaxHR.Value != nil {
			t.Fatalf("maxHr = %+v", profile.patch.MaxHR)
		}
		if profile.patch.WeightKg.Set || profile.patch.BirthDate.Set {
			t.Fatalf("omitted core fields marked Set: %+v", profile.patch)
		}
	})
}

func TestProfileStructuralFailuresAre400(t *testing.T) {
	keys := testKeys()
	cases := map[string]string{
		"empty body":                     ``,
		"empty object":                   `{}`,
		"array":                          `[]`,
		"trailing":                       `{"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":null} {}`,
		"unknown key":                    `{"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":null,"age":30}`,
		"duplicate key":                  `{"name":null,"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":null}`,
		"null root":                      `null`,
		"name wrong type":                `{"name":7,"birthDate":null,"sex":null,"heightCm":null,"weightKg":null}`,
		"number as text":                 `{"name":null,"birthDate":null,"sex":null,"heightCm":"178","weightKg":null}`,
		"units null":                     `{"units":null}`,
		"timeFormat null":                `{"timeFormat":null}`,
		"weekStart null":                 `{"weekStart":null}`,
		"onBetaBlockers null":            `{"onBetaBlockers":null}`,
		"pregnant as text":               `{"pregnant":"false"}`,
		"onBetaBlockers int":             `{"onBetaBlockers":0}`,
		"sleepNeedMin as text":           `{"sleepNeedMin":"480"}`,
		"maxHr as text":                  `{"maxHr":"190"}`,
		"read-only sleepNeedSource":      `{"sleepNeedSource":"profile"}`,
		"read-only sleepNeedAgeRangeMin": `{"sleepNeedAgeRangeMin":420}`,
		"read-only sleepNeedAgeRangeMax": `{"sleepNeedAgeRangeMax":540}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			nonces := newFakeNonces()
			profile := &stubProfile{}
			handler := profileMux(t, keys, nonces, profile)
			recorder := putProfile(t, handler, keys, []byte(body))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != "invalid_body" {
				t.Fatalf("code = %q", code)
			}
			if profile.calls != 0 {
				t.Fatalf("callback called %d times", profile.calls)
			}
			if nonces.consumeCount() != 0 {
				t.Fatalf("structural failure consumed a nonce")
			}
		})
	}
}

func TestProfileSemanticFailuresAre422(t *testing.T) {
	keys := testKeys()
	longName := strings.Repeat("a", 101)
	cases := map[string]string{
		"future birth date":       `{"name":null,"birthDate":"2999-01-01","sex":null,"heightCm":null,"weightKg":null}`,
		"1900 boundary":           `{"name":null,"birthDate":"1900-01-01","sex":null,"heightCm":null,"weightKg":null}`,
		"bad date":                `{"name":null,"birthDate":"12/04/1995","sex":null,"heightCm":null,"weightKg":null}`,
		"sex typo":                `{"name":null,"birthDate":null,"sex":"m","heightCm":null,"weightKg":null}`,
		"short height":            `{"name":null,"birthDate":null,"sex":null,"heightCm":49.9,"weightKg":null}`,
		"tall height":             `{"name":null,"birthDate":null,"sex":null,"heightCm":250.1,"weightKg":null}`,
		"light weight":            `{"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":19.9}`,
		"heavy weight":            `{"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":300.1}`,
		"name control":            `{"name":"a\u0000b","birthDate":null,"sex":null,"heightCm":null,"weightKg":null}`,
		"name too long":           `{"name":"` + longName + `","birthDate":null,"sex":null,"heightCm":null,"weightKg":null}`,
		"nonfinite height":        `{"name":null,"birthDate":null,"sex":null,"heightCm":1e999,"weightKg":null}`,
		"invalid units":           `{"units":"stone"}`,
		"invalid timeFormat":      `{"timeFormat":"military"}`,
		"invalid weekStart":       `{"weekStart":"tuesday"}`,
		"invalid activityLevel":   `{"activityLevel":"extreme"}`,
		"sleepNeedMin zero":       `{"sleepNeedMin":0}`,
		"sleepNeedMin low":        `{"sleepNeedMin":299}`,
		"sleepNeedMin high":       `{"sleepNeedMin":721}`,
		"sleepNeedMin fractional": `{"sleepNeedMin":480.5}`,
		"maxHr zero":              `{"maxHr":0}`,
		"maxHr low":               `{"maxHr":119}`,
		"maxHr high":              `{"maxHr":231}`,
		"maxHr fractional":        `{"maxHr":185.5}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			nonces := newFakeNonces()
			profile := &stubProfile{}
			handler := profileMux(t, keys, nonces, profile)
			recorder := putProfile(t, handler, keys, []byte(body))
			if recorder.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != "invalid_profile" {
				t.Fatalf("code = %q", code)
			}
			if profile.calls != 0 {
				t.Fatalf("callback called %d times", profile.calls)
			}
			if nonces.consumeCount() != 1 {
				t.Fatalf("semantic failure consumed %d nonces, want 1", nonces.consumeCount())
			}
		})
	}
}

func TestProfileSemanticBoundaryValuesAccepted(t *testing.T) {
	keys := testKeys()
	cases := []string{
		`{"units":"metric","timeFormat":"24h","weekStart":"monday","activityLevel":"none","sleepNeedMin":300,"maxHr":120}`,
		`{"units":"imperial","timeFormat":"12h","weekStart":"sunday","activityLevel":"light","sleepNeedMin":720,"maxHr":230}`,
		`{"weekStart":"saturday","activityLevel":"low"}`,
		`{"activityLevel":"mid"}`,
		`{"activityLevel":"high"}`,
	}
	for _, body := range cases {
		profile := &stubProfile{}
		handler := profileMux(t, keys, newFakeNonces(), profile)
		recorder := putProfile(t, handler, keys, []byte(body))
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("%s status = %d body = %s", body, recorder.Code, recorder.Body.String())
		}
		if profile.calls != 1 {
			t.Fatalf("%s callback calls = %d", body, profile.calls)
		}
	}
}

func TestProfileOversizeIs413(t *testing.T) {
	keys := testKeys()
	nonces := newFakeNonces()
	profile := &stubProfile{}
	handler := profileMux(t, keys, nonces, profile)
	body := []byte(strings.Repeat("a", int(maxProfileBody)+1))

	recorder := putProfile(t, handler, keys, body)
	if recorder.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", recorder.Code)
	}
	if code := errorCode(t, recorder); code != "payload_too_large" {
		t.Fatalf("code = %q", code)
	}
	if profile.calls != 0 || nonces.consumeCount() != 0 {
		t.Fatalf("oversize request reached the service or the nonce")
	}
}

func TestProfileCallbackFailureIsNot204(t *testing.T) {
	keys := testKeys()
	body := []byte(`{"name":null,"birthDate":null,"sex":null,"heightCm":null,"weightKg":null}`)
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"store", errors.New("db down"), http.StatusInternalServerError, "internal"},
		{"invalid row", &store.InvalidRowError{Table: "profile", Reason: "rejected"},
			http.StatusUnprocessableEntity, "invalid_profile"},
		{"deadline", context.DeadlineExceeded, http.StatusServiceUnavailable, "request_timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := &stubProfile{err: tc.err}
			handler := profileMux(t, keys, newFakeNonces(), profile)
			recorder := putProfile(t, handler, keys, body)
			if recorder.Code != tc.status {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != tc.code {
				t.Fatalf("code = %q, want %q", code, tc.code)
			}
		})
	}
}

func TestHRZonesPutClearsAndStoresValues(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantMax    *int
		wantStarts *[5]int
	}{
		{"values", `{"maxHrBpm":185,"zoneStartsPct":[40,55,65,78,92]}`, new(185), &[5]int{40, 55, 65, 78, 92}},
		{"null max", `{"maxHrBpm":null,"zoneStartsPct":[40,55,65,78,92]}`, nil, &[5]int{40, 55, 65, 78, 92}},
		{"null starts", `{"maxHrBpm":200,"zoneStartsPct":null}`, new(200), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := prepareHRZones(httptest.NewRequest(http.MethodPut, "/api/hr-zones", nil), []byte(tc.body))
			if err != nil {
				t.Fatalf("prepare: %v", err)
			}
			payload := raw.(hrZonesPayload)
			if !sameIntPointer(payload.maxHr, tc.wantMax) {
				t.Fatalf("maxHr = %v, want %v", payload.maxHr, tc.wantMax)
			}
			if !sameStartsPointer(payload.zoneStarts, tc.wantStarts) {
				t.Fatalf("zoneStarts = %v, want %v", payload.zoneStarts, tc.wantStarts)
			}
		})
	}
}

func TestHRZonesPutWebKeyIsForbidden(t *testing.T) {
	keys := testKeys()
	profile := &stubProfile{}
	handler := profileMux(t, keys, newFakeNonces(), profile)
	recorder := putHRZones(t, handler, keys, "web", []byte(`{"maxHrBpm":185,"zoneStartsPct":[50,60,70,80,90]}`))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if profile.calls != 0 {
		t.Fatalf("callback called %d times", profile.calls)
	}
}

func sameIntPointer(got, want *int) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}

func sameStartsPointer(got, want *[5]int) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}

func TestProfileResponseMapping(t *testing.T) {
	today := health.Day(2026, time.December, 13)

	t.Run("empty profile keeps every key null", func(t *testing.T) {
		raw, err := json.Marshal(profileResponseOf(store.Profile{}, today))
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		wantKeys := []string{
			"name", "birthDate", "sex", "heightCm", "weightKg",
			"units", "timeFormat", "weekStart", "activityLevel",
			"onBetaBlockers", "pregnant",
			"sleepNeedMin", "sleepNeedSource", "sleepNeedAgeRangeMin", "sleepNeedAgeRangeMax",
		}
		if len(decoded) != len(wantKeys) {
			t.Fatalf("keys = %d, want %d: %s", len(decoded), len(wantKeys), raw)
		}
		for _, k := range wantKeys {
			if val, ok := decoded[k]; !ok || val != nil {
				t.Fatalf("key %s = %v (present=%v), want null", k, val, ok)
			}
		}
	})

	t.Run("age guidelines", func(t *testing.T) {
		cases := []struct {
			name    string
			birth   time.Time
			wantMin int
			wantMax int
			wantMid int
		}{
			{"age 0", health.Day(2026, time.June, 1), 720, 900, 810},
			{"age 2", health.Day(2024, time.June, 1), 660, 840, 750},
			{"age 4", health.Day(2022, time.June, 1), 600, 780, 690},
			{"age 10", health.Day(2016, time.June, 1), 540, 660, 600},
			{"age 15", health.Day(2011, time.June, 1), 480, 600, 540},
			{"age 35", health.Day(1991, time.December, 13), 420, 540, 480},
			{"day before 36th birthday", health.Day(1990, time.December, 14), 420, 540, 480},
			{"age 36", health.Day(1990, time.December, 13), 420, 540, 480},
			{"age 65", health.Day(1961, time.December, 13), 420, 480, 450},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				resp := profileResponseOf(store.Profile{BirthDate: &tc.birth}, today)
				if resp.SleepNeedSource == nil || *resp.SleepNeedSource != "age" {
					t.Fatalf("source = %v, want age", resp.SleepNeedSource)
				}
				if resp.SleepNeedMin == nil || *resp.SleepNeedMin != tc.wantMid {
					t.Fatalf("sleepNeedMin = %v, want %d", resp.SleepNeedMin, tc.wantMid)
				}
				if resp.SleepNeedAgeRangeMin == nil || *resp.SleepNeedAgeRangeMin != tc.wantMin ||
					resp.SleepNeedAgeRangeMax == nil || *resp.SleepNeedAgeRangeMax != tc.wantMax {
					t.Fatalf("ageRange = %v..%v, want %d..%d",
						resp.SleepNeedAgeRangeMin, resp.SleepNeedAgeRangeMax, tc.wantMin, tc.wantMax)
				}
			})
		}
	})

	t.Run("explicit sleepNeed overrides age", func(t *testing.T) {
		birth := health.Day(1990, time.December, 13)
		need := 450
		resp := profileResponseOf(store.Profile{BirthDate: &birth, SleepNeedMin: &need}, today)
		if resp.SleepNeedSource == nil || *resp.SleepNeedSource != "profile" ||
			resp.SleepNeedMin == nil || *resp.SleepNeedMin != 450 {
			t.Fatalf("explicit need = %v (%v)", resp.SleepNeedMin, resp.SleepNeedSource)
		}
		if resp.SleepNeedAgeRangeMin == nil || *resp.SleepNeedAgeRangeMin != 420 ||
			resp.SleepNeedAgeRangeMax == nil || *resp.SleepNeedAgeRangeMax != 540 {
			t.Fatalf("ageRange = %v..%v", resp.SleepNeedAgeRangeMin, resp.SleepNeedAgeRangeMax)
		}
		noBirth := profileResponseOf(store.Profile{SleepNeedMin: &need}, today)
		if noBirth.SleepNeedSource == nil || *noBirth.SleepNeedSource != "profile" ||
			noBirth.SleepNeedMin == nil || *noBirth.SleepNeedMin != 450 ||
			noBirth.SleepNeedAgeRangeMin != nil || noBirth.SleepNeedAgeRangeMax != nil {
			t.Fatalf("explicit need without birth = %+v", noBirth)
		}
	})
}
