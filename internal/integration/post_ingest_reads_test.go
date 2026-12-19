package integration

import (
	"encoding/binary"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type spo2Record struct {
	at   time.Time
	pct  byte
	auto bool
}

// spo2Blob frames one round: the 0x02 round header then one 65-byte record per
// sample, epoch at +0 and the percentage in the low seven bits at +4.
func spo2Blob(samples []spo2Record) []byte {
	out := make([]byte, 0, 1+len(samples)*65)
	out = append(out, 0x02)
	for _, sample := range samples {
		record := make([]byte, 65)
		binary.LittleEndian.PutUint32(record, uint32(sample.at.Unix()))
		record[4] = sample.pct
		if sample.auto {
			record[4] |= 0x80
		}
		out = append(out, record...)
	}
	return out
}

type postIngestDay struct {
	DayKey      string   `json:"dayKey"`
	Steps       *int     `json:"steps"`
	RestingHr   *float64 `json:"restingHr"`
	Spo2Avg     *float64 `json:"spo2Avg"`
	Spo2Min     *int     `json:"spo2Min"`
	Spo2Samples int      `json:"spo2Samples"`
}

// TestPostIngestTodayReadsShowTheNewDay reads every route the Today screen
// draws straight after a 200 ingest and expects the day it just uploaded.
func TestPostIngestTodayReadsShowTheNewDay(t *testing.T) {
	s := newStack(t)

	minute := time.Date(2026, time.December, 19, 9, 0, 0, 0, istZone)
	day := minute.Format("2006-01-02")

	var empty struct {
		Days []postIngestDay `json:"days"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/daily-metrics", "from="+day+"&to="+day), &empty)
	if len(empty.Days) != 0 {
		t.Fatalf("days before the ingest = %d, want none", len(empty.Days))
	}

	spo2 := []spo2Record{
		{at: minute.Add(time.Minute), pct: 99, auto: true},
		{at: minute.Add(2 * time.Minute), pct: 95, auto: true},
		{at: minute.Add(3 * time.Minute), pct: 97, auto: true},
	}
	session := sessionPart(t, "post-ingest-2026-12-19",
		minute.Add(-5*time.Minute), minute.Add(10*time.Minute))
	result := s.uploadOK(t, session,
		catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(minute)}),
		map[string][]byte{
			"0x01": activityMinute(70, 42),
			"0x25": spo2Blob(spo2),
		})
	// One 0x01 minute carries a step sample and a heart-rate sample.
	if rows := result.Types["0x01"].Rows; rows != 2 {
		t.Fatalf("0x01 rows = %d, want 2", rows)
	}
	if rows := result.Types["0x25"].Rows; rows != 3 {
		t.Fatalf("0x25 rows = %d, want 3", rows)
	}

	var daily struct {
		Days []postIngestDay `json:"days"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/daily-metrics", "from="+day+"&to="+day), &daily)
	if len(daily.Days) != 1 {
		t.Fatalf("days after the ingest = %d, want 1: %s", len(daily.Days),
			s.get(t, webKid, "/api/daily-metrics", "from="+day+"&to="+day).Body.String())
	}
	got := daily.Days[0]
	if got.DayKey != day {
		t.Fatalf("dayKey = %q, want %q", got.DayKey, day)
	}
	if got.Steps == nil || *got.Steps != 42 {
		t.Fatalf("steps = %v, want 42", got.Steps)
	}
	if got.Spo2Avg == nil || *got.Spo2Avg != 97 {
		t.Fatalf("spo2Avg = %v, want 97", got.Spo2Avg)
	}
	if got.Spo2Min == nil || *got.Spo2Min != 95 {
		t.Fatalf("spo2Min = %v, want 95", got.Spo2Min)
	}
	if got.Spo2Samples != 3 {
		t.Fatalf("spo2Samples = %d, want 3", got.Spo2Samples)
	}
	if got.RestingHr != nil {
		t.Fatalf("restingHr = %v, want null without a sleep session", *got.RestingHr)
	}

	var series struct {
		Days []struct {
			Metric    string    `json:"metric"`
			DayKey    string    `json:"dayKey"`
			StartTime time.Time `json:"startTime"`
			Offsets   []int32   `json:"offsets"`
			Values    []float64 `json:"values"`
		} `json:"days"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/metrics/series", "from="+day+"&to="+day), &series)
	packets := 0
	for _, packet := range series.Days {
		if packet.DayKey != day {
			continue
		}
		packets++
		if packet.Metric != "spo2" {
			t.Fatalf("series metric = %q, want only the ingested spo2", packet.Metric)
		}
		if want := []float64{99, 95, 97}; !slices.Equal(packet.Values, want) {
			t.Fatalf("series values = %v, want %v", packet.Values, want)
		}
		if !packet.StartTime.Equal(minute.Add(time.Minute)) {
			t.Fatalf("series start = %s, want %s", packet.StartTime, minute.Add(time.Minute))
		}
	}
	if packets != 1 {
		t.Fatalf("series packets for %s = %d, want 1", day, packets)
	}

	var normal struct {
		DayKey   string `json:"dayKey"`
		Baseline struct {
			Nights int `json:"nights"`
			Of     int `json:"of"`
		} `json:"baseline"`
		Signals []struct {
			ID string `json:"id"`
		} `json:"signals"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/your-normal", "date="+day), &normal)
	// A day with no night carries no signal value, so the band list may be
	// empty; the reply must still name the day that was just ingested.
	if normal.DayKey != day {
		t.Fatalf("your-normal dayKey = %q, want %q", normal.DayKey, day)
	}
	if normal.Baseline.Of != health.BandMinNights || normal.Baseline.Nights != 0 {
		t.Fatalf("baseline = %+v, want 0 of %d", normal.Baseline, health.BandMinNights)
	}
	for _, signal := range normal.Signals {
		switch signal.ID {
		case "hrv", "rhr", "breath", "temp":
		default:
			t.Fatalf("unexpected signal id %q", signal.ID)
		}
	}

	weekday := int(minute.Weekday())
	weekStart := minute.AddDate(0, 0, -((weekday + 6) % 7)).Format("2006-01-02")
	var week struct {
		WeekStart string `json:"weekStart"`
		Days      []struct {
			DayKey   string `json:"dayKey"`
			Recorded bool   `json:"recorded"`
			Steps    *int   `json:"steps"`
		} `json:"days"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/week-summary", "weekStart="+weekStart), &week)
	if week.WeekStart != weekStart {
		t.Fatalf("weekStart = %q, want %q", week.WeekStart, weekStart)
	}
	seen := false
	for _, entry := range week.Days {
		if entry.DayKey != day {
			continue
		}
		seen = true
		if !entry.Recorded {
			t.Fatalf("week day %s is not recorded after the ingest", day)
		}
		if entry.Steps == nil || *entry.Steps != 42 {
			t.Fatalf("week day %s steps = %v, want 42", day, entry.Steps)
		}
	}
	if !seen {
		t.Fatalf("week %s has no entry for %s", weekStart, day)
	}

	var vitals struct {
		DayKey string `json:"dayKey"`
	}
	decodeRouteBody(t, s.get(t, webKid, "/api/nights/"+day+"/vitals", ""), &vitals)
	if vitals.DayKey != day {
		t.Fatalf("vitals dayKey = %q, want %q", vitals.DayKey, day)
	}
}
