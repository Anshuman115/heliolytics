package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type weekSummaryDayBody struct {
	DayKey      string  `json:"dayKey"`
	Recorded    bool    `json:"recorded"`
	Steps       *int    `json:"steps"`
	GoalMet     *bool   `json:"goalMet"`
	ActiveMin   *int    `json:"activeMin"`
	Workouts    *int    `json:"workouts"`
	AsleepAfter *string `json:"asleepAfter"`
}

type weekSummaryLastWeekBody struct {
	Steps     *int `json:"steps"`
	StepDays  *int `json:"stepDays"`
	ActiveMin *int `json:"activeMin"`
	Workouts  *int `json:"workouts"`
}

type weekSummaryBody struct {
	WeekStart  string                   `json:"weekStart"`
	Days       []weekSummaryDayBody     `json:"days"`
	LastWeek   *weekSummaryLastWeekBody `json:"lastWeek"`
	BusiestDay *string                  `json:"busiestDay"`
}

func decodeWeekSummary(t *testing.T, recorder *httptest.ResponseRecorder, status int) weekSummaryBody {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("week summary status %d: %s", recorder.Code, recorder.Body.String())
	}
	var out weekSummaryBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode week summary %s: %v", recorder.Body.String(), err)
	}
	return out
}

func seedSyncSession(t *testing.T, s *stack, id string) {
	t.Helper()
	execute(t, s, fmt.Sprintf(`INSERT INTO sync_sessions
		(session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('%s', '%s', '2026-11-01T00:00:00Z', '2026-12-10T00:00:00Z', '{"chunked":[]}'::jsonb)`,
		id, syntheticMAC))
}

func TestWeekSummaryRouteContract(t *testing.T) {
	t.Run("populated", func(t *testing.T) {
		s := newStack(t)
		seedSyncSession(t, s, "ws-populated")
		execute(t, s, `INSERT INTO goals (steps, sleep_min, active_hours, workouts_per_week, active_kcal)
			VALUES (7000, 480, 1, 3, 500)`)
		execute(t, s, `INSERT INTO daily_metrics (day_key, steps) VALUES
			('2026-11-23', 1000), ('2026-11-24', 2000),
			('2026-11-30', 8120), ('2026-12-01', 6400), ('2026-12-02', 0)`)
		execute(t, s, `INSERT INTO activities
			(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id)
			VALUES
			('2026-11-23T06:00:00Z', 'workout', '2026-11-23T07:00:00Z', 1, 'Run', false, '2026-11-23T06:00:00Z', 'ws-populated'),
			('2026-11-30T06:00:00Z', 'workout', '2026-11-30T07:00:00Z', 1, 'Run', false, '2026-11-30T06:00:00Z', 'ws-populated'),
			('2026-11-30T09:00:00Z', 'auto', '2026-11-30T09:30:00Z', 1, 'Walk', false, '2026-11-30T09:00:00Z', 'ws-populated')`)
		execute(t, s, `INSERT INTO sleep_sessions
			(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
			 stages, stages_truncated, observed_at, session_id)
			VALUES
			('2026-11-30T17:35:00Z', '2026-12-01T01:35:00Z', '2026-12-01', false, 420, 60, 60, 300, 0, '[]'::jsonb, false, '2026-11-30T17:35:00Z', 'ws-populated'),
			('2026-12-01T08:30:00Z', '2026-12-01T09:30:00Z', '2026-12-01', true, 60, 0, 0, 60, 0, '[]'::jsonb, false, '2026-12-01T08:30:00Z', 'ws-populated'),
			('2026-12-01T18:10:00Z', '2026-12-02T02:10:00Z', '2026-12-02', false, 420, 60, 60, 300, 0, '[]'::jsonb, false, '2026-12-01T18:10:00Z', 'ws-populated')`)

		recorder := s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-11-30")
		body := decodeWeekSummary(t, recorder, http.StatusOK)
		if body.WeekStart != "2026-11-30" || len(body.Days) != 7 {
			t.Fatalf("header = %+v, want 7 days from 2026-11-30", body)
		}
		wantKeys := []string{"2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05", "2026-12-06"}
		for i, key := range wantKeys {
			if body.Days[i].DayKey != key {
				t.Fatalf("day %d key = %q, want %q", i, body.Days[i].DayKey, key)
			}
		}
		day0 := body.Days[0]
		if !day0.Recorded || day0.Steps == nil || *day0.Steps != 8120 ||
			day0.GoalMet == nil || !*day0.GoalMet || day0.ActiveMin == nil || *day0.ActiveMin != 0 ||
			day0.Workouts == nil || *day0.Workouts != 1 ||
			day0.AsleepAfter == nil || *day0.AsleepAfter != "23:05" {
			t.Fatalf("day 0 = %+v, want populated Monday", day0)
		}
		day1 := body.Days[1]
		if !day1.Recorded || day1.Steps == nil || *day1.Steps != 6400 ||
			day1.GoalMet == nil || *day1.GoalMet || day1.Workouts == nil || *day1.Workouts != 0 ||
			day1.AsleepAfter == nil || *day1.AsleepAfter != "23:40" {
			t.Fatalf("day 1 = %+v, want populated Tuesday", day1)
		}
		day2 := body.Days[2]
		if !day2.Recorded || day2.Steps == nil || *day2.Steps != 0 ||
			day2.GoalMet == nil || *day2.GoalMet || day2.AsleepAfter != nil {
			t.Fatalf("day 2 = %+v, want recorded zero steps and no night", day2)
		}
		for i := 3; i < 7; i++ {
			day := body.Days[i]
			if day.Recorded || day.Steps != nil || day.GoalMet != nil ||
				day.ActiveMin != nil || day.Workouts != nil || day.AsleepAfter != nil {
				t.Fatalf("unrecorded day %d = %+v", i, day)
			}
		}
		if body.LastWeek == nil || body.LastWeek.Steps == nil || *body.LastWeek.Steps != 3000 ||
			body.LastWeek.ActiveMin == nil || *body.LastWeek.ActiveMin != 0 ||
			body.LastWeek.Workouts == nil || *body.LastWeek.Workouts != 1 {
			t.Fatalf("lastWeek = %+v, want steps 3000, activeMin 0, workouts 1", body.LastWeek)
		}
		if body.BusiestDay == nil || *body.BusiestDay != "2026-11-30" {
			t.Fatalf("busiestDay = %v, want 2026-11-30", body.BusiestDay)
		}
	})

	t.Run("empty", func(t *testing.T) {
		s := newStack(t)
		recorder := s.get(t, appClient, "/api/week-summary", "weekStart=2026-11-30")
		body := decodeWeekSummary(t, recorder, http.StatusOK)
		if body.WeekStart != "2026-11-30" || len(body.Days) != 7 {
			t.Fatalf("header = %+v, want 7 days from 2026-11-30", body)
		}
		for i, day := range body.Days {
			if day.Recorded || day.Steps != nil || day.GoalMet != nil ||
				day.ActiveMin != nil || day.Workouts != nil || day.AsleepAfter != nil {
				t.Fatalf("empty day %d = %+v", i, day)
			}
		}
		if body.LastWeek != nil || body.BusiestDay != nil {
			t.Fatalf("empty week lastWeek=%+v busiestDay=%v, want both null", body.LastWeek, body.BusiestDay)
		}
	})

	t.Run("bad parameter", func(t *testing.T) {
		s := newStack(t)
		for _, query := range []string{
			"", "weekStart=bad", "weekStart=2026-11-31",
			"weekStart=2026-11-30&weekStart=2026-11-23", "weekStart=2026-12-01",
		} {
			recorder := s.get(t, appClient, "/api/week-summary", query)
			if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_date" {
				t.Fatalf("bad query %q = %d %s", query, recorder.Code, recorder.Body.String())
			}
		}
	})

	t.Run("wrong method", func(t *testing.T) {
		s := newStack(t)
		recorder := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/week-summary",
			"weekStart=2026-11-30", nil, ""))
		if recorder.Code != http.StatusMethodNotAllowed || errorCode(t, recorder) != "method_not_allowed" ||
			recorder.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("wrong method = %d Allow %q %s", recorder.Code, recorder.Header().Get("Allow"), recorder.Body.String())
		}
	})

	t.Run("no token", func(t *testing.T) {
		s := newStack(t)
		recorder := s.serve(mustNewRequest(t, http.MethodGet, "/api/week-summary?weekStart=2026-11-30"))
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d: %s", recorder.Code, recorder.Body.String())
		}
	})
}

func TestWeekSummaryYearEndOrderTieAndMissingSteps(t *testing.T) {
	t.Run("year end and tie picks earlier day", func(t *testing.T) {
		s := newStack(t)
		execute(t, s, `INSERT INTO daily_metrics (day_key, steps) VALUES
			('2026-12-28', 5000), ('2026-12-29', 9000), ('2026-12-30', 9000),
			('2026-12-31', NULL), ('2027-01-01', 0), ('2027-01-02', 100),
			('2027-01-03', 9000)`)
		recorder := s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-12-28")
		body := decodeWeekSummary(t, recorder, http.StatusOK)
		wantKeys := []string{"2026-12-28", "2026-12-29", "2026-12-30", "2026-12-31", "2027-01-01", "2027-01-02", "2027-01-03"}
		if len(body.Days) != len(wantKeys) {
			t.Fatalf("days = %d, want %d", len(body.Days), len(wantKeys))
		}
		for i, key := range wantKeys {
			if body.Days[i].DayKey != key {
				t.Fatalf("day %d = %q, want %q", i, body.Days[i].DayKey, key)
			}
		}
		if body.BusiestDay == nil || *body.BusiestDay != "2026-12-29" {
			t.Fatalf("busiestDay = %v, want 2026-12-29 (earliest tie)", body.BusiestDay)
		}
	})

	t.Run("all missing steps gives null busiest day", func(t *testing.T) {
		s := newStack(t)
		execute(t, s, `INSERT INTO daily_metrics (day_key, steps) VALUES
			('2026-12-28', NULL), ('2026-12-30', NULL)`)
		recorder := s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-12-28")
		body := decodeWeekSummary(t, recorder, http.StatusOK)
		if !body.Days[0].Recorded || body.Days[0].Steps != nil {
			t.Fatalf("recorded missing-steps day = %+v", body.Days[0])
		}
		if body.BusiestDay != nil {
			t.Fatalf("busiestDay = %v, want null", *body.BusiestDay)
		}
	})
}

func TestWeekSummaryCountsLastWeeksStepDays(t *testing.T) {
	// The days around last week, 2026-12-20 and 2026-12-28, are never counted.
	for name, tc := range map[string]struct {
		days      string
		wantSteps *int
		wantDays  int
	}{
		"full week": {`('2026-12-21', 1000), ('2026-12-22', 1000), ('2026-12-23', 1000), ('2026-12-24', 1000),
			('2026-12-25', 1000), ('2026-12-26', 1000), ('2026-12-27', 1000)`, new(7000), 7},
		"missing days and a day without steps": {`('2026-12-21', 1000), ('2026-12-23', NULL),
			('2026-12-27', 2000)`, new(3000), 2},
		"a zero-step day counts":  {`('2026-12-22', 0), ('2026-12-24', 4000)`, new(4000), 2},
		"only a zero-step day":    {`('2026-12-22', 0)`, new(0), 1},
		"recorded days, no steps": {`('2026-12-22', NULL), ('2026-12-24', NULL)`, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			execute(t, s, `INSERT INTO daily_metrics (day_key, steps) VALUES
				('2026-12-20', 9000), ('2026-12-28', 9000), `+tc.days)
			last := decodeWeekSummary(t, s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-12-28"), http.StatusOK).LastWeek
			if last == nil || last.StepDays == nil {
				t.Fatalf("lastWeek = %+v, want stepDays", last)
			}
			if *last.StepDays != tc.wantDays || optionalIntText(last.Steps) != optionalIntText(tc.wantSteps) {
				t.Fatalf("stepDays %d steps %s, want %d and %s", *last.StepDays, optionalIntText(last.Steps),
					tc.wantDays, optionalIntText(tc.wantSteps))
			}
		})
	}
}

func TestWeekSummaryZeroStepLastWeekNullAndTuesday(t *testing.T) {
	s := newStack(t)
	weekStart := time.Date(2026, 6, 1, 0, 0, 0, 0, istZone)
	minute := weekStart.Add(9 * time.Hour)
	s.uploadOK(t,
		sessionPart(t, "week-zero", minute, minute.Add(time.Minute)),
		catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(minute)}),
		map[string][]byte{"0x01": activityMinute(0, 0)})
	execute(t, s, `INSERT INTO goals (steps, sleep_min, active_hours, workouts_per_week, active_kcal)
		VALUES (5000, 480, 1, 3, 500)`)

	recorder := s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-06-01")
	body := decodeWeekSummary(t, recorder, http.StatusOK)
	day0 := body.Days[0]
	if !day0.Recorded || day0.Steps == nil || *day0.Steps != 0 ||
		day0.GoalMet == nil || *day0.GoalMet {
		t.Fatalf("zero-step day = %+v, want recorded true, steps 0, goalMet false", day0)
	}
	if body.LastWeek != nil {
		t.Fatalf("lastWeek = %+v, want null without prior-week data", body.LastWeek)
	}
	if body.BusiestDay == nil || *body.BusiestDay != "2026-06-01" {
		t.Fatalf("busiestDay = %v, want 2026-06-01", body.BusiestDay)
	}

	recorder = s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-06-02")
	if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_date" {
		t.Fatalf("Tuesday weekStart = %d %s, want 400 invalid_date", recorder.Code, recorder.Body.String())
	}
}

func TestWeekSummaryActiveMinutesIntensity(t *testing.T) {
	s := newStack(t)
	weekStart := time.Date(2026, 6, 1, 0, 0, 0, 0, istZone)
	start := weekStart.Add(9 * time.Hour)
	records := make([]byte, 0, 10*8)
	add := func(first, bpm, steps byte) {
		record := activityMinute(bpm, steps)
		record[0] = first
		records = append(records, record...)
	}
	add(0x00, 120, 0)   // vigorous from 0x01 HR
	add(0x00, 100, 0)   // moderate from 0x01 HR
	add(0x00, 99, 0)    // 0x01 light, overridden by 0x57 HR 120 below
	add(0x00, 99, 130)  // HR wins over steps: light
	add(0x00, 100, 99)  // HR wins over steps: moderate
	add(0x00, 0, 130)   // no HR, steps vigorous
	add(0x00, 0, 100)   // no HR, steps moderate
	add(0x00, 0, 99)    // no HR, steps light
	add(0x73, 120, 0)   // off-wrist, excluded
	add(0x00, 120, 130) // inside served sleep, excluded

	catalog := fmt.Appendf(nil, `{"chunked":[{"code":"0x01","roundStart":%q},{"code":"0x57","status":"ok"}]}`,
		istWallClock(start))
	res := s.uploadOK(t,
		sessionPart(t, "week-active", start, start.Add(10*time.Minute)),
		catalog,
		map[string][]byte{
			"0x01": records,
			"0x57": hrBlockPayload(start.Add(2*time.Minute), 1, 120),
		})
	if !res.Complete {
		t.Fatalf("upload incomplete: %+v", res)
	}

	execute(t, s, `INSERT INTO profile (singleton, max_hr) VALUES (true, 160)
		ON CONFLICT (singleton) DO UPDATE SET max_hr = 160`)
	execute(t, s, `INSERT INTO daily_resting_hr
		(sampled_at, bpm, session_id, observed_at) VALUES
		('2026-05-29T00:30:00Z', 50, 'week-active', '2026-05-29T00:30:00Z'),
		('2026-05-30T00:30:00Z', 60, 'week-active', '2026-05-30T00:30:00Z'),
		('2026-05-31T00:30:00Z', 70, 'week-active', '2026-05-31T00:30:00Z')`)
	sleepStart := start.Add(9 * time.Minute)
	execute(t, s, fmt.Sprintf(`INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		VALUES ('%s', '%s', '2026-06-01', false, 1, 0, 0, 1, 0, '[]'::jsonb, false, '%s', 'week-active')`,
		sleepStart.UTC().Format(time.RFC3339), sleepStart.Add(time.Minute).UTC().Format(time.RFC3339),
		sleepStart.UTC().Format(time.RFC3339)))

	recorder := s.get(t, dashboardClient, "/api/week-summary", "weekStart=2026-06-01")
	body := decodeWeekSummary(t, recorder, http.StatusOK)
	day := body.Days[0]
	if day.ActiveMin == nil || *day.ActiveMin != 6 {
		t.Fatalf("activeMin = %v, want 6: %+v", day.ActiveMin, body)
	}
}
