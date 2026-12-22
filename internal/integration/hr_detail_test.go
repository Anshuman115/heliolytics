package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"
)

type hrDetailBody struct {
	Days []struct {
		DayKey string    `json:"dayKey"`
		Values []float64 `json:"values"`
	} `json:"days"`
	Latest *struct {
		BPM       int    `json:"bpm"`
		SampledAt string `json:"sampledAt"`
		Source    string `json:"source"`
	} `json:"latest"`
	MinuteSummary *struct {
		AvgBPM     int `json:"avgBpm"`
		MinBPM     int `json:"minBpm"`
		MaxBPM     int `json:"maxBpm"`
		PointCount int `json:"pointCount"`
	} `json:"minuteSummary"`
	SecondBySecond *struct {
		From   string `json:"from"`
		To     string `json:"to"`
		MaxBPM *int   `json:"maxBpm"`
		MinBPM *int   `json:"minBpm"`
		Points []struct {
			BPM       int    `json:"bpm"`
			SampledAt string `json:"sampledAt"`
			Source    string `json:"source"`
		} `json:"points"`
	} `json:"secondBySecond"`
	SpotReadings []struct {
		Kind      string  `json:"kind"`
		SampledAt string  `json:"sampledAt"`
		Value     float64 `json:"value"`
		Source    string  `json:"source"`
		Unit      string  `json:"unit"`
	} `json:"spotReadings"`
}

func decodeHRDetail(t *testing.T, response *http.Response) hrDetailBody {
	t.Helper()
	defer response.Body.Close()
	var body hrDetailBody
	raw, err := readAll(response)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return body
}

// TestHRDetailDayFields uploads continuous, minute and spot heart rate plus a
// stress spot, then checks the single-day response and its replay.
func TestHRDetailDayFields(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 6, 20, 4, 0, 0, 0, time.UTC) // 09:30 IST on 2026-06-20
	minute := start.Truncate(time.Minute)
	cursor := start.Add(time.Hour).Format(time.RFC3339)
	cat := []byte(fmt.Sprintf(`{"chunked":[
		{"code":"0x01","roundStart":%q},
		{"code":"0x02","status":"ok","cursor":%q},
		{"code":"0x4C","status":"ok","cursor":%q},
		{"code":"0x55","status":"ok"},
		{"code":"0x57","status":"ok"},
		{"code":"0x12","status":"ok","cursor":%q},
		{"code":"0x13","roundStart":%q}
	]}`, istWallClock(minute), cursor, cursor, cursor, istWallClock(minute)))
	blobs := map[string][]byte{
		"0x01": slices.Concat(activityMinute(60, 0), activityMinute(61, 0)),
		// 0x02 is a spot; it also shares a second with 0x57 to prove separation.
		"0x02": slices.Concat(hrFlatRecord(start, 0x16, 72)),
		"0x4C": slices.Concat(hrFlatRecord(start.Add(2*time.Second), 91)),
		"0x55": slices.Concat(hrFlatRecord(start, 76), hrFlatRecord(start.Add(2*time.Second), 78)),
		"0x57": slices.Concat(hrBlockPayload(start, 3, 100, 101, 102)),
		"0x12": stressSpot(start.Add(3*time.Second), 0),
		"0x13": {40, 0},
	}
	s.uploadOK(t, sessionPart(t, "hr-detail", start, start.Add(time.Hour)), cat, blobs)

	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		response := db.get(t, dashboardClient, "/api/metrics/hr", "from=2026-06-20&to=2026-06-20")
		if response.Code != http.StatusOK {
			t.Fatalf("hr status = %d: %s", response.Code, response.Body.String())
		}
		body := decodeHRDetail(t, response.Result())
		if len(body.Days) != 1 || body.Days[0].DayKey != "2026-06-20" || !slices.Equal(body.Days[0].Values, []float64{60, 61}) {
			t.Fatalf("days = %+v, want one 2026-06-20 packet [60 61]", body.Days)
		}
		if body.Latest == nil || body.Latest.BPM != 102 || body.Latest.Source != "0x57" || body.Latest.SampledAt != "2026-06-20T04:00:02Z" {
			t.Fatalf("latest = %+v, want 102 from 0x57 at 04:00:02Z", body.Latest)
		}
		// One source per minute: 0x57 (100) beats 0x01 (60) in the first minute.
		if body.MinuteSummary == nil || body.MinuteSummary.PointCount != 2 ||
			body.MinuteSummary.MinBPM != 61 || body.MinuteSummary.MaxBPM != 101 ||
			body.MinuteSummary.AvgBPM != 81 {
			t.Fatalf("minuteSummary = %+v", body.MinuteSummary)
		}
		if body.SecondBySecond != nil {
			t.Fatalf("secondBySecond served without detail bounds: %+v", body.SecondBySecond)
		}
		if body.SpotReadings == nil || len(body.SpotReadings) != 2 {
			t.Fatalf("spotReadings = %v, want the 0x02 and 0x12 spots", body.SpotReadings)
		}
		spots := body.SpotReadings
		if spots[0].Kind != "heartRate" || spots[0].Value != 72 || spots[0].Source != "0x02" || spots[0].Unit != "bpm" {
			t.Fatalf("heart rate spot = %+v", spots[0])
		}
		if spots[1].Kind != "stress" || spots[1].Value != 0 || spots[1].Source != "0x12" {
			t.Fatalf("stress spot = %+v, want zero stress kept", spots[1])
		}

		// Zero stress stays out of the 0x13 average.
		daily := db.get(t, dashboardClient, "/api/daily-metrics", "from=2026-06-20&to=2026-06-20")
		var dayBody struct {
			Days []struct {
				StressAvg *float64 `json:"stressAvg"`
			} `json:"days"`
		}
		if err := json.Unmarshal(daily.Body.Bytes(), &dayBody); err != nil {
			t.Fatal(err)
		}
		if len(dayBody.Days) != 1 || dayBody.Days[0].StressAvg == nil || *dayBody.Days[0].StressAvg != 20 {
			t.Fatalf("daily stress = %s, want 20 from 0x13 only", daily.Body)
		}
	}
}

// TestHRDetailWindow checks the detail window bounds, per-second selection,
// same-second separation and the empty window shape.
func TestHRDetailWindow(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 6, 20, 4, 0, 0, 0, time.UTC)
	windowStart := start.Add(time.Minute)
	cursor := start.Add(time.Hour).Format(time.RFC3339)
	cat := []byte(fmt.Sprintf(`{"chunked":[
		{"code":"0x02","status":"ok","cursor":%q},
		{"code":"0x4C","status":"ok","cursor":%q},
		{"code":"0x55","status":"ok"},
		{"code":"0x57","status":"ok"}
	]}`, cursor, cursor))
	blobs := map[string][]byte{
		"0x02": slices.Concat(hrFlatRecord(windowStart.Add(5*time.Second), 0x16, 72)),
		"0x4C": slices.Concat(hrFlatRecord(windowStart.Add(time.Second), 91)),
		"0x55": slices.Concat(hrFlatRecord(windowStart.Add(time.Second), 78), hrFlatRecord(windowStart.Add(2*time.Second), 80)),
		"0x57": slices.Concat(hrBlockPayload(windowStart, 1, 100)),
	}
	s.uploadOK(t, sessionPart(t, "hr-window", start, start.Add(time.Hour)), cat, blobs)

	from := windowStart.Format(time.RFC3339)
	to := windowStart.Add(10 * time.Minute).Format(time.RFC3339)
	query := "from=2026-06-20&to=2026-06-20&detailFrom=" + from + "&detailTo=" + to
	response := s.get(t, dashboardClient, "/api/metrics/hr", query)
	if response.Code != http.StatusOK {
		t.Fatalf("600 s window status = %d: %s", response.Code, response.Body.String())
	}
	body := decodeHRDetail(t, response.Result())
	window := body.SecondBySecond
	if window == nil || window.From != from || window.To != to {
		t.Fatalf("secondBySecond = %+v, want bounds %s..%s", window, from, to)
	}
	if window.MaxBPM == nil || window.MinBPM == nil || *window.MaxBPM != 100 || *window.MinBPM != 80 {
		t.Fatalf("window extrema = %v, %v; want 100, 80", window.MaxBPM, window.MinBPM)
	}
	want := []struct {
		second string
		bpm    int
		source string
	}{
		{"2026-06-20T04:01:00Z", 100, "0x57"},
		{"2026-06-20T04:01:01Z", 91, "0x4C"},
		{"2026-06-20T04:01:02Z", 80, "0x55"},
	}
	if len(window.Points) != len(want) {
		t.Fatalf("points = %+v, want %d", window.Points, len(want))
	}
	for i, w := range want {
		p := window.Points[i]
		if p.SampledAt != w.second || p.BPM != w.bpm || p.Source != w.source {
			t.Fatalf("point %d = %+v, want %+v", i, p, w)
		}
	}
	if body.SpotReadings == nil || len(body.SpotReadings) != 1 || body.SpotReadings[0].Kind != "heartRate" {
		t.Fatalf("same-second spot missing: %v", body.SpotReadings)
	}

	// An empty requested window inside the day returns [] and null extrema.
	emptyFrom := windowStart.Add(20 * time.Minute)
	emptyQuery := "from=2026-06-20&to=2026-06-20&detailFrom=" + emptyFrom.Format(time.RFC3339) +
		"&detailTo=" + emptyFrom.Add(time.Minute).Format(time.RFC3339)
	empty := decodeHRDetail(t, s.get(t, dashboardClient, "/api/metrics/hr", emptyQuery).Result())
	if empty.SecondBySecond == nil || empty.SecondBySecond.Points == nil || len(empty.SecondBySecond.Points) != 0 ||
		empty.SecondBySecond.MaxBPM != nil || empty.SecondBySecond.MinBPM != nil {
		t.Fatalf("empty window = %+v, want points [] and null extrema", empty.SecondBySecond)
	}
}

func TestHRDetailWindowRejections(t *testing.T) {
	s := newStack(t)
	midnight := "2026-06-20T00:00:00Z"
	cases := []struct {
		name  string
		query string
		code  string
	}{
		{"unpaired from", "from=2026-06-20&to=2026-06-20&detailFrom=" + midnight, "invalid_date"},
		{"unpaired to", "from=2026-06-20&to=2026-06-20&detailTo=" + midnight, "invalid_date"},
		{"bad timestamp", "from=2026-06-20&to=2026-06-20&detailFrom=nope&detailTo=" + midnight, "invalid_date"},
		{"multi-day range", "from=2026-06-19&to=2026-06-20&detailFrom=" + midnight + "&detailTo=2026-06-20T00:10:00Z", "invalid_range"},
		{"reversed", "from=2026-06-20&to=2026-06-20&detailFrom=2026-06-20T00:10:00Z&detailTo=" + midnight, "invalid_range"},
		{"601 seconds", "from=2026-06-20&to=2026-06-20&detailFrom=" + midnight + "&detailTo=2026-06-20T00:10:01Z", "range_too_large"},
		{"before the day", "from=2026-06-20&to=2026-06-20&detailFrom=2026-06-19T18:00:00Z&detailTo=2026-06-19T18:05:00Z", "invalid_range"},
		{"after the day", "from=2026-06-20&to=2026-06-20&detailFrom=2026-06-20T23:55:00Z&detailTo=2026-06-21T00:05:00Z", "invalid_range"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := s.get(t, dashboardClient, "/api/metrics/hr", tc.query)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", response.Code, response.Body.String())
			}
			var envelope struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.Error.Code != tc.code {
				t.Fatalf("code = %q, want %q", envelope.Error.Code, tc.code)
			}
		})
	}

	// The exclusive next midnight (18:30Z) is allowed as the window end.
	end := "2026-06-20T18:30:00Z"
	response := s.get(t, dashboardClient, "/api/metrics/hr",
		"from=2026-06-20&to=2026-06-20&detailFrom=2026-06-20T18:25:00Z&detailTo="+end)
	if response.Code != http.StatusOK {
		t.Fatalf("window ending at next midnight status = %d: %s", response.Code, response.Body.String())
	}
}

// TestHRDetailSearchedButEmpty keeps the null-versus-empty contract: spots are
// an empty list when searched and absent, and day fields are null with no data.
func TestHRDetailSearchedButEmpty(t *testing.T) {
	s := newStack(t)
	response := s.get(t, dashboardClient, "/api/metrics/hr", "from=2026-06-20&to=2026-06-20")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	body := decodeHRDetail(t, response.Result())
	if body.Days == nil || len(body.Days) != 0 {
		t.Fatalf("days = %v, want []", body.Days)
	}
	if body.Latest != nil || body.MinuteSummary != nil || body.SecondBySecond != nil {
		t.Fatalf("day fields = %+v %+v %+v, want null", body.Latest, body.MinuteSummary, body.SecondBySecond)
	}
	if body.SpotReadings == nil || len(body.SpotReadings) != 0 {
		t.Fatalf("spotReadings = %v, want []", body.SpotReadings)
	}

	multi := s.get(t, dashboardClient, "/api/metrics/hr", "from=2026-06-19&to=2026-06-20")
	multiBody := decodeHRDetail(t, multi.Result())
	if multiBody.Latest != nil || multiBody.MinuteSummary != nil || multiBody.SpotReadings != nil || multiBody.SecondBySecond != nil {
		t.Fatalf("multi-day body = %+v, want only days", multiBody)
	}
}
