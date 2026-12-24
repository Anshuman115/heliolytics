package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/health"
)

type regularityUsualBody struct {
	Onset *string `json:"onset"`
	Wake  *string `json:"wake"`
}

type regularityNightBody struct {
	DayKey string  `json:"dayKey"`
	Onset  *string `json:"onset"`
	Wake   *string `json:"wake"`
	Score  *int    `json:"score"`
}

type regularitySeriesBody struct {
	DayKey string `json:"dayKey"`
	Score  *int   `json:"score"`
}

type regularityBody struct {
	DayKey     string                 `json:"dayKey"`
	Index      *int                   `json:"index"`
	NightsUsed int                    `json:"nightsUsed"`
	MinNights  int                    `json:"minNights"`
	Usual      *regularityUsualBody   `json:"usual"`
	Nights     []regularityNightBody  `json:"nights"`
	Series30   []regularitySeriesBody `json:"series30"`
}

func seedRegularitySession(t *testing.T, s *stack) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO sync_sessions
		(session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('reg-session', '02:00:00:00:00:01', '2026-11-01T00:00:00Z', '2026-12-01T00:00:00Z', '{"chunked":[]}'::jsonb)`); err != nil {
		t.Fatalf("seed regularity session: %v", err)
	}
}

func seedRegularitySleep(t *testing.T, s *stack, day time.Time, startHour, endHour int, nap bool) time.Time {
	t.Helper()
	start := day.Add(time.Duration(startHour) * time.Hour)
	end := day.Add(time.Duration(endHour) * time.Hour)
	total := int(end.Sub(start) / time.Minute)
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO sleep_sessions
		(started_at, ended_at, day_key, is_nap, total_mins, deep_mins, rem_mins, light_mins, wake_mins,
		 stages, stages_truncated, observed_at, session_id)
		VALUES ($1, $2, $3, $4, $5, 0, 0, $5, 0, '[]'::jsonb, false, $1, 'reg-session')`,
		start, end, day.Format(health.DateLayout), nap, total); err != nil {
		t.Fatalf("seed regularity sleep: %v", err)
	}
	return start
}

func seedRegularityWear(t *testing.T, s *stack, day time.Time) {
	t.Helper()
	times := make([]time.Time, health.MinutesPerDay)
	records := make([][]byte, health.MinutesPerDay)
	record := []byte{0x70, 0, 0, 0, 0, 0, 0, 0}
	for i := range times {
		times[i] = day.Add(time.Duration(i) * time.Minute)
		records[i] = record
	}
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO activity_minutes
		(sampled_at, raw_record, session_id, observed_at)
		SELECT unnest($1::timestamptz[]), unnest($2::bytea[]), 'reg-session', now()
		ON CONFLICT DO NOTHING`, times, records); err != nil {
		t.Fatalf("seed regularity wear: %v", err)
	}
}

func getRegularity(t *testing.T, s *stack, client auth.Client, query string) (*httptest.ResponseRecorder, regularityBody) {
	t.Helper()
	recorder := s.get(t, client, "/api/regularity", query)
	var body regularityBody
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode regularity: %v", err)
		}
	}
	return recorder, body
}

func seedRegularityDays(t *testing.T, s *stack, firstDay int, lastDay int) {
	t.Helper()
	for number := firstDay; number <= lastDay; number++ {
		day := time.Date(2026, time.November, number, 0, 0, 0, 0, istZone)
		seedRegularitySleep(t, s, day, 2, 6, false)
		seedRegularityWear(t, s, day)
	}
}

func TestRegularityRouteContract(t *testing.T) {
	t.Run("populated", func(t *testing.T) {
		s := newStack(t)
		seedRegularitySession(t, s)
		seedRegularityDays(t, s, 16, 20)

		response, body := getRegularity(t, s, dashboardClient, "date=2026-11-20")
		if response.Code != http.StatusOK {
			t.Fatalf("status %d: %s", response.Code, response.Body.String())
		}
		if body.DayKey != "2026-11-20" || body.Index == nil || *body.Index != 100 ||
			body.NightsUsed != 5 || body.MinNights != 5 {
			t.Fatalf("regularity = %+v", body)
		}
		if body.Usual == nil || body.Usual.Onset == nil || *body.Usual.Onset != "02:00" ||
			body.Usual.Wake == nil || *body.Usual.Wake != "06:00" {
			t.Fatalf("usual = %+v", body.Usual)
		}
		if len(body.Nights) != 7 || body.Nights[0].DayKey != "2026-11-14" ||
			body.Nights[0].Onset != nil || body.Nights[6].DayKey != "2026-11-20" {
			t.Fatalf("nights = %+v", body.Nights)
		}
		lastNight := body.Nights[6]
		if lastNight.Onset == nil || *lastNight.Onset != "02:00" || lastNight.Wake == nil ||
			*lastNight.Wake != "06:00" || lastNight.Score == nil || *lastNight.Score != 100 {
			t.Fatalf("last night = %+v", lastNight)
		}
		if len(body.Series30) != 30 || body.Series30[0].DayKey != "2026-10-22" ||
			body.Series30[29].DayKey != "2026-11-20" || body.Series30[29].Score == nil ||
			*body.Series30[29].Score != 100 {
			t.Fatalf("series30 = %+v", body.Series30)
		}
	})

	t.Run("empty", func(t *testing.T) {
		s := newStack(t)
		response, body := getRegularity(t, s, appClient, "date=2026-11-20")
		if response.Code != http.StatusOK {
			t.Fatalf("status %d: %s", response.Code, response.Body.String())
		}
		if body.DayKey != "2026-11-20" || body.Index != nil || body.NightsUsed != 0 ||
			body.MinNights != 5 || body.Usual != nil {
			t.Fatalf("empty regularity = %+v", body)
		}
		if len(body.Nights) != 7 || len(body.Series30) != 30 {
			t.Fatalf("empty strip lengths = %d/%d", len(body.Nights), len(body.Series30))
		}
		for _, night := range body.Nights {
			if night.Onset != nil || night.Wake != nil || night.Score != nil {
				t.Fatalf("empty night = %+v", night)
			}
		}
		for _, entry := range body.Series30 {
			if entry.Score != nil {
				t.Fatalf("empty series entry = %+v", entry)
			}
		}
	})

	t.Run("bad parameter", func(t *testing.T) {
		s := newStack(t)
		for _, query := range []string{"date=2026-13-01", "date=nope", "date=2026-11-20&date=2026-11-19"} {
			recorder := s.get(t, dashboardClient, "/api/regularity", query)
			if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_date" {
				t.Fatalf("%q = %d %s", query, recorder.Code, recorder.Body.String())
			}
		}
	})

	t.Run("wrong method and no token", func(t *testing.T) {
		s := newStack(t)
		recorder := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/regularity", "", nil, ""))
		if recorder.Code != http.StatusMethodNotAllowed || errorCode(t, recorder) != "method_not_allowed" ||
			recorder.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("wrong method = %d allow=%q body=%s", recorder.Code,
				recorder.Header().Get("Allow"), recorder.Body.String())
		}
		anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/regularity?date=2026-11-20"))
		if anonymous.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d", anonymous.Code)
		}
	})
}

func TestRegularityIndexNeedsFiveMainSleepsAndDropsOnDelete(t *testing.T) {
	s := newStack(t)
	seedRegularitySession(t, s)
	seedRegularityDays(t, s, 16, 19)
	seedRegularitySleep(t, s, time.Date(2026, time.November, 15, 0, 0, 0, 0, istZone), 13, 14, true)
	seedRegularityWear(t, s, time.Date(2026, time.November, 20, 0, 0, 0, 0, istZone))

	_, before := getRegularity(t, s, dashboardClient, "date=2026-11-20")
	if before.Index != nil || before.NightsUsed != 4 {
		t.Fatalf("four nights = index %v nightsUsed %d, want nil/4",
			before.Index, before.NightsUsed)
	}
	if before.Nights[0].DayKey != "2026-11-14" || before.Nights[1].DayKey != "2026-11-15" ||
		before.Nights[1].Onset != nil {
		t.Fatalf("nap entered nights: %+v", before.Nights)
	}

	fifthDay := time.Date(2026, time.November, 20, 0, 0, 0, 0, istZone)
	fifthStart := seedRegularitySleep(t, s, fifthDay, 2, 6, false)

	_, fifth := getRegularity(t, s, dashboardClient, "date=2026-11-20")
	if fifth.Index == nil || fifth.NightsUsed != 5 {
		t.Fatalf("five nights = index %v nightsUsed %d, want an index with 5",
			fifth.Index, fifth.NightsUsed)
	}

	id := health.SleepSessionID(health.SleepRow{DayKey: fifthDay, StartedAt: fifthStart}, false)
	deleted := deleteSleep(t, s, appClient, id)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", deleted.Code, deleted.Body.String())
	}

	_, after := getRegularity(t, s, dashboardClient, "date=2026-11-20")
	if after.Index != nil || after.NightsUsed != 4 {
		t.Fatalf("after delete = index %v nightsUsed %d, want nil/4",
			after.Index, after.NightsUsed)
	}
}
