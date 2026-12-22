package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// TestTemperatureWearFromActivityOffWrist proves that a later 0x01-only
// correction changes wear and the served night temperature without a new 0x2E.
func TestTemperatureWearFromActivityOffWrist(t *testing.T) {
	s := newStack(t)
	day := time.Date(2026, 6, 24, 0, 0, 0, 0, istZone)
	sleepStart := day.Add(20 * time.Hour)
	sleepEnd := sleepStart.Add(4 * time.Hour)

	s.uploadOK(t,
		sessionPart(t, "wear-night", day, sleepStart.Add(time.Hour)),
		catalogPart(t,
			catalogEntry{Code: "0x01", RoundStart: istWallClock(sleepStart)},
			catalogEntry{Code: "0x2E", RoundStart: istWallClock(sleepStart)},
			catalogEntry{Code: "0x48", RoundStart: istWallClock(sleepStart)}),
		map[string][]byte{
			"0x01": activityMinutes(240, 0, 10),
			"0x2E": temperatureMinutes(240, 3300),
			"0x48": sleepRecord(t, day.AddDate(0, 0, 1), sleepStart, sleepEnd),
		})
	if got := s.queryText(t, `SELECT count(*)::text FROM temperature_samples WHERE on_wrist`); got != "240" {
		t.Fatalf("on-wrist rows after the initial upload = %s, want 240", got)
	}
	if got := nightTemp(t, s, day.AddDate(0, 0, 1)); got == nil || *got != 33 {
		t.Fatalf("skinTempNightC = %v, want 33", got)
	}

	correctionStart := sleepStart.Add(30 * time.Minute)
	s.uploadOK(t,
		sessionPart(t, "wear-correction", correctionStart, sleepEnd.Add(time.Hour)),
		catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(correctionStart)}),
		map[string][]byte{"0x01": activityMinutes(90, 3, 10)})
	if got := s.queryText(t, `SELECT count(*)::text FROM temperature_samples WHERE on_wrist`); got != "150" {
		t.Fatalf("on-wrist rows after the 0x01-only correction = %s, want 150", got)
	}
	if got := nightTemp(t, s, day.AddDate(0, 0, 1)); got == nil || *got != 33 {
		t.Fatalf("skinTempNightC after the correction = %v, want 33 from the 150 worn minutes", got)
	}

	replayed := replayIntoFreshDB(t, s)
	if got := replayed.queryText(t, `SELECT count(*)::text FROM temperature_samples WHERE on_wrist`); got != "150" {
		t.Fatalf("replayed on-wrist rows = %s, want 150", got)
	}
	if got := nightTemp(t, replayed, day.AddDate(0, 0, 1)); got == nil || *got != 33 {
		t.Fatalf("replayed skinTempNightC = %v, want 33", got)
	}
}

// activityMinutes builds n 0x01 minutes with the given first byte and BPM.
func activityMinutes(n int, first, bpm byte) []byte {
	out := make([]byte, 0, n*8)
	for range n {
		out = append(out, activityMinute(bpm, 10)...)
		out[len(out)-8] = first
	}
	return out
}

func temperatureMinutes(n int, hundredths int16) []byte {
	out := make([]byte, 0, n*8)
	for range n {
		out = append(out, temperatureMinute(hundredths)...)
	}
	return out
}

func nightTemp(t *testing.T, s *stack, day time.Time) *float64 {
	t.Helper()
	recorder := s.get(t, appClient, "/api/daily-metrics", "from="+day.Format("2006-01-02")+"&to="+day.Format("2006-01-02"))
	if recorder.Code != http.StatusOK {
		t.Fatalf("daily-metrics status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Days []struct {
			DayKey         string   `json:"dayKey"`
			SkinTempNightC *float64 `json:"skinTempNightC"`
		} `json:"days"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode daily-metrics: %v", err)
	}
	for _, row := range response.Days {
		if row.DayKey == day.Format("2006-01-02") {
			return row.SkinTempNightC
		}
	}
	t.Fatalf("daily-metrics has no row for %s: %s", day.Format("2006-01-02"), recorder.Body.String())
	return nil
}
