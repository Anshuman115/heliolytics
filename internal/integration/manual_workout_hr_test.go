package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestManualWorkoutServesStrapHeartRate(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"birthDate":"1996-01-01","sex":"male","maxHr":200}`, http.StatusNoContent)
	seedActivityDetailSession(t, s)
	add := func(start time.Time) activityRowJSON {
		t.Helper()
		rec := postActivity(t, s, appClient, map[string]any{
			"dayKey": "2026-12-06", "start": start.Format(time.RFC3339),
			"end": start.Add(30 * time.Minute).Format(time.RFC3339), "sportId": "badminton",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("manual create status %d: %s", rec.Code, rec.Body.String())
		}
		var row activityRowJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &row); err != nil {
			t.Fatalf("decode manual row: %v", err)
		}
		return row
	}
	day := health.Day(2026, time.December, 6)
	first, second := day.Add(8*time.Hour), day.Add(10*time.Hour)
	// 30 minutes at 120, then 15 at 130 and 16 at 150: one reading a minute, ends included.
	for i := range 31 {
		seedMinuteHR(t, s, "detail-session", "0x01", first.Add(time.Duration(i)*time.Minute), 120)
		bpm := 130
		if i >= 15 {
			bpm = 150
		}
		seedMinuteHR(t, s, "detail-session", "0x01", second.Add(time.Duration(i)*time.Minute), bpm)
	}
	seedMinuteHR(t, s, "detail-session", "0x01", second.Add(-time.Minute), 190)
	seedMinuteHR(t, s, "detail-session", "0x01", second.Add(31*time.Minute), 190)
	seedMinuteHR(t, s, "detail-session", "0x57", second.Add(5*time.Minute), 200)

	prior, created := add(first), add(second)
	// Adding a workout rolls the day up again, so the resting heart rate comes last.
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics (day_key, resting_hr, updated_at)
		VALUES ('2026-12-06', 55, now())
		ON CONFLICT (day_key) DO UPDATE SET resting_hr = 55`); err != nil {
		t.Fatalf("seed resting hr: %v", err)
	}
	if created.AvgHr == nil || *created.AvgHr != 140 || *created.MaxHr != 150 || *created.MinHr != 130 || !created.HasDetail {
		t.Fatalf("created row = %+v, want 140 average, 130 to 150", created)
	}
	listed, ok := activityByID(t, activityList(t, s, dashboardClient, "2026-12-06"), created.ID)
	if !ok || listed.TrainingLoad == nil || *listed.TrainingLoad <= 0 {
		t.Fatalf("listed = %+v, want a training load", listed)
	}
	listed.TrainingLoad, listed.LoadVsUsual = nil, nil // only the list adds these
	if !reflect.DeepEqual(listed, created) {
		t.Fatalf("listed = %+v, want the created row %+v", listed, created)
	}

	body, raw := decodeActivityDetail(t, s, created.ID)
	if body.AvgHr == nil || *body.AvgHr != 140 || !body.HasDetail || body.Calories != nil {
		t.Fatalf("detail = %+v", body)
	}
	// Zones start at 100, 120, 140, 160 and 180: a reading lasts its whole minute.
	want := `[{"zone":0,"sec":0},{"zone":1,"sec":0},{"zone":2,"sec":900},{"zone":3,"sec":901},{"zone":4,"sec":0},{"zone":5,"sec":0}]`
	if string(raw["zones"]) != want {
		t.Fatalf("zones = %s, want %s", raw["zones"], want)
	}
	if body.TrainingLoad == nil || *body.TrainingLoad <= 0 || body.LoadUsual == nil || *body.LoadUsual >= *body.TrainingLoad {
		t.Fatalf("load = %v usual = %v, want a load above the easier earlier workout", body.TrainingLoad, body.LoadUsual)
	}
	if body.CompareToLast == nil || body.CompareToLast.ID != prior.ID ||
		body.CompareToLast.AvgHrDelta == nil || *body.CompareToLast.AvgHrDelta != 20 {
		t.Fatalf("compare = %+v, want 20 bpm above %s", body.CompareToLast, prior.ID)
	}

	rec := patchActivity(t, s, appClient, created.ID, fmt.Sprintf(`{"start":%q,"end":%q}`,
		second.Add(20*time.Minute).Format(time.RFC3339), second.Add(30*time.Minute).Format(time.RFC3339)))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
	}
	if trimmed, _ := decodeActivityDetail(t, s, created.ID); trimmed.AvgHr == nil || *trimmed.AvgHr != 150 {
		t.Fatalf("trimmed detail = %+v, want 150 average", trimmed)
	}
}
