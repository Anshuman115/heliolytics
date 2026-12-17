package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type sdnnSummaryBody struct {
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

type dailySDNNBody struct {
	Days []struct {
		DayKey   string           `json:"dayKey"`
		HrvRmssd *float64         `json:"hrvRmssd"`
		HrvSdnn  *sdnnSummaryBody `json:"hrvSdnn"`
	} `json:"days"`
}

func getSignedJSON(t *testing.T, handler http.Handler, keys auth.KeySet, target string, out any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	signRequest(t, keys, "web", req, nil)
	recorder := serve(handler, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	decodeJSON(t, recorder, out)
}

func seedSDNNSample(t *testing.T, st *store.Store, session string, at time.Time, centi int, flagged bool) {
	t.Helper()
	seed(t, st, `INSERT INTO sdnn_samples (sampled_at, tz_quarter_hours, sdnn_centi_ms, session_id, observed_at, out_of_range)
		VALUES ($1, 22, $2, $3, $1, $4)`, at, centi, session, flagged)
}

func TestDailyMetricsSdnnSummaryAndWindow(t *testing.T) {
	st := testStore(t)
	keys := testKeys()
	mux := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	seedSession(t, st, "sdnn-api")
	day := time.Date(2026, 9, 30, 18, 30, 0, 0, time.UTC)
	seed(t, st, `INSERT INTO daily_metrics (day_key, hrv_rmssd_ms) VALUES ('2026-10-01', 55)`)
	seedSDNNSample(t, st, "sdnn-api", day.Add(2*time.Hour), 3000, false)
	seedSDNNSample(t, st, "sdnn-api", day.Add(3*time.Hour), 5000, false)
	seedSDNNSample(t, st, "sdnn-api", day.Add(4*time.Hour), 99, true)

	var body dailySDNNBody
	getSignedJSON(t, mux, keys, "/api/daily-metrics?from=2026-10-01&to=2026-10-01", &body)
	if len(body.Days) != 1 {
		t.Fatalf("days = %d, want 1", len(body.Days))
	}
	d := body.Days[0]
	if d.HrvRmssd == nil || *d.HrvRmssd != 55 {
		t.Fatalf("hrvRmssd = %v, want 55", d.HrvRmssd)
	}
	s := d.HrvSdnn
	if s == nil {
		t.Fatal("hrvSdnn is null")
	}
	if s.TodayMs == nil || *s.TodayMs != 50 || s.Avg7Ms == nil || *s.Avg7Ms != 40 ||
		s.Min7Ms == nil || *s.Min7Ms != 40 || s.Max7Ms == nil || *s.Max7Ms != 40 ||
		s.Days7 == nil || *s.Days7 != 1 || s.Days30 == nil || *s.Days30 != 1 {
		t.Fatalf("sdnn summary = %+v", s)
	}
	if s.UsualLow7Ms != nil || s.UsualHigh7Ms != nil {
		t.Fatalf("one day formed a band: %+v", s)
	}
}

func TestDailyMetricsSdnnBandNeedsFiveOfSevenDays(t *testing.T) {
	st := testStore(t)
	keys := testKeys()
	mux := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	seedSession(t, st, "sdnn-band")
	target, err := time.Parse("2006-01-02", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	seed(t, st, `INSERT INTO daily_metrics (day_key) VALUES ('2026-11-30')`)
	for i := range 4 {
		when := target.AddDate(0, 0, -i).Add(2 * time.Hour)
		seedSDNNSample(t, st, "sdnn-band", when, (i+1)*1000, false)
	}
	var body dailySDNNBody
	getSignedJSON(t, mux, keys, "/api/daily-metrics?from=2026-11-30&to=2026-11-30", &body)
	s := body.Days[0].HrvSdnn
	if s == nil || s.UsualLow7Ms != nil || s.UsualHigh7Ms != nil || s.Days7 == nil || *s.Days7 != 4 {
		t.Fatalf("4 of 7 days = %+v, want null band and days7 4", s)
	}
	seedSDNNSample(t, st, "sdnn-band", target.AddDate(0, 0, -4).Add(2*time.Hour), 5000, false)
	body = dailySDNNBody{}
	getSignedJSON(t, mux, keys, "/api/daily-metrics?from=2026-11-30&to=2026-11-30", &body)
	s = body.Days[0].HrvSdnn
	if s == nil || s.UsualLow7Ms == nil || s.UsualHigh7Ms == nil || s.Days7 == nil || *s.Days7 != 5 ||
		*s.UsualLow7Ms != 20 || *s.UsualHigh7Ms != 40 {
		t.Fatalf("5 of 7 days = %+v, want 20..40 band", s)
	}
}

func TestDailyMetricsSdnn30DayBandAndNull(t *testing.T) {
	st := testStore(t)
	keys := testKeys()
	mux := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	seedSession(t, st, "sdnn-30")
	target, err := time.Parse("2006-01-02", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	seed(t, st, `INSERT INTO daily_metrics (day_key) VALUES ('2026-11-30')`)
	seedSDNNSample(t, st, "sdnn-30", target.AddDate(0, 0, -30).Add(2*time.Hour), 1000, false)

	var body dailySDNNBody
	getSignedJSON(t, mux, keys, "/api/daily-metrics?from=2026-11-30&to=2026-11-30", &body)
	if body.Days[0].HrvSdnn != nil {
		t.Fatalf("hrvSdnn = %+v, want null without a value in 30 days", body.Days[0].HrvSdnn)
	}

	for i := 1; i <= 13; i++ {
		seedSDNNSample(t, st, "sdnn-30", target.AddDate(0, 0, -i).Add(2*time.Hour), i*1000, false)
	}
	body = dailySDNNBody{}
	getSignedJSON(t, mux, keys, "/api/daily-metrics?from=2026-11-30&to=2026-11-30", &body)
	if s := body.Days[0].HrvSdnn; s == nil || s.UsualLow30Ms != nil || s.UsualHigh30Ms != nil || *s.Days30 != 13 {
		t.Fatalf("13 of 30 days = %+v, want null band", s)
	}
	seedSDNNSample(t, st, "sdnn-30", target.AddDate(0, 0, -14).Add(2*time.Hour), 14000, false)
	body = dailySDNNBody{}
	getSignedJSON(t, mux, keys, "/api/daily-metrics?from=2026-11-30&to=2026-11-30", &body)
	if s := body.Days[0].HrvSdnn; s == nil || s.UsualLow30Ms == nil || s.UsualHigh30Ms == nil || *s.Days30 != 14 {
		t.Fatalf("14 of 30 days = %+v, want a band", s)
	}
}

func TestSeriesIncludesSdnnSamplesInOrder(t *testing.T) {
	st := testStore(t)
	keys := testKeys()
	mux := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	seedSession(t, st, "sdnn-series")
	day := time.Date(2026, 9, 30, 18, 30, 0, 0, time.UTC)
	seedSDNNSample(t, st, "sdnn-series", day.Add(2*time.Hour), 3000, false)
	seedSDNNSample(t, st, "sdnn-series", day.Add(3*time.Hour), 5000, false)
	seedSDNNSample(t, st, "sdnn-series", day.Add(4*time.Hour), 99, true)

	req := httptest.NewRequest(http.MethodGet, "/api/metrics/series?metric=sdnn&from=2026-10-01&to=2026-10-01", nil)
	signRequest(t, keys, "web", req, nil)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Days []struct {
			Metric  string    `json:"metric"`
			DayKey  string    `json:"dayKey"`
			Offsets []int32   `json:"offsets"`
			Values  []float64 `json:"values"`
		} `json:"days"`
	}
	decodeJSON(t, recorder, &body)
	found := false
	for _, day := range body.Days {
		if day.Metric != "sdnn" {
			continue
		}
		found = true
		if day.DayKey != "2026-10-01" || len(day.Values) != 2 ||
			day.Values[0] != 30 || day.Values[1] != 50 ||
			len(day.Offsets) != 2 || day.Offsets[0] != 0 || day.Offsets[1] != 3600 {
			t.Fatalf("sdnn series = %+v", day)
		}
	}
	if !found {
		t.Fatalf("sdnn series missing: %+v", body.Days)
	}
}
