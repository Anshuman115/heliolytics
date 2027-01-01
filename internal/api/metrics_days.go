package api

import (
	"context"
	"math"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	sdnnWindowDays       = 30
	sdnnBandMin7         = 5
	recoveryBaselineDays = 30
	series7Days          = 7
)

type hrvSdnnSummary struct {
	TodayMs       *float64 `json:"todayMs"`
	Avg7Ms        *float64 `json:"avg7Ms"`
	Avg30Ms       *float64 `json:"avg30Ms"`
	Days7         int      `json:"days7"`
	Days30        int      `json:"days30"`
	Min7Ms        *float64 `json:"min7Ms"`
	Max7Ms        *float64 `json:"max7Ms"`
	Min30Ms       *float64 `json:"min30Ms"`
	Max30Ms       *float64 `json:"max30Ms"`
	UsualLow7Ms   *float64 `json:"usualLow7Ms"`
	UsualHigh7Ms  *float64 `json:"usualHigh7Ms"`
	UsualLow30Ms  *float64 `json:"usualLow30Ms"`
	UsualHigh30Ms *float64 `json:"usualHigh30Ms"`
}

type dayMetric struct {
	DayKey              string                `json:"dayKey"`
	Steps               *int                  `json:"steps"`
	AvgHr               *float64              `json:"avgHr"`
	RestingHr           *float64              `json:"restingHr"`
	HrvRmssd            *float64              `json:"hrvRmssd"`
	RespRate            *float64              `json:"respRate"`
	Spo2Avg             *float64              `json:"spo2Avg"`
	Spo2Min             *int                  `json:"spo2Min"`
	Spo2SleepAvg        *float64              `json:"spo2SleepAvg"`
	Spo2SleepMin        *int                  `json:"spo2SleepMin"`
	Spo2Samples         int                   `json:"spo2Samples"`
	StressAvg           *float64              `json:"stressAvg"`
	SkinTempNightC      *float64              `json:"skinTempNightC"`
	SkinTempDeviationC  *float64              `json:"skinTempDeviationC"`
	SleepScore          *int                  `json:"sleepScore"`
	SleepMins           *int                  `json:"sleepMins"`
	SleepDeepMins       *int                  `json:"sleepDeepMins"`
	SleepRemMins        *int                  `json:"sleepRemMins"`
	SleepLightMins      *int                  `json:"sleepLightMins"`
	SleepWakeMins       *int                  `json:"sleepWakeMins"`
	TimeInBedMins       *int                  `json:"timeInBedMins"`
	SleepEfficiencyPct  *int                  `json:"sleepEfficiencyPct"`
	NapCount            int                   `json:"napCount"`
	WorkoutCount        int                   `json:"workoutCount"`
	AutoActivityCount   int                   `json:"autoActivityCount"`
	WorkoutCalories     *int                  `json:"workoutCalories"`
	DayCaloriesKcal     *int                  `json:"dayCaloriesKcal"`
	TrainingLoad        *float64              `json:"trainingLoad"`
	PaiScore            *int                  `json:"paiScore"`
	Readiness           *int                  `json:"readiness"`
	ReadinessStatus     string                `json:"readinessStatus"`
	ReadinessBand       *string               `json:"readinessBand"`
	ReadinessComponents nightReadings         `json:"readinessComponents"`
	Verdict             *string               `json:"verdict"`
	RecoveryBaseline    recoveryBaselineJSON  `json:"recoveryBaseline"`
	SleepDebtMin        *int                  `json:"sleepDebtMin"`
	HrvSdnn             *hrvSdnnSummary       `json:"hrvSdnn"`
	StrapReadiness      *store.StrapReadiness `json:"strapReadiness"`
	asleepWithNapsMins  *int
}

// nightReadings compares the night's readings with the prior nights. Its status
// says only whether the strap scored the day.
type nightReadings struct {
	Status         string         `json:"status"`
	BaselineNights int            `json:"baselineNights"`
	Components     []nightReading `json:"components"`
	Flags          []string       `json:"flags"`
}

type nightReading struct {
	readiness.Component
	Delta   *float64   `json:"delta"`
	Effect  *string    `json:"effect"`
	Series7 []*float64 `json:"series7"`
}

type recoveryBaselineJSON struct {
	Average      *int `json:"average"`
	NightsScored int  `json:"nightsScored"`
}

type daysResponse struct {
	Days []dayMetric `json:"days"`
}

func (h *metricsHandler) days(w http.ResponseWriter, r *http.Request) {
	from, to, failure := h.rangeBounds(r, maxDailyRangeDays)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	days, err := h.dayMetrics(r.Context(), from, to)
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	writeJSON(w, http.StatusOK, daysResponse{Days: days})
}

func (h *metricsHandler) dayMetrics(ctx context.Context, from, to time.Time) ([]dayMetric, error) {
	historyFrom := formatDay(from.AddDate(0, 0, -recoveryBaselineDays))
	rows, err := h.st.ListDays(ctx, historyFrom, formatDay(to))
	if err != nil {
		return nil, err
	}
	sdnnFrom := formatDay(from.AddDate(0, 0, -(sdnnWindowDays - 1)))
	sdnnDays, err := h.st.ListSdnnDays(ctx, sdnnFrom, formatDay(to))
	if err != nil {
		return nil, err
	}
	sleeps, err := h.st.ListSleep(ctx, formatDay(from), formatDay(to))
	if err != nil {
		return nil, err
	}
	target, err := h.sleepNeed(ctx)
	if err != nil {
		return nil, err
	}
	dayContext := newDaysContext(rows, sleeps, target)
	sdnnByDay := make(map[string]store.SdnnDay, len(sdnnDays))
	for _, day := range sdnnDays {
		sdnnByDay[day.DayKey] = day
	}
	fromKey, toKey := formatDay(from), formatDay(to)
	energyDays, err := h.st.ListDailyEnergy(ctx, fromKey, toKey)
	if err != nil {
		return nil, err
	}
	energyByDay := make(map[string]int, len(energyDays))
	for _, day := range energyDays {
		energyByDay[day.DayKey] = day.TotalKcal
	}
	out := make([]dayMetric, 0, len(rows))
	for _, row := range rows {
		if row.DayKey < fromKey || row.DayKey > toKey {
			continue
		}
		metric := dayMetricOf(row, sdnnByDay, dayContext)
		if kcal, ok := energyByDay[row.DayKey]; ok {
			metric.DayCaloriesKcal = new(kcal)
		}
		out = append(out, metric)
	}
	return out, nil
}

func dayMetricOf(row store.DayMetric, sdnnByDay map[string]store.SdnnDay, ctx daysContext) dayMetric {
	return dayMetric{
		DayKey:              row.DayKey,
		Steps:               row.Steps,
		AvgHr:               round1(row.AvgHr),
		RestingHr:           round1(row.RestingHr),
		HrvRmssd:            round1(row.HrvRmssd),
		RespRate:            round1(row.RespRate),
		Spo2Avg:             round1(row.Spo2Avg),
		Spo2Min:             row.Spo2Min,
		Spo2SleepAvg:        round1(row.Spo2SleepAvg),
		Spo2SleepMin:        row.Spo2SleepMin,
		Spo2Samples:         row.Spo2Samples,
		StressAvg:           round1(row.StressAvg),
		SkinTempNightC:      round2(row.SkinTempNightC),
		SkinTempDeviationC:  round2(row.SkinTempDeviationC),
		SleepScore:          row.SleepScore,
		SleepMins:           row.SleepMins,
		SleepDeepMins:       row.SleepDeepMins,
		SleepRemMins:        row.SleepRemMins,
		SleepLightMins:      row.SleepLightMins,
		SleepWakeMins:       row.SleepWakeMins,
		TimeInBedMins:       row.TimeInBedMins,
		SleepEfficiencyPct:  row.SleepEfficiencyPct,
		NapCount:            row.NapCount,
		WorkoutCount:        row.WorkoutCount,
		AutoActivityCount:   row.AutoActivityCount,
		WorkoutCalories:     row.WorkoutCalories,
		TrainingLoad:        round1(row.TrainingLoad),
		PaiScore:            row.PaiScore,
		Readiness:           row.Readiness,
		ReadinessStatus:     row.ReadinessStatus,
		ReadinessBand:       row.ReadinessBand,
		ReadinessComponents: nightReadingsOf(row, ctx.byDay),
		Verdict:             verdictOf(row.Readiness),
		RecoveryBaseline:    recoveryBaselineOf(row.DayKey, ctx.byDay),
		SleepDebtMin:        ctx.sleepDebt(row.DayKey),
		HrvSdnn:             sdnnSummary(row.DayKey, sdnnByDay),
		StrapReadiness:      row.Strap,
		asleepWithNapsMins:  ctx.asleepWithNaps(row.DayKey),
	}
}

type daysContext struct {
	byDay       map[string]store.DayMetric
	asleepMins  map[string]int
	sleepTarget *int
}

func newDaysContext(rows []store.DayMetric, sleeps []store.SleepMetric, target *int) daysContext {
	ctx := daysContext{
		byDay:       make(map[string]store.DayMetric, len(rows)),
		asleepMins:  asleepByDay(sleeps),
		sleepTarget: target,
	}
	for _, row := range rows {
		ctx.byDay[row.DayKey] = row
	}
	return ctx
}

// asleepByDay adds up the night segments and naps of each day; stored sessions
// never overlap. A day with no sleep has no entry, which is not a total of zero.
func asleepByDay(sleeps []store.SleepMetric) map[string]int {
	out := make(map[string]int, len(sleeps))
	for _, sleep := range sleeps {
		out[sleep.DayKey] += sleep.Row.TotalMins
	}
	return out
}

func (c daysContext) asleepWithNaps(dayKey string) *int {
	total, ok := c.asleepMins[dayKey]
	if !ok {
		return nil
	}
	return &total
}

func (c daysContext) sleepDebt(dayKey string) *int {
	return sleepShortfall(c.sleepTarget, c.asleepWithNaps(dayKey))
}

// sleepShortfall is how far the time asleep is below the target, never negative.
func sleepShortfall(target, asleep *int) *int {
	if target == nil || asleep == nil {
		return nil
	}
	return new(max(*target-*asleep, 0))
}

func verdictOf(score *int) *string {
	if score == nil {
		return nil
	}
	return new(readiness.Verdict(*score))
}

func recoveryBaselineOf(dayKey string, byDay map[string]store.DayMetric) recoveryBaselineJSON {
	day, err := health.ParseDay(dayKey)
	if err != nil {
		return recoveryBaselineJSON{}
	}
	sum, nights := 0, 0
	for offset := -recoveryBaselineDays; offset <= -1; offset++ {
		key := formatDay(day.AddDate(0, 0, offset))
		if score := byDay[key].Readiness; score != nil {
			sum += *score
			nights++
		}
	}
	out := recoveryBaselineJSON{NightsScored: nights}
	if nights > 0 {
		average := health.RoundHalfUp(float64(sum) / float64(nights))
		out.Average = &average
	}
	return out
}

func nightReadingsOf(row store.DayMetric, byDay map[string]store.DayMetric) nightReadings {
	out := nightReadings{
		Status:         row.ReadinessStatus,
		BaselineNights: row.Readings.BaselineNights,
		Components:     make([]nightReading, 0, len(row.Readings.Components)),
		Flags:          row.Readings.Flags,
	}
	day, err := health.ParseDay(row.DayKey)
	if err != nil {
		return out
	}
	for _, comp := range row.Readings.Components {
		reading := nightReading{
			Component: comp,
			Effect:    contributorEffect(comp.Name, comp.Z),
			Series7:   make([]*float64, series7Days),
		}
		if comp.Value != nil && comp.Center != nil {
			reading.Delta = new(*comp.Value - readiness.CenterInValueUnits(comp.Name, *comp.Center))
		}
		for i := range series7Days {
			key := formatDay(day.AddDate(0, 0, -(series7Days - 1 - i)))
			for _, other := range byDay[key].Readings.Components {
				if other.Name == comp.Name {
					reading.Series7[i] = other.Value
				}
			}
		}
		out.Components = append(out.Components, reading)
	}
	return out
}

func contributorEffect(name string, z *float64) *string {
	if z == nil {
		return nil
	}
	var oriented float64
	switch name {
	case readiness.NameHRV, readiness.NameHRVBalance:
		oriented = *z
	case readiness.NameSleepingHR, readiness.NameRespRate:
		oriented = -*z
	case readiness.NameSkinTemp:
		oriented = -math.Abs(*z)
	default:
		return nil
	}
	switch {
	case oriented >= 0.5:
		return new("helping")
	case oriented > -0.5:
		return new("normal")
	case oriented <= -1:
		return new("holdingBack")
	default:
		return new("holdingBackALittle")
	}
}

func sdnnSummary(dayKey string, byDay map[string]store.SdnnDay) *hrvSdnnSummary {
	day, err := health.ParseDay(dayKey)
	if err != nil {
		return nil
	}
	values7 := sdnnWindowValues(byDay, windowKeys(day, 0, 6))
	values30 := sdnnWindowValues(byDay, windowKeys(day, 0, sdnnWindowDays-1))
	if len(values30) == 0 {
		return nil
	}
	summary := &hrvSdnnSummary{}
	if today, ok := byDay[dayKey]; ok {
		last := today.LastMs
		summary.TodayMs = &last
	}
	summary.Avg7Ms, summary.Min7Ms, summary.Max7Ms, summary.Days7 = sdnnWindowStats(values7)
	summary.Avg30Ms, summary.Min30Ms, summary.Max30Ms, summary.Days30 = sdnnWindowStats(values30)
	summary.UsualLow7Ms, summary.UsualHigh7Ms = health.PercentileBandMin(values7, sdnnBandMin7)
	summary.UsualLow30Ms, summary.UsualHigh30Ms = health.PercentileBand(values30)
	return summary
}

func sdnnWindowValues(byDay map[string]store.SdnnDay, keys []string) []float64 {
	values := make([]float64, 0, len(keys))
	for _, key := range keys {
		if day, ok := byDay[key]; ok {
			values = append(values, day.MeanMs)
		}
	}
	return values
}

func sdnnWindowStats(values []float64) (avg, minValue, maxValue *float64, days int) {
	if len(values) == 0 {
		return nil, nil, nil, 0
	}
	sum := 0.0
	minimum, maximum := values[0], values[0]
	for _, value := range values {
		sum += value
		if value < minimum {
			minimum = value
		}
		if value > maximum {
			maximum = value
		}
	}
	mean := sum / float64(len(values))
	return &mean, &minimum, &maximum, len(values)
}
