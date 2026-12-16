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

type breathingAPIBand struct {
	Low  *float64 `json:"low"`
	High *float64 `json:"high"`
}

type breathingAPINight struct {
	DayKey  string   `json:"dayKey"`
	PerHour *float64 `json:"perHour"`
}

type breathingAPIBody struct {
	DayKey  string              `json:"dayKey"`
	Events  *int                `json:"events"`
	PerHour *float64            `json:"perHour"`
	Band    *breathingAPIBand   `json:"band"`
	Nights7 []breathingAPINight `json:"nights7"`
	Reason  *string             `json:"reason"`
}

func breathingMux(t *testing.T, keys auth.KeySet) (http.Handler, *store.Store) {
	t.Helper()
	st := testStore(t)
	handler := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	return handler, st
}

func seedBreathingSession(t *testing.T, st *store.Store, id string) {
	t.Helper()
	seed(t, st, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ($1, '02:00:00:00:00:01', '2026-01-01T00:00:00Z', '2027-01-01T00:00:00Z', '{"chunked":[]}'::jsonb)`, id)
}

func seedBreathingSleep(t *testing.T, st *store.Store, session string, day time.Time, totalMins int) time.Time {
	t.Helper()
	start := day.Add(-2 * time.Hour)
	end := start.Add(time.Duration(totalMins) * time.Minute)
	seed(t, st, `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, score, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		VALUES ($1, $2, $3, false, 70, $4, 0, 0, $4, 0, '[]'::jsonb, false, $1, $5)`,
		start, end, day.Format(health.DateLayout), totalMins, session)
	return start
}

func seedBreathingNight(t *testing.T, st *store.Store, session string, belong time.Time, events int) {
	t.Helper()
	seed(t, st, `INSERT INTO sleep_oxygen_nights
		(belong_time, valid_time, odi_refined, odi_score, odi_disp_code, version, event_count, session_id, observed_at)
		VALUES ($1, 18600, 77, 98, 1, 0, $2, $3, $1)`, belong, events, session)
}

func getBreathing(t *testing.T, handler http.Handler, keys auth.KeySet, target string) (*breathingAPIBody, *httptest.ResponseRecorder) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	signRequest(t, keys, "web", req, nil)
	recorder := serve(handler, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body breathingAPIBody
	decodeJSON(t, recorder, &body)
	return &body, recorder
}

func TestBreathingEmptyAndInvalidDate(t *testing.T) {
	keys := testKeys()
	handler, _ := breathingMux(t, keys)

	body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-06")
	if body.DayKey != "2026-12-06" || body.Events != nil || body.PerHour != nil ||
		body.Band != nil || body.Reason == nil || *body.Reason != "no_night" {
		t.Fatalf("empty body = %+v", body)
	}
	if len(body.Nights7) != 7 {
		t.Fatalf("nights7 = %d, want 7", len(body.Nights7))
	}
	for i, night := range body.Nights7 {
		want := formatDay(time.Date(2026, time.November, 30+i, 0, 0, 0, 0, health.IST))
		if night.DayKey != want || night.PerHour != nil {
			t.Fatalf("night %d = %+v, want %s null", i, night, want)
		}
	}

	for _, target := range []string{
		"/api/breathing?date=2026-13-01",
		"/api/breathing?date=nope",
		"/api/breathing?date=2026-12-06&date=2026-12-05",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		signRequest(t, keys, "web", req, nil)
		recorder := serve(handler, req)
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_date" {
			t.Fatalf("%s = %d %s", target, recorder.Code, recorder.Body.String())
		}
	}

	wrong := httptest.NewRequest(http.MethodPost, "/api/breathing", nil)
	signRequest(t, keys, "web", wrong, nil)
	recorder := serve(handler, wrong)
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("wrong method = %d allow=%q", recorder.Code, recorder.Header().Get("Allow"))
	}

	unsigned := serve(handler, httptest.NewRequest(http.MethodGet, "/api/breathing?date=2026-12-06", nil))
	if unsigned.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned status = %d", unsigned.Code)
	}
}

func TestBreathingPerHourThresholds(t *testing.T) {
	keys := testKeys()
	day, err := health.ParseDay("2026-12-06")
	if err != nil {
		t.Fatal(err)
	}
	two := 2.0
	cases := []struct {
		name        string
		events      int
		asleepMins  int
		wantPerHour *float64
		wantReason  string
	}{
		{"10 events over 300 min", 10, 300, &two, ""},
		{"119 asleep min", 10, 119, nil, "short_sleep"},
		{"120 min with 4 events", 4, 120, &two, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, st := breathingMux(t, keys)
			seedBreathingSession(t, st, "breathing-api")
			seedBreathingSleep(t, st, "breathing-api", day, tc.asleepMins)
			seedBreathingNight(t, st, "breathing-api", day, tc.events)
			body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-06")
			if body.Events == nil || *body.Events != tc.events {
				t.Fatalf("events = %v, want %d", body.Events, tc.events)
			}
			if tc.wantPerHour == nil {
				if body.PerHour != nil || body.Reason == nil || *body.Reason != tc.wantReason {
					t.Fatalf("perHour = %v reason = %v, want null %s", body.PerHour, body.Reason, tc.wantReason)
				}
				return
			}
			if body.PerHour == nil || *body.PerHour != *tc.wantPerHour || body.Reason != nil {
				t.Fatalf("perHour = %v reason = %v, want %v null", body.PerHour, body.Reason, *tc.wantPerHour)
			}
		})
	}
}

func TestBreathingDeletedTrimmedAndMultipleNights(t *testing.T) {
	keys := testKeys()
	day, err := health.ParseDay("2026-12-06")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("deleted sleep keeps events and drops perHour", func(t *testing.T) {
		handler, st := breathingMux(t, keys)
		seedBreathingSession(t, st, "breathing-api")
		start := seedBreathingSleep(t, st, "breathing-api", day, 300)
		id := health.SleepSessionID(health.SleepRow{DayKey: day, StartedAt: start}, false)
		seed(t, st, `INSERT INTO sleep_edits (id, deleted_at, updated_at) VALUES ($1, now(), now())`, id)
		seedBreathingNight(t, st, "breathing-api", day, 6)
		body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-06")
		if body.Events == nil || *body.Events != 6 || body.PerHour != nil ||
			body.Reason == nil || *body.Reason != "no_main_sleep" {
			t.Fatalf("deleted body = %+v", body)
		}
	})
	t.Run("trimmed sleep keeps events and drops perHour", func(t *testing.T) {
		handler, st := breathingMux(t, keys)
		seedBreathingSession(t, st, "breathing-api")
		start := seedBreathingSleep(t, st, "breathing-api", day, 300)
		id := health.SleepSessionID(health.SleepRow{DayKey: day, StartedAt: start}, false)
		seed(t, st, `INSERT INTO sleep_edits (id, edited_start, edited_end, updated_at)
			VALUES ($1, $2, $3, now())`, id, start.Add(10*time.Minute), start.Add(290*time.Minute))
		seedBreathingNight(t, st, "breathing-api", day, 6)
		body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-06")
		if body.Events == nil || *body.Events != 6 || body.PerHour != nil ||
			body.Reason == nil || *body.Reason != "trimmed" {
			t.Fatalf("trimmed body = %+v", body)
		}
	})
	t.Run("multiple nights null events and perHour", func(t *testing.T) {
		handler, st := breathingMux(t, keys)
		seedBreathingSession(t, st, "breathing-api")
		seedBreathingSleep(t, st, "breathing-api", day, 300)
		seedBreathingNight(t, st, "breathing-api", day, 4)
		seedBreathingNight(t, st, "breathing-api", day.Add(time.Hour), 7)
		body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-06")
		if body.Events != nil || body.PerHour != nil ||
			body.Reason == nil || *body.Reason != "multiple_nights" {
			t.Fatalf("multiple body = %+v", body)
		}
	})
	t.Run("no main sleep keeps events", func(t *testing.T) {
		handler, st := breathingMux(t, keys)
		seedBreathingSession(t, st, "breathing-api")
		seedBreathingNight(t, st, "breathing-api", day, 6)
		body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-06")
		if body.Events == nil || *body.Events != 6 || body.PerHour != nil ||
			body.Reason == nil || *body.Reason != "no_main_sleep" {
			t.Fatalf("no main sleep body = %+v", body)
		}
	})
}

func TestBreathingBandAndNights7(t *testing.T) {
	keys := testKeys()
	target, err := health.ParseDay("2026-12-20")
	if err != nil {
		t.Fatal(err)
	}
	handler, st := breathingMux(t, keys)
	seedBreathingSession(t, st, "breathing-band")
	for offset := 14; offset >= 1; offset-- {
		day := target.AddDate(0, 0, -offset)
		events := 10
		if offset >= 8 {
			events = 5
		}
		seedBreathingSleep(t, st, "breathing-band", day, 180)
		seedBreathingNight(t, st, "breathing-band", day, events)
	}
	seedBreathingSleep(t, st, "breathing-band", target, 300)
	seedBreathingNight(t, st, "breathing-band", target, 14)

	body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-20")
	if body.Events == nil || *body.Events != 14 || body.PerHour == nil || *body.PerHour != 2.8 ||
		body.Reason != nil {
		t.Fatalf("target body = %+v", body)
	}
	if body.Band == nil || body.Band.Low == nil || body.Band.High == nil ||
		*body.Band.Low != 1.7 || *body.Band.High != 3.3 {
		t.Fatalf("band = %+v, want 1.7..3.3", body.Band)
	}
	if len(body.Nights7) != 7 {
		t.Fatalf("nights7 = %d, want 7", len(body.Nights7))
	}
	for i, night := range body.Nights7 {
		day := target.AddDate(0, 0, i-6)
		wantPerHour := 3.3
		if i == 6 {
			wantPerHour = 2.8
		}
		if night.DayKey != day.Format(health.DateLayout) || night.PerHour == nil || *night.PerHour != wantPerHour {
			t.Fatalf("night %d = %+v, want %s %.1f", i, night, day.Format(health.DateLayout), wantPerHour)
		}
	}

	t.Run("fewer than seven nights gives no band", func(t *testing.T) {
		handler, st := breathingMux(t, keys)
		seedBreathingSession(t, st, "breathing-band-short")
		for offset := 6; offset >= 1; offset-- {
			day := target.AddDate(0, 0, -offset)
			seedBreathingSleep(t, st, "breathing-band-short", day, 180)
			seedBreathingNight(t, st, "breathing-band-short", day, 5)
		}
		seedBreathingSleep(t, st, "breathing-band-short", target, 300)
		seedBreathingNight(t, st, "breathing-band-short", target, 14)
		body, _ := getBreathing(t, handler, keys, "/api/breathing?date=2026-12-20")
		if body.Band != nil {
			t.Fatalf("band = %+v, want null with 6 prior values", body.Band)
		}
	})
}
