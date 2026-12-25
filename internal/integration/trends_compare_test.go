package integration

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type yearTrendPointBody struct {
	WeekStart    string   `json:"weekStart"`
	Avg          *float64 `json:"avg"`
	DaysWithData int      `json:"daysWithData"`
}

type yearTrendBody struct {
	MetricID string               `json:"metricId"`
	Range    string               `json:"range"`
	From     string               `json:"from"`
	To       string               `json:"to"`
	Label    *string              `json:"label"`
	Points   []yearTrendPointBody `json:"points"`
	Counts   struct {
		Good int `json:"good"`
		Fair int `json:"fair"`
		Low  int `json:"low"`
	} `json:"counts"`
}

type compareDayBody struct {
	DayKey string   `json:"dayKey"`
	A      *float64 `json:"a"`
	B      *float64 `json:"b"`
	State  *string  `json:"state"`
}

type compareBody struct {
	Range             string           `json:"range"`
	Metrics           []string         `json:"metrics"`
	SharedDays        int              `json:"sharedDays"`
	MovedTogetherDays int              `json:"movedTogetherDays"`
	Link              *string          `json:"link"`
	Series            []compareDayBody `json:"series"`
}

func mondayOf(day time.Time) time.Time {
	offset := (int(day.Weekday()) + 6) % 7
	return day.AddDate(0, 0, -offset)
}

func getYearTrend(t *testing.T, s *stack, metric, query string) (*json.RawMessage, int, yearTrendBody) {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/metrics/"+metric+"/trend", query)
	var body yearTrendBody
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode year trend: %v", err)
		}
	}
	raw := json.RawMessage(recorder.Body.Bytes())
	return &raw, recorder.Code, body
}

func getCompare(t *testing.T, s *stack, query string) (*json.RawMessage, int, compareBody) {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/compare", query)
	var body compareBody
	if recorder.Code == http.StatusOK {
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode compare: %v", err)
		}
	}
	raw := json.RawMessage(recorder.Body.Bytes())
	return &raw, recorder.Code, body
}

func seedTrendDay(t *testing.T, s *stack, dayKey string, hrv, sleepScore, readiness *float64) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics
		(day_key, hrv_rmssd_ms, sleep_score)
		VALUES ($1, $2, $3)`, dayKey, hrv, sleepScore); err != nil {
		t.Fatalf("seed trend day %s: %v", dayKey, err)
	}
	if readiness != nil {
		seedStrapScore(t, s, dayKey, int(*readiness))
	}
}

func TestYearTrendRouteContract(t *testing.T) {
	today := health.DayOf(time.Now())
	from := mondayOf(today).AddDate(0, 0, -51*7)

	t.Run("populated", func(t *testing.T) {
		s := newStack(t)
		seedTrendDay(t, s, today.Format(health.DateLayout), nil, nil, new(float64(80)))
		seedTrendDay(t, s, today.AddDate(0, 0, -7).Format(health.DateLayout), nil, nil, new(float64(60)))
		seedTrendDay(t, s, today.AddDate(0, 0, -14).Format(health.DateLayout), nil, nil, new(float64(20)))

		raw, status, body := getYearTrend(t, s, "readiness", "range=year")
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, string(*raw))
		}
		if body.MetricID != "readiness" || body.Range != "year" ||
			body.From != from.Format(health.DateLayout) || body.To != today.Format(health.DateLayout) ||
			body.Label == nil || *body.Label != "Last 12 months" {
			t.Fatalf("year trend header = %+v", body)
		}
		if len(body.Points) != 52 {
			t.Fatalf("points = %d, want 52", len(body.Points))
		}
		if body.Points[0].WeekStart != mondayOf(today).Format(health.DateLayout) {
			t.Fatalf("newest point = %+v, want week %s", body.Points, mondayOf(today).Format(health.DateLayout))
		}
		for i, point := range body.Points {
			week, err := health.ParseDay(point.WeekStart)
			if err != nil || week.Weekday() != time.Monday {
				t.Fatalf("point %d weekStart = %q", i, point.WeekStart)
			}
			if i > 0 {
				previous, _ := health.ParseDay(body.Points[i-1].WeekStart)
				if previous.AddDate(0, 0, -7) != week {
					t.Fatalf("point %d weekStart = %s, want 7 days before %s", i, point.WeekStart, body.Points[i-1].WeekStart)
				}
			}
		}
		byWeek := make(map[string]yearTrendPointBody, len(body.Points))
		for _, point := range body.Points {
			byWeek[point.WeekStart] = point
		}
		for _, seed := range []struct {
			offset int
			want   float64
		}{{0, 80}, {-7, 60}, {-14, 20}} {
			week := mondayOf(today.AddDate(0, 0, seed.offset)).Format(health.DateLayout)
			point, ok := byWeek[week]
			if !ok || point.Avg == nil || *point.Avg != seed.want || point.DaysWithData != 1 {
				t.Fatalf("week %s = %+v, want avg %v days 1", week, point, seed.want)
			}
		}
		if body.Counts.Good != 1 || body.Counts.Fair != 1 || body.Counts.Low != 1 {
			t.Fatalf("counts = %+v, want 1/1/1", body.Counts)
		}
		last := body.Points[len(body.Points)-1]
		if last.Avg != nil || last.DaysWithData != 0 {
			t.Fatalf("empty earliest week = %+v", last)
		}
	})

	t.Run("null metric and regularity", func(t *testing.T) {
		s := newStack(t)
		seedTrendDay(t, s, today.AddDate(0, 0, -1).Format(health.DateLayout), new(float64(55)), nil, new(float64(80)))
		for _, metric := range []string{"energy", "vo2max", "recoveryTime"} {
			raw, status, body := getYearTrend(t, s, metric, "range=year")
			if status != http.StatusOK {
				t.Fatalf("%s status %d: %s", metric, status, string(*raw))
			}
			for _, point := range body.Points {
				if point.Avg != nil || point.DaysWithData != 0 {
					t.Fatalf("%s point = %+v, want null/0", metric, point)
				}
			}
			if body.Counts.Good != 1 {
				t.Fatalf("%s counts = %+v, want readiness good week", metric, body.Counts)
			}
		}

		seedRegularitySession(t, s)
		for offset := -5; offset <= -1; offset++ {
			day := today.AddDate(0, 0, offset)
			seedRegularitySleep(t, s, day, 2, 6, false)
			seedRegularityWear(t, s, day)
		}
		raw, status, body := getYearTrend(t, s, "regularity", "range=year")
		if status != http.StatusOK {
			t.Fatalf("regularity status %d: %s", status, string(*raw))
		}
		withData := 0
		for _, point := range body.Points {
			if point.Avg == nil {
				continue
			}
			withData += point.DaysWithData
			if *point.Avg != 100 {
				t.Fatalf("regularity week %s avg = %v, want 100", point.WeekStart, *point.Avg)
			}
		}
		if withData != 4 {
			t.Fatalf("regularity days with data = %d, want 4", withData)
		}
	})

	t.Run("empty", func(t *testing.T) {
		s := newStack(t)
		raw, status, body := getYearTrend(t, s, "hrv", "range=year")
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, string(*raw))
		}
		if body.MetricID != "hrv" || body.Range != "year" || body.From != from.Format(health.DateLayout) ||
			body.To != today.Format(health.DateLayout) || len(body.Points) != 52 {
			t.Fatalf("empty body = %+v", body)
		}
		for _, point := range body.Points {
			if point.Avg != nil || point.DaysWithData != 0 {
				t.Fatalf("empty point = %+v", point)
			}
		}
		if body.Counts.Good != 0 || body.Counts.Fair != 0 || body.Counts.Low != 0 {
			t.Fatalf("empty counts = %+v", body.Counts)
		}
	})

	t.Run("bad parameter", func(t *testing.T) {
		s := newStack(t)
		for _, path := range []struct {
			metric string
			query  string
			code   string
		}{
			{"nope", "range=year", "invalid_metric"},
			{"hrv", "range=month", "invalid_range"},
			{"hrv", "range=decade", "invalid_range"},
			{"hrv", "", "invalid_range"},
			{"hrv", "range=year&range=year", "invalid_range"},
			{"hrv", "range=year&to=" + today.AddDate(0, 0, 1).Format(health.DateLayout), "invalid_date"},
			{"hrv", "range=year&to=", "invalid_date"},
			{"hrv", "range=year&to=2026-13-01", "invalid_date"},
			{"hrv", "range=year&to=2026-12-01&to=2026-12-01", "invalid_date"},
		} {
			recorder := s.get(t, dashboardClient, "/api/metrics/"+path.metric+"/trend", path.query)
			if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != path.code {
				t.Fatalf("%s?%s = %d %s, want 400 %s", path.metric, path.query, recorder.Code, recorder.Body.String(), path.code)
			}
		}
	})

	t.Run("wrong method and no token", func(t *testing.T) {
		s := newStack(t)
		recorder := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/metrics/hrv/trend", "range=year", nil, ""))
		if recorder.Code != http.StatusMethodNotAllowed || errorCode(t, recorder) != "method_not_allowed" ||
			recorder.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("wrong method = %d allow=%q body=%s", recorder.Code,
				recorder.Header().Get("Allow"), recorder.Body.String())
		}
		anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/metrics/hrv/trend?range=year"))
		if anonymous.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d", anonymous.Code)
		}
	})
}

func TestYearTrendPastEndClipsAndPagesWithoutGap(t *testing.T) {
	s := newStack(t)
	today := health.DayOf(time.Now())
	day := func(d time.Time) string { return d.Format(health.DateLayout) }
	wednesday := mondayOf(today).AddDate(0, 0, -70+2)
	thursday := wednesday.AddDate(0, 0, 1)
	from := mondayOf(wednesday).AddDate(0, 0, -51*7)
	sunday := from.AddDate(0, 0, -1)
	seedTrendDay(t, s, day(wednesday), new(float64(50)), nil, new(float64(80)))
	seedTrendDay(t, s, day(thursday), new(float64(90)), nil, new(float64(20)))
	seedTrendDay(t, s, day(from), new(float64(40)), nil, new(float64(60)))
	seedTrendDay(t, s, day(sunday), new(float64(70)), nil, new(float64(60)))

	raw, status, page := getYearTrend(t, s, "hrv", "range=year&to="+day(wednesday))
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, string(*raw))
	}
	if page.To != day(wednesday) || page.From != day(from) || page.Label == nil ||
		*page.Label != "12 months to "+day(wednesday) || len(page.Points) != 52 {
		t.Fatalf("page header = %+v points %d", page, len(page.Points))
	}
	newest := page.Points[0]
	if newest.WeekStart != day(mondayOf(wednesday)) || newest.Avg == nil || *newest.Avg != 50 || newest.DaysWithData != 1 {
		t.Fatalf("newest week = %+v, want only %s (avg 50, 1 day)", newest, day(wednesday))
	}
	oldest := page.Points[51]
	if oldest.WeekStart != day(from) || oldest.Avg == nil || *oldest.Avg != 40 {
		t.Fatalf("oldest week = %+v, want %s avg 40", oldest, day(from))
	}
	if page.Counts.Good != 1 || page.Counts.Fair != 1 || page.Counts.Low != 0 {
		t.Fatalf("counts = %+v, want good 1 fair 1 low 0 (Thursday excluded)", page.Counts)
	}

	raw, status, previous := getYearTrend(t, s, "hrv", "range=year&to="+day(from.AddDate(0, 0, -1)))
	if status != http.StatusOK {
		t.Fatalf("previous status %d: %s", status, string(*raw))
	}
	if previous.To != day(sunday) || previous.From != day(from.AddDate(0, 0, -52*7)) ||
		len(previous.Points) != 52 || previous.Label == nil || *previous.Label != "12 months to "+day(sunday) {
		t.Fatalf("previous header = %+v points %d", previous, len(previous.Points))
	}
	if previous.Points[0].WeekStart != day(from.AddDate(0, 0, -7)) {
		t.Fatalf("previous newest week = %s, want the week before %s", previous.Points[0].WeekStart, day(from))
	}
	if p := previous.Points[0]; p.Avg == nil || *p.Avg != 70 || p.DaysWithData != 1 {
		t.Fatalf("previous newest week = %+v, want %s only", p, day(sunday))
	}
	if previous.Counts.Fair != 1 || previous.Counts.Good != 0 || previous.Counts.Low != 0 {
		t.Fatalf("previous counts = %+v, want fair 1", previous.Counts)
	}

	raw, status, current := getYearTrend(t, s, "hrv", "range=year&to="+day(today))
	if status != http.StatusOK {
		t.Fatalf("explicit today status %d: %s", status, string(*raw))
	}
	_, _, absent := getYearTrend(t, s, "hrv", "range=year")
	if current.Label == nil || *current.Label != "Last 12 months" || current.From != absent.From || current.To != absent.To {
		t.Fatalf("explicit today = %+v, want the default page %+v", current, absent)
	}
}

func TestYearTrendSparseWeeks(t *testing.T) {
	s := newStack(t)
	today := health.DayOf(time.Now())
	weekStart := mondayOf(today).AddDate(0, 0, -7)
	seedTrendDay(t, s, weekStart.Format(health.DateLayout), new(float64(52)), nil, nil)
	seedTrendDay(t, s, weekStart.AddDate(0, 0, 1).Format(health.DateLayout), new(float64(48)), nil, nil)

	raw, status, body := getYearTrend(t, s, "hrv", "range=year")
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, string(*raw))
	}
	if len(body.Points) != 52 || body.From != mondayOf(today).AddDate(0, 0, -51*7).Format(health.DateLayout) {
		t.Fatalf("points=%d from=%s, want 52 and %s", len(body.Points), body.From,
			mondayOf(today).AddDate(0, 0, -51*7).Format(health.DateLayout))
	}
	foundWeek, emptyWeeks := 0, 0
	for _, point := range body.Points {
		if point.WeekStart == weekStart.Format(health.DateLayout) {
			foundWeek++
			if point.Avg == nil || *point.Avg != 50 || point.DaysWithData != 2 {
				t.Fatalf("seeded week = %+v, want avg 50 days 2", point)
			}
			continue
		}
		if point.Avg == nil && point.DaysWithData == 0 {
			emptyWeeks++
			continue
		}
		t.Fatalf("unexpected non-empty week = %+v", point)
	}
	if foundWeek != 1 || emptyWeeks != 51 {
		t.Fatalf("seeded week found %d, empty weeks %d", foundWeek, emptyWeeks)
	}
}

func TestCompareRouteContract(t *testing.T) {
	t.Run("populated", func(t *testing.T) {
		s := newStack(t)
		today := health.DayOf(time.Now())
		for offset := -26; offset <= -7; offset++ {
			key := today.AddDate(0, 0, offset).Format(health.DateLayout)
			seedTrendDay(t, s, key, new(float64(50)), new(float64(60)), new(float64(75)))
		}
		seedTrendDay(t, s, today.AddDate(0, 0, -6).Format(health.DateLayout), new(float64(60)), new(float64(80)), new(float64(75)))
		seedTrendDay(t, s, today.AddDate(0, 0, -5).Format(health.DateLayout), new(float64(40)), new(float64(80)), new(float64(75)))
		seedTrendDay(t, s, today.AddDate(0, 0, -4).Format(health.DateLayout), new(float64(55)), nil, new(float64(75)))

		raw, status, body := getCompare(t, s, "metrics=sleepScore,hrv&range=week")
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, string(*raw))
		}
		if body.Range != "week" || len(body.Metrics) != 2 ||
			body.Metrics[0] != "sleepScore" || body.Metrics[1] != "hrv" {
			t.Fatalf("compare header = %+v", body)
		}
		if body.Link != nil {
			t.Fatalf("link = %q, want null", *body.Link)
		}
		var decoded map[string]json.RawMessage
		if err := json.Unmarshal(*raw, &decoded); err != nil {
			t.Fatalf("decode raw: %v", err)
		}
		if string(decoded["link"]) != "null" {
			t.Fatalf("link raw = %s, want null", decoded["link"])
		}
		if body.SharedDays != 2 || body.MovedTogetherDays != 1 {
			t.Fatalf("shared=%d together=%d, want 2/1", body.SharedDays, body.MovedTogetherDays)
		}
		if len(body.Series) != 3 {
			t.Fatalf("series = %+v", body.Series)
		}
		for i, day := range body.Series {
			if i > 0 && body.Series[i-1].DayKey >= day.DayKey {
				t.Fatalf("series not oldest first: %+v", body.Series)
			}
		}
		first := body.Series[0]
		if first.DayKey != today.AddDate(0, 0, -6).Format(health.DateLayout) ||
			first.A == nil || *first.A != 80 || first.B == nil || *first.B != 60 ||
			first.State == nil || *first.State != "together" {
			t.Fatalf("first day = %+v", first)
		}
		second := body.Series[1]
		if second.DayKey != today.AddDate(0, 0, -5).Format(health.DateLayout) ||
			second.A == nil || *second.A != 80 || second.B == nil || *second.B != 40 ||
			second.State == nil || *second.State != "apart" {
			t.Fatalf("second day = %+v", second)
		}
		third := body.Series[2]
		if third.DayKey != today.AddDate(0, 0, -4).Format(health.DateLayout) ||
			third.A != nil || third.B == nil || *third.B != 55 || third.State != nil {
			t.Fatalf("third day = %+v", third)
		}
	})

	t.Run("empty", func(t *testing.T) {
		s := newStack(t)
		raw, status, body := getCompare(t, s, "metrics=hrv,readiness&range=month")
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, string(*raw))
		}
		if body.Range != "month" || len(body.Metrics) != 2 || body.Metrics[0] != "hrv" ||
			body.Metrics[1] != "readiness" || body.SharedDays != 0 || body.MovedTogetherDays != 0 ||
			body.Link != nil || len(body.Series) != 0 {
			t.Fatalf("empty compare = %+v", body)
		}
	})

	t.Run("bad parameter", func(t *testing.T) {
		s := newStack(t)
		for _, test := range []struct {
			query string
			code  string
		}{
			{"metrics=hrv,hrv&range=month", "invalid_metric"},
			{"metrics=hrv,nope&range=month", "invalid_metric"},
			{"metrics=hrv&range=month", "invalid_metric"},
			{"metrics=hrv,readiness,steps&range=month", "invalid_metric"},
			{"metrics=hrv,&range=month", "invalid_metric"},
			{"metrics=,hrv&range=month", "invalid_metric"},
			{"range=month", "invalid_metric"},
			{"metrics=hrv,readiness&metrics=hrv,readiness&range=month", "invalid_metric"},
			{"metrics=hrv,readiness&range=decade", "invalid_range"},
			{"metrics=hrv,readiness", "invalid_range"},
			{"metrics=hrv,readiness&range=", "invalid_range"},
			{"metrics=hrv,readiness&range=month&range=month", "invalid_range"},
		} {
			recorder := s.get(t, dashboardClient, "/api/compare", test.query)
			if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != test.code {
				t.Fatalf("%q = %d %s, want 400 %s", test.query, recorder.Code, recorder.Body.String(), test.code)
			}
		}
	})

	t.Run("wrong method and no token", func(t *testing.T) {
		s := newStack(t)
		recorder := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/compare", "metrics=hrv,readiness&range=month", nil, ""))
		if recorder.Code != http.StatusMethodNotAllowed || errorCode(t, recorder) != "method_not_allowed" ||
			recorder.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("wrong method = %d allow=%q body=%s", recorder.Code,
				recorder.Header().Get("Allow"), recorder.Body.String())
		}
		anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/compare?metrics=hrv,readiness&range=month"))
		if anonymous.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d", anonymous.Code)
		}
	})
}

func TestCompareTogetherAndApartCounts(t *testing.T) {
	s := newStack(t)
	today := health.DayOf(time.Now())
	for offset := -26; offset <= -7; offset++ {
		key := today.AddDate(0, 0, offset).Format(health.DateLayout)
		seedTrendDay(t, s, key, new(float64(50)), new(float64(60)), nil)
	}
	seedTrendDay(t, s, today.AddDate(0, 0, -6).Format(health.DateLayout), new(float64(60)), new(float64(80)), nil)
	seedTrendDay(t, s, today.AddDate(0, 0, -5).Format(health.DateLayout), new(float64(40)), new(float64(80)), nil)
	seedTrendDay(t, s, today.AddDate(0, 0, -4).Format(health.DateLayout), new(float64(55)), nil, nil)

	raw, status, body := getCompare(t, s, "metrics=hrv,sleepScore&range=week")
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, string(*raw))
	}
	if body.SharedDays != 2 || body.MovedTogetherDays != 1 {
		t.Fatalf("sharedDays=%d movedTogetherDays=%d, want 2/1", body.SharedDays, body.MovedTogetherDays)
	}
}

func TestCompareRejectsSameIdUnknownIdAndBadRange(t *testing.T) {
	s := newStack(t)
	for _, test := range []struct {
		query string
		code  string
	}{
		{"metrics=hrv,hrv&range=month", "invalid_metric"},
		{"metrics=hrv,unknown&range=month", "invalid_metric"},
		{"metrics=hrv,sleepScore&range=decade", "invalid_range"},
	} {
		recorder := s.get(t, dashboardClient, "/api/compare", test.query)
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != test.code {
			t.Fatalf("%q = %d %s, want 400 %s", test.query, recorder.Code, recorder.Body.String(), test.code)
		}
	}
}
