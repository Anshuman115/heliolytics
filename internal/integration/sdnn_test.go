package integration

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func decodeRouteBody(t *testing.T, recorder *httptest.ResponseRecorder, out any) {
	t.Helper()
	if recorder.Code != 200 {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), out); err != nil {
		t.Fatalf("decode body: %v (%s)", err, recorder.Body.String())
	}
}

func respRecord(at time.Time, tz, br byte) []byte {
	raw := make([]byte, 8)
	binary.LittleEndian.PutUint32(raw[0:], uint32(at.Unix()))
	raw[4], raw[5] = tz, br
	return raw
}

func sdnnRecord(at time.Time, tz byte, centi uint32) []byte {
	raw := make([]byte, 9)
	binary.LittleEndian.PutUint32(raw[0:], uint32(at.Unix()))
	raw[4] = tz
	binary.LittleEndian.PutUint32(raw[5:], centi)
	return raw
}

type sdnnRouteSummary struct {
	TodayMs       *float64 `json:"todayMs"`
	Avg7Ms        *float64 `json:"avg7Ms"`
	Avg30Ms       *float64 `json:"avg30Ms"`
	Days7         *int     `json:"days7"`
	Days30        *int     `json:"days30"`
	Min7Ms        *float64 `json:"min7Ms"`
	Max7Ms        *float64 `json:"max7Ms"`
	Min30Ms       *float64 `json:"min30Ms"`
	Max30Ms       *float64 `json:"max30Ms"`
	UsualLow7Ms   *float64 `json:"usualLow7Ms"`
	UsualHigh7Ms  *float64 `json:"usualHigh7Ms"`
	UsualLow30Ms  *float64 `json:"usualLow30Ms"`
	UsualHigh30Ms *float64 `json:"usualHigh30Ms"`
}

type sdnnDailyBody struct {
	Days []struct {
		DayKey   string            `json:"dayKey"`
		HrvRmssd *float64          `json:"hrvRmssd"`
		HrvSdnn  *sdnnRouteSummary `json:"hrvSdnn"`
	} `json:"days"`
}

func TestSDNNRangeFlaggedRowsAndSeries(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	payload := slices.Concat(
		sdnnRecord(at, 22, 3973),
		sdnnRecord(at.Add(time.Minute), 22, 99),
		sdnnRecord(at.Add(2*time.Minute), 0xec, 40001),
	)
	catalog := []byte(`{"chunked":[{"code":"0x4E","status":"ok","cursor":"2026-10-01T00:00:00Z"}]}`)
	res := s.uploadOK(t, sessionPart(t, "sdnn-range", at.Add(-time.Hour), at.Add(time.Hour)), catalog,
		map[string][]byte{"0x4E": payload})
	part := res.Types["0x4E"]
	if !res.Complete || part.Status != "accepted" || part.Rows != 1 || part.Flagged != 2 || part.DataThrough != nil {
		t.Fatalf("upload result = %+v", res)
	}

	cov := s.get(t, dashboardClient, "/api/metrics/coverage", "")
	var coverage struct {
		Types   map[string]*string `json:"types"`
		Cursors map[string]string  `json:"cursors"`
	}
	decodeRouteBody(t, cov, &coverage)
	if len(coverage.Types) != len(health.MeasuredTypes) || coverage.Cursors["0x4E"] != "2026-10-01T00:00:00Z" {
		t.Fatalf("coverage = %s", cov.Body.String())
	}
	if _, present := coverage.Types["0x4E"]; present {
		t.Fatal("0x4E must not be a measured coverage key")
	}

	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		want := fmt.Sprintf("%d:22:3973:false,%d:22:99:true,%d:-20:40001:true",
			at.Unix(), at.Add(time.Minute).Unix(), at.Add(2*time.Minute).Unix())
		got := target.queryText(t, `SELECT string_agg(extract(epoch FROM sampled_at)::bigint || ':' || tz_quarter_hours || ':' || sdnn_centi_ms || ':' || out_of_range, ',' ORDER BY sampled_at) FROM sdnn_samples`)
		if got != want {
			t.Fatalf("stored = %s, want %s", got, want)
		}
		series := target.get(t, dashboardClient, "/api/metrics/series", "metric=sdnn&from=2026-10-01&to=2026-10-01")
		var compact struct {
			Days []struct {
				Metric  string    `json:"metric"`
				DayKey  string    `json:"dayKey"`
				Offsets []int32   `json:"offsets"`
				Values  []float64 `json:"values"`
			} `json:"days"`
		}
		decodeRouteBody(t, series, &compact)
		found := false
		for _, day := range compact.Days {
			if day.Metric == "sdnn" {
				found = true
				if day.DayKey != "2026-10-01" || len(day.Values) != 1 || day.Values[0] != 39.73 || len(day.Offsets) != 1 || day.Offsets[0] != 0 {
					t.Fatalf("series = %+v", day)
				}
			}
		}
		if !found {
			t.Fatalf("sdnn series missing: %s", series.Body.String())
		}
		daily := target.get(t, dashboardClient, "/api/daily-metrics", "from=2026-10-01&to=2026-10-01")
		var days sdnnDailyBody
		decodeRouteBody(t, daily, &days)
		if len(days.Days) != 1 || days.Days[0].HrvRmssd != nil || days.Days[0].HrvSdnn == nil ||
			days.Days[0].HrvSdnn.TodayMs == nil || *days.Days[0].HrvSdnn.TodayMs != 39.73 {
			t.Fatalf("daily = %s", daily.Body.String())
		}
	}
}

func TestSDNNSeriesAndDailySummary(t *testing.T) {
	s := newStack(t)
	at1 := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
	at2 := at1.Add(time.Hour)
	catalog := []byte(`{"chunked":[{"code":"0x4E","status":"ok"}]}`)
	res := s.uploadOK(t, sessionPart(t, "sdnn-two", at1.Add(-time.Hour), at2.Add(time.Hour)), catalog,
		map[string][]byte{
			"0x4E": slices.Concat(sdnnRecord(at1, 22, 3000), sdnnRecord(at2, 22, 5000)),
		})
	if !res.Complete || res.Types["0x4E"].Rows != 2 {
		t.Fatalf("upload = %+v", res)
	}

	series := s.get(t, dashboardClient, "/api/metrics/series", "from=2026-10-01&to=2026-10-01")
	var compact struct {
		Days []struct {
			Metric  string    `json:"metric"`
			Offsets []int32   `json:"offsets"`
			Values  []float64 `json:"values"`
		} `json:"days"`
	}
	decodeRouteBody(t, series, &compact)
	metrics := map[string]struct {
		Offsets []int32
		Values  []float64
	}{}
	for _, day := range compact.Days {
		metrics[day.Metric] = struct {
			Offsets []int32
			Values  []float64
		}{day.Offsets, day.Values}
	}
	sdnn := metrics["sdnn"]
	if len(sdnn.Values) != 2 || sdnn.Values[0] != 30 || sdnn.Values[1] != 50 ||
		len(sdnn.Offsets) != 2 || sdnn.Offsets[0] != 0 || sdnn.Offsets[1] != 3600 {
		t.Fatalf("sdnn series = %+v", sdnn)
	}
	if _, present := metrics["hrv"]; present {
		t.Fatalf("SDNN changed the hrv series: %+v", metrics)
	}

	daily := s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-10-01&to=2026-10-01")
	var days sdnnDailyBody
	decodeRouteBody(t, daily, &days)
	if len(days.Days) != 1 {
		t.Fatalf("daily = %s", daily.Body.String())
	}
	row := days.Days[0]
	if row.HrvRmssd != nil || row.HrvSdnn == nil {
		t.Fatalf("daily row = %s", daily.Body.String())
	}
	sum := row.HrvSdnn
	if sum.TodayMs == nil || *sum.TodayMs != 50 || sum.Avg7Ms == nil || *sum.Avg7Ms != 40 ||
		sum.Min7Ms == nil || *sum.Min7Ms != 40 || sum.Max7Ms == nil || *sum.Max7Ms != 40 ||
		sum.Avg30Ms == nil || *sum.Avg30Ms != 40 || sum.Days7 == nil || *sum.Days7 != 1 ||
		sum.Days30 == nil || *sum.Days30 != 1 || sum.UsualLow7Ms != nil || sum.UsualLow30Ms != nil {
		t.Fatalf("sdnn summary = %+v", sum)
	}
}

func TestSDNNBandAndPageFragment(t *testing.T) {
	t.Run("5 of 7 days form a band", func(t *testing.T) {
		s := newStack(t)
		if _, err := s.sql.Exec(t.Context(), `INSERT INTO sync_sessions
			(session_id, device_mac, started_at, ended_at, catalog)
			VALUES ('sdnn-band', '02:00:00:00:00:01', '2026-11-01T00:00:00Z', '2026-12-01T00:00:00Z', '{"chunked":[]}'::jsonb)`); err != nil {
			t.Fatalf("seed session: %v", err)
		}
		if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics (day_key) VALUES ('2026-11-30')`); err != nil {
			t.Fatalf("seed daily row: %v", err)
		}
		target, err := health.ParseDay("2026-11-30")
		if err != nil {
			t.Fatal(err)
		}
		insert := func(offset, centi int) {
			when := target.AddDate(0, 0, -offset).Add(2 * time.Hour)
			if _, err := s.sql.Exec(t.Context(), `INSERT INTO sdnn_samples
				(sampled_at, tz_quarter_hours, sdnn_centi_ms, session_id, observed_at)
				VALUES ($1, 22, $2, 'sdnn-band', $1)`, when, centi); err != nil {
				t.Fatalf("seed sdnn: %v", err)
			}
		}
		for i := range 4 {
			insert(i, (i+1)*1000)
		}
		var body sdnnDailyBody
		decodeRouteBody(t, s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-11-30&to=2026-11-30"), &body)
		if body.Days[0].HrvSdnn == nil || body.Days[0].HrvSdnn.UsualLow7Ms != nil || *body.Days[0].HrvSdnn.Days7 != 4 {
			t.Fatalf("4 of 7 = %+v", body.Days[0].HrvSdnn)
		}
		insert(4, 5000)
		body = sdnnDailyBody{}
		decodeRouteBody(t, s.get(t, dashboardClient, "/api/daily-metrics", "from=2026-11-30&to=2026-11-30"), &body)
		if body.Days[0].HrvSdnn == nil || body.Days[0].HrvSdnn.UsualLow7Ms == nil || body.Days[0].HrvSdnn.UsualHigh7Ms == nil {
			t.Fatalf("5 of 7 = %+v", body.Days[0].HrvSdnn)
		}
	})

	t.Run("page ending mid-record rejects 0x4E", func(t *testing.T) {
		s := newStack(t)
		at := time.Date(2026, 9, 30, 20, 0, 0, 0, time.UTC)
		broken := append(sdnnRecord(at, 22, 3973), 0x01, 0x02, 0x03, 0x04, 0x05)
		valid := respRecord(at, 22, 15)
		catalog := []byte(`{"chunked":[
			{"code":"0x4E","status":"ok","cursor":"2026-10-01T00:00:00Z","roundSegments":[{"byteOffset":0},{"byteOffset":9}]},
			{"code":"0x38","status":"ok","cursor":"2026-10-01T00:00:00Z"}]}`)
		res := s.uploadOK(t, sessionPart(t, "sdnn-partial", at.Add(-time.Hour), at.Add(time.Hour)), catalog,
			map[string][]byte{"0x4E": broken, "0x38": valid})
		bad, good := res.Types["0x4E"], res.Types["0x38"]
		if res.Complete || bad.Status != "partial" || bad.Rows != 0 || bad.DataThrough != nil ||
			!slices.Contains(bad.Warnings, "type_rejected key=0x4E reason=invalid_framing offset=9") ||
			good.Status != "accepted" || good.Rows != 1 {
			t.Fatalf("upload = %+v", res)
		}
		for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
			if shared := target.rawHex(t, "sdnn-partial"); shared["0x4E"] != hex.EncodeToString(broken) || shared["0x38"] != hex.EncodeToString(valid) {
				t.Fatalf("raw = %v", shared)
			}
			if target.count(t, "sdnn_samples") != 0 || target.count(t, "resp_samples") != 1 ||
				target.count(t, "transfer_cursors") != 1 || target.countWhere(t, "transfer_cursors", "part_key = '0x38'") != 1 {
				t.Fatal("rejected type kept rows or cursor, or sibling was lost")
			}
		}
	})
}
