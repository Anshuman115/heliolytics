package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func yourNormalMux(t *testing.T, keys auth.KeySet) (http.Handler, *store.Store) {
	t.Helper()
	st := testStore(t)
	handler := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	return handler, st
}

func getYourNormal(t *testing.T, handler http.Handler, keys auth.KeySet, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	signRequest(t, keys, "web", req, nil)
	return serve(handler, req)
}

type yourNormalBody struct {
	DayKey   string `json:"dayKey"`
	Baseline struct {
		Nights int `json:"nights"`
		Of     int `json:"of"`
	} `json:"baseline"`
	Signals []struct {
		ID            string   `json:"id"`
		Label         string   `json:"label"`
		Today         *float64 `json:"today"`
		Low           *float64 `json:"low"`
		High          *float64 `json:"high"`
		PreviousLow   *float64 `json:"previousLow"`
		PreviousHigh  *float64 `json:"previousHigh"`
		NightsCounted int      `json:"nightsCounted"`
		PartialNights int      `json:"partialNights"`
	} `json:"signals"`
}

func seedYourNormalSleep(t *testing.T, st *store.Store, session string, mainDays, napDays []string) {
	t.Helper()
	seedSession(t, st, session)
	for _, dayKey := range append(append([]string{}, mainDays...), napDays...) {
		day, err := health.ParseDay(dayKey)
		if err != nil {
			t.Fatalf("parse day %q: %v", dayKey, err)
		}
		start := day.Add(20 * time.Hour)
		end := start.Add(10 * time.Hour)
		if containsString(napDays, dayKey) {
			start = day.Add(12 * time.Hour)
			end = start.Add(time.Hour)
		}
		seed(t, st, `INSERT INTO sleep_sessions
			(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
			 stages, stages_truncated, observed_at, session_id)
			VALUES ($1, $2, $3, $4, 60, 0, 0, 60, 0, '[]'::jsonb, false, $1, $5)`,
			start, end, dayKey, !containsString(mainDays, dayKey), session)
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestYourNormalEmptyAndInvalidDate(t *testing.T) {
	keys := testKeys()
	handler, _ := yourNormalMux(t, keys)

	recorder := getYourNormal(t, handler, keys, "/api/your-normal?date=2026-11-30")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body yourNormalBody
	decodeJSON(t, recorder, &body)
	if body.DayKey != "2026-11-30" {
		t.Fatalf("dayKey = %q", body.DayKey)
	}
	if body.Baseline.Nights != 0 || body.Baseline.Of != health.BandMinNights {
		t.Fatalf("baseline = %+v", body.Baseline)
	}
	if body.Signals == nil || len(body.Signals) != 0 {
		t.Fatalf("signals = %v, want []", body.Signals)
	}

	cases := []struct {
		name   string
		target string
	}{
		{"malformed", "/api/your-normal?date=2026-13-01"},
		{"not a date", "/api/your-normal?date=nope"},
		{"repeated", "/api/your-normal?date=2026-11-30&date=2026-11-29"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := getYourNormal(t, handler, keys, tc.target)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
			}
			if code := errorCode(t, recorder); code != "invalid_date" {
				t.Fatalf("code = %q", code)
			}
		})
	}
}

func TestYourNormalBandNeeds14Nights(t *testing.T) {
	keys := testKeys()
	handler, st := yourNormalMux(t, keys)

	seedNights := func(date time.Time, count int) {
		for i := range count {
			day := formatDay(date.AddDate(0, 0, -(i + 1)))
			seed(t, st, `INSERT INTO daily_metrics (day_key, hrv_rmssd_ms) VALUES ($1, $2)`, day, i+1)
		}
	}

	seedNights(time.Date(2026, time.November, 30, 0, 0, 0, 0, health.IST), 13)
	var body yourNormalBody
	decodeJSON(t, getYourNormal(t, handler, keys, "/api/your-normal?date=2026-11-30"), &body)
	if len(body.Signals) != 1 || body.Signals[0].ID != "hrv" {
		t.Fatalf("signals with 13 nights = %+v", body.Signals)
	}
	if body.Signals[0].Low != nil || body.Signals[0].High != nil ||
		body.Signals[0].PreviousLow != nil || body.Signals[0].PreviousHigh != nil {
		t.Fatalf("13 nights formed a band: %+v", body.Signals[0])
	}
	if body.Signals[0].NightsCounted != 13 {
		t.Fatalf("nightsCounted = %d, want 13", body.Signals[0].NightsCounted)
	}

	seed(t, st, `INSERT INTO daily_metrics (day_key, hrv_rmssd_ms) VALUES ('2026-11-16', 14)`)
	body = yourNormalBody{}
	decodeJSON(t, getYourNormal(t, handler, keys, "/api/your-normal?date=2026-11-30"), &body)
	if len(body.Signals) != 1 || body.Signals[0].Low == nil || body.Signals[0].High == nil {
		t.Fatalf("14 nights did not form a band: %+v", body.Signals)
	}
	if body.Signals[0].NightsCounted != 14 {
		t.Fatalf("nightsCounted = %d, want 14", body.Signals[0].NightsCounted)
	}
}

func TestYourNormalTargetAndLaterNightsDoNotChangeBand(t *testing.T) {
	keys := testKeys()
	handler, st := yourNormalMux(t, keys)
	for i := range 14 {
		day := formatDay(time.Date(2026, time.November, 29-i, 0, 0, 0, 0, health.IST))
		seed(t, st, `INSERT INTO daily_metrics (day_key, hrv_rmssd_ms) VALUES ($1, $2)`, day, 50+i)
	}
	seed(t, st, `INSERT INTO daily_metrics (day_key, hrv_rmssd_ms) VALUES ('2026-11-30', 55)`)

	var before yourNormalBody
	decodeJSON(t, getYourNormal(t, handler, keys, "/api/your-normal?date=2026-11-30"), &before)
	if len(before.Signals) != 1 || before.Signals[0].Today == nil || *before.Signals[0].Today != 55 {
		t.Fatalf("initial signal = %+v", before.Signals)
	}
	if before.Signals[0].Low == nil || before.Signals[0].High == nil {
		t.Fatalf("initial band is null: %+v", before.Signals[0])
	}

	seed(t, st, `UPDATE daily_metrics SET hrv_rmssd_ms = 299 WHERE day_key = '2026-11-30'`)
	seed(t, st, `INSERT INTO daily_metrics (day_key, hrv_rmssd_ms) VALUES ('2026-12-01', 250)`)
	var after yourNormalBody
	decodeJSON(t, getYourNormal(t, handler, keys, "/api/your-normal?date=2026-11-30"), &after)
	if len(after.Signals) != 1 || after.Signals[0].Today == nil || *after.Signals[0].Today != 299 {
		t.Fatalf("target value did not change today: %+v", after.Signals)
	}
	if *after.Signals[0].Low != *before.Signals[0].Low || *after.Signals[0].High != *before.Signals[0].High {
		t.Fatalf("band changed from %v..%v to %v..%v",
			*before.Signals[0].Low, *before.Signals[0].High, *after.Signals[0].Low, *after.Signals[0].High)
	}
	if after.Signals[0].NightsCounted != before.Signals[0].NightsCounted {
		t.Fatalf("nightsCounted changed from %d to %d",
			before.Signals[0].NightsCounted, after.Signals[0].NightsCounted)
	}
}

func TestYourNormalSignalsPartialNightsAndTemperatureDeviation(t *testing.T) {
	keys := testKeys()
	handler, st := yourNormalMux(t, keys)
	seedYourNormalSleep(t, st, "yn-sleep",
		[]string{"2026-11-29", "2026-11-28", "2026-11-27"}, []string{"2026-11-26"})
	seed(t, st, `INSERT INTO daily_metrics
		(day_key, hrv_rmssd_ms, resting_hr, resp_rate, skin_temp_night_c, skin_temp_dev_c)
		VALUES
		('2026-11-29', 50, 60, 14, 36.0, 0.1),
		('2026-11-28', NULL, 61, 14.2, 36.0, 0.2),
		('2026-11-27', 52, 62, NULL, 36.0, -0.3),
		('2026-11-30', 53, 63, 14.1, 36.5, 0.4)`)

	recorder := getYourNormal(t, handler, keys, "/api/your-normal?date=2026-11-30")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body yourNormalBody
	decodeJSON(t, recorder, &body)
	if body.Baseline.Nights != 3 || body.Baseline.Of != health.BandMinNights {
		t.Fatalf("baseline = %+v, want 3 of %d", body.Baseline, health.BandMinNights)
	}
	want := []struct {
		id, label    string
		nights, part int
		today        float64
	}{
		{"hrv", "HRV", 2, 1, 53},
		{"rhr", "Resting HR", 3, 0, 63},
		{"breath", "Breath", 2, 1, 14.1},
		{"temp", "Skin temperature", 3, 0, 0.4},
	}
	if len(body.Signals) != len(want) {
		t.Fatalf("signals = %d, want %d: %+v", len(body.Signals), len(want), body.Signals)
	}
	for i, entry := range want {
		got := body.Signals[i]
		if got.ID != entry.id || got.Label != entry.label ||
			got.NightsCounted != entry.nights || got.PartialNights != entry.part {
			t.Fatalf("signal %d = %+v, want %+v", i, got, entry)
		}
		if got.Today == nil || *got.Today != entry.today {
			t.Fatalf("%s today = %v, want %v", entry.id, got.Today, entry.today)
		}
	}
}

func TestYourNormalKeepsSignalWithOnlyPreviousValues(t *testing.T) {
	keys := testKeys()
	handler, st := yourNormalMux(t, keys)
	seed(t, st, `INSERT INTO daily_metrics (day_key, resp_rate) VALUES ('2026-10-31', 15)`)
	var body yourNormalBody
	decodeJSON(t, getYourNormal(t, handler, keys, "/api/your-normal?date=2026-11-30"), &body)
	if len(body.Signals) != 1 || body.Signals[0].ID != "breath" {
		t.Fatalf("signals = %+v, want breath from previous window", body.Signals)
	}
	if body.Signals[0].Today != nil || body.Signals[0].Low != nil || body.Signals[0].High != nil {
		t.Fatalf("signal should carry null today and band: %+v", body.Signals[0])
	}
}
