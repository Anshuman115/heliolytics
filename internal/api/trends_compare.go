package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/store"
)

var trendMetrics = map[string]bool{
	"hrv":          true,
	"sleepScore":   true,
	"restingHr":    true,
	"stressAvg":    true,
	"steps":        true,
	"regularity":   true,
	"readiness":    true,
	"energy":       true,
	"vo2max":       true,
	"recoveryTime": true,
}

var compareRangeDays = map[string]int{
	"day":   1,
	"week":  7,
	"month": 30,
	"6m":    180,
	"year":  365,
}

const (
	yearTrendWeeks = 52
	bandWindowDays = 30
)

type yearTrendPoint struct {
	WeekStart    string   `json:"weekStart"`
	Avg          *float64 `json:"avg"`
	DaysWithData int      `json:"daysWithData"`
}

type yearTrendCounts struct {
	Good int `json:"good"`
	Fair int `json:"fair"`
	Low  int `json:"low"`
}

type yearTrendResponse struct {
	MetricID string           `json:"metricId"`
	Range    string           `json:"range"`
	From     string           `json:"from"`
	To       string           `json:"to"`
	Label    string           `json:"label"`
	Points   []yearTrendPoint `json:"points"`
	Counts   yearTrendCounts  `json:"counts"`
}

type compareDay struct {
	DayKey string   `json:"dayKey"`
	A      *float64 `json:"a"`
	B      *float64 `json:"b"`
	State  *string  `json:"state"`
}

type compareResponse struct {
	Range             string       `json:"range"`
	Metrics           []string     `json:"metrics"`
	SharedDays        int          `json:"sharedDays"`
	MovedTogetherDays int          `json:"movedTogetherDays"`
	Series            []compareDay `json:"series"`
}

func (h *metricsHandler) yearTrend(w http.ResponseWriter, r *http.Request) {
	metricID := pathParam(r, "metricId")
	if !trendMetrics[metricID] {
		middleware.WriteError(w, invalidMetric())
		return
	}
	query := r.URL.Query()
	if len(query["range"]) != 1 || query.Get("range") != "year" {
		middleware.WriteError(w, invalidRange())
		return
	}
	today := health.DayOf(h.now())
	end, failure := yearTrendEnd(query, today)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	from, to := yearTrendBounds(end)
	byDay, nightly, err := h.loadMetricDays(r.Context(), from, to, today, metricID)
	if err != nil {
		writeStoreFailure(w, "metrics-year-trend", err, "")
		return
	}
	points, counts := buildYearTrend(from, to,
		func(key string) *float64 { return metricDayValue(metricID, key, byDay, nightly) },
		func(key string) *float64 { return metricDayValue("readiness", key, byDay, nightly) },
	)
	writeJSON(w, http.StatusOK, yearTrendResponse{
		MetricID: metricID,
		Range:    "year",
		From:     formatDay(from),
		To:       formatDay(to),
		Label:    yearTrendLabel(to, today),
		Points:   points,
		Counts:   counts,
	})
}

func (h *metricsHandler) compare(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	ids, failure := compareMetrics(query)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	rangeParam, days, failure := compareRange(query)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	today := health.DayOf(h.now())
	to := today
	from := to.AddDate(0, 0, -(days - 1))
	loadFrom := from.AddDate(0, 0, -bandWindowDays)
	byDay, nightly, err := h.loadMetricDays(r.Context(), loadFrom, to, today, ids[0], ids[1])
	if err != nil {
		writeStoreFailure(w, "compare", err, "")
		return
	}
	series := make([]compareDay, 0, days)
	sharedDays, togetherDays := 0, 0
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		key := formatDay(day)
		valueA := metricDayValue(ids[0], key, byDay, nightly)
		valueB := metricDayValue(ids[1], key, byDay, nightly)
		if valueA == nil && valueB == nil {
			continue
		}
		lowA, highA := compareBand(ids[0], day, byDay, nightly)
		lowB, highB := compareBand(ids[1], day, byDay, nightly)
		state := compareDayState(valueA, lowA, highA, valueB, lowB, highB)
		if state != nil {
			sharedDays++
			if *state == "together" {
				togetherDays++
			}
		}
		series = append(series, compareDay{
			DayKey: key,
			A:      round1(valueA),
			B:      round1(valueB),
			State:  state,
		})
	}
	writeJSON(w, http.StatusOK, compareResponse{
		Range:             rangeParam,
		Metrics:           []string{ids[0], ids[1]},
		SharedDays:        sharedDays,
		MovedTogetherDays: togetherDays,
		Series:            series,
	})
}

func invalidRange() *middleware.Error {
	return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidRange)
}

func invalidMetric() *middleware.Error {
	return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidMetric)
}

func compareMetrics(query url.Values) ([]string, *middleware.Error) {
	values := query["metrics"]
	if len(values) != 1 {
		return nil, invalidMetric()
	}
	ids := strings.Split(values[0], ",")
	if len(ids) != 2 || ids[0] == "" || ids[1] == "" || ids[0] == ids[1] ||
		!trendMetrics[ids[0]] || !trendMetrics[ids[1]] {
		return nil, invalidMetric()
	}
	return ids, nil
}

func compareRange(query url.Values) (string, int, *middleware.Error) {
	values := query["range"]
	if len(values) != 1 {
		return "", 0, invalidRange()
	}
	days, ok := compareRangeDays[values[0]]
	if !ok {
		return "", 0, invalidRange()
	}
	return values[0], days, nil
}

func yearTrendBounds(end time.Time) (time.Time, time.Time) {
	to := health.DayOf(end)
	from := mondayWeekStart(to).AddDate(0, 0, -(yearTrendWeeks-1)*7)
	return from, to
}

// yearTrendEnd reads the optional `to` day: today when absent, and a day after
// today is rejected.
func yearTrendEnd(query url.Values, today time.Time) (time.Time, *middleware.Error) {
	value, present, failure := singleParam(query, "to")
	if failure != nil {
		return time.Time{}, failure
	}
	if !present {
		return today, nil
	}
	end, failure := parseDay(value)
	if failure != nil {
		return time.Time{}, failure
	}
	if end.After(today) {
		return time.Time{}, invalidDate()
	}
	return end, nil
}

func yearTrendLabel(to, today time.Time) string {
	if to.Equal(today) {
		return "Last 12 months"
	}
	return "12 months to " + formatDay(to)
}

func (h *metricsHandler) loadMetricDays(ctx context.Context, from, to, today time.Time, ids ...string) (map[string]store.DayMetric, map[string]*int, error) {
	rows, err := h.st.ListDays(ctx, formatDay(from), formatDay(to))
	if err != nil {
		return nil, nil, err
	}
	byDay := make(map[string]store.DayMetric, len(rows))
	for _, row := range rows {
		byDay[row.DayKey] = row
	}
	var nightly map[string]*int
	for _, id := range ids {
		if id != "regularity" {
			continue
		}
		scores, err := h.regularityScores(ctx, from, to, today)
		if err != nil {
			return nil, nil, err
		}
		nightly = scores.nightly
		break
	}
	return byDay, nightly, nil
}

func metricDayValue(id, dayKey string, byDay map[string]store.DayMetric, nightly map[string]*int) *float64 {
	switch id {
	case "energy", "vo2max", "recoveryTime":
		return nil
	case "regularity":
		if score := nightly[dayKey]; score != nil {
			value := float64(*score)
			return &value
		}
		return nil
	}
	row, ok := byDay[dayKey]
	if !ok {
		return nil
	}
	switch id {
	case "hrv":
		return row.HrvRmssd
	case "sleepScore":
		return intToFloat(row.SleepScore)
	case "restingHr":
		return row.RestingHr
	case "stressAvg":
		return row.StressAvg
	case "steps":
		return intToFloat(row.Steps)
	case "readiness":
		return intToFloat(row.Readiness)
	case "sleepMins":
		return intToFloat(row.SleepMins)
	case "sleepDeepMins":
		return intToFloat(row.SleepDeepMins)
	case "sleepRemMins":
		return intToFloat(row.SleepRemMins)
	case "timeInBedMins":
		return intToFloat(row.TimeInBedMins)
	case "sleepEfficiencyPct":
		return intToFloat(row.SleepEfficiencyPct)
	case "respRate":
		return row.RespRate
	case "spo2Avg":
		return row.Spo2Avg
	case "skinTempDeviationC":
		return row.SkinTempDeviationC
	case "avgHr":
		return row.AvgHr
	case "trainingLoad":
		return row.TrainingLoad
	}
	return nil
}

func intToFloat(v *int) *float64 {
	if v == nil {
		return nil
	}
	return new(float64(*v))
}

func mondayWeekStart(day time.Time) time.Time {
	offset := (int(day.Weekday()) + 6) % 7
	return day.AddDate(0, 0, -offset)
}

func yearTrendWeekStarts(from, to time.Time) []time.Time {
	first := mondayWeekStart(from)
	last := mondayWeekStart(to)
	weeks := make([]time.Time, 0)
	for week := last; !week.Before(first); week = week.AddDate(0, 0, -7) {
		weeks = append(weeks, week)
	}
	return weeks
}

func buildYearTrend(from, to time.Time, valueOf, readinessOf func(string) *float64) ([]yearTrendPoint, yearTrendCounts) {
	points := make([]yearTrendPoint, 0)
	var counts yearTrendCounts
	for _, weekStart := range yearTrendWeekStarts(from, to) {
		start := weekStart
		if start.Before(from) {
			start = from
		}
		end := weekStart.AddDate(0, 0, 6)
		if end.After(to) {
			end = to
		}
		var sum float64
		days := 0
		var readinessSum float64
		readinessDays := 0
		for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
			key := formatDay(day)
			if value := valueOf(key); value != nil {
				sum += *value
				days++
			}
			if score := readinessOf(key); score != nil {
				readinessSum += *score
				readinessDays++
			}
		}
		point := yearTrendPoint{WeekStart: formatDay(weekStart), DaysWithData: days}
		if days > 0 {
			avg := sum / float64(days)
			point.Avg = round1(&avg)
		}
		points = append(points, point)
		if readinessDays > 0 {
			mean := health.RoundHalfUp(readinessSum / float64(readinessDays))
			switch readiness.Band(mean) {
			case readiness.BandGood:
				counts.Good++
			case readiness.BandFair:
				counts.Fair++
			default:
				counts.Low++
			}
		}
	}
	return points, counts
}

func compareBand(id string, day time.Time, byDay map[string]store.DayMetric, nightly map[string]*int) (*float64, *float64) {
	return bandBefore(day, func(key string) *float64 { return metricDayValue(id, key, byDay, nightly) })
}

// bandBefore is the usual band of a metric over the days before day.
func bandBefore(day time.Time, valueOf func(string) *float64) (*float64, *float64) {
	values := make([]float64, 0, bandWindowDays)
	for offset := -bandWindowDays; offset <= -1; offset++ {
		key := formatDay(day.AddDate(0, 0, offset))
		if value := valueOf(key); value != nil {
			values = append(values, *value)
		}
	}
	return health.PercentileBandMin(values, health.BandMinNights)
}

func compareBandSide(value, low, high float64) string {
	switch {
	case value > high:
		return "above"
	case value < low:
		return "below"
	}
	return "inside"
}

func compareDayState(valueA *float64, lowA, highA *float64, valueB *float64, lowB, highB *float64) *string {
	if valueA == nil || valueB == nil || lowA == nil || highA == nil || lowB == nil || highB == nil {
		return nil
	}
	sideA := compareBandSide(*valueA, *lowA, *highA)
	sideB := compareBandSide(*valueB, *lowB, *highB)
	state := "apart"
	if sideA == "inside" || sideB == "inside" {
		state = "mixed"
	} else if sideA == sideB {
		state = "together"
	}
	return &state
}
