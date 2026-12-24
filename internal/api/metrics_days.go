package api

import (
	"encoding/json"
	"math"
	"net/http"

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
	ReadinessStatus     *string               `json:"readinessStatus"`
	ReadinessBand       *string               `json:"readinessBand"`
	ReadinessComponents json.RawMessage       `json:"readinessComponents"`
	Verdict             *string               `json:"verdict"`
	RecoveryBaseline    recoveryBaselineJSON  `json:"recoveryBaseline"`
	SleepDebtMin        *int                  `json:"sleepDebtMin"`
	HrvSdnn             *hrvSdnnSummary       `json:"hrvSdnn"`
	StrapReadiness      *store.StrapReadiness `json:"strapReadiness"`
	UpdatedAt           string                `json:"updatedAt"`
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
	historyFrom := formatDay(from.AddDate(0, 0, -recoveryBaselineDays))
	rows, err := h.st.ListDays(r.Context(), historyFrom, formatDay(to))
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	sdnnFrom := formatDay(from.AddDate(0, 0, -(sdnnWindowDays - 1)))
	sdnnDays, err := h.st.ListSdnnDays(r.Context(), sdnnFrom, formatDay(to))
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	sleeps, err := h.st.ListSleep(r.Context(), formatDay(from), formatDay(to))
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	goals, err := h.st.GetGoals(r.Context())
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	profile, err := h.st.GetProfile(r.Context())
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	target, _ := sleepTarget(goals, profile, health.DayOf(h.now()))
	ctx := newDaysContext(rows, sleeps, target)
	sdnnByDay := make(map[string]store.SdnnDay, len(sdnnDays))
	for _, day := range sdnnDays {
		sdnnByDay[day.DayKey] = day
	}
	fromKey, toKey := formatDay(from), formatDay(to)
	energyDays, err := h.st.ListDailyEnergy(r.Context(), fromKey, toKey)
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	energyByDay := make(map[string]int, len(energyDays))
	for _, day := range energyDays {
		energyByDay[day.DayKey] = day.TotalKcal
	}
	strapByDay, err := h.st.ListStrapReadiness(r.Context(), fromKey, toKey)
	if err != nil {
		writeStoreFailure(w, "days", err, "")
		return
	}
	out := make([]dayMetric, 0, len(rows))
	for _, row := range rows {
		if row.DayKey < fromKey || row.DayKey > toKey {
			continue
		}
		metric := dayMetricOf(row, sdnnByDay, ctx)
		if kcal, ok := energyByDay[row.DayKey]; ok {
			metric.DayCaloriesKcal = new(kcal)
		}
		if strap, ok := strapByDay[row.DayKey]; ok {
			metric.StrapReadiness = &strap
		}
		out = append(out, metric)
	}
	writeJSON(w, http.StatusOK, daysResponse{Days: out})
}

func dayMetricOf(row store.DayMetric, sdnnByDay map[string]store.SdnnDay, ctx daysContext) dayMetric {
	info := ctx.byDay[row.DayKey]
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
		ReadinessComponents: enrichComponents(row.ReadinessComponents, row.DayKey, ctx.byDay),
		Verdict:             verdictOf(info),
		RecoveryBaseline:    recoveryBaselineOf(row.DayKey, ctx.byDay),
		SleepDebtMin:        ctx.sleepDebt(row.DayKey),
		HrvSdnn:             sdnnSummary(row.DayKey, sdnnByDay),
		UpdatedAt:           formatInstant(row.UpdatedAt),
	}
}

type dayReadiness struct {
	status string
	score  *int
	values map[string]*float64
}

type daysContext struct {
	byDay       map[string]dayReadiness
	asleepMins  map[string]int
	hasSleep    map[string]bool
	sleepTarget *int
}

func newDaysContext(rows []store.DayMetric, sleeps []store.SleepMetric, target *int) daysContext {
	ctx := daysContext{
		byDay:       make(map[string]dayReadiness, len(rows)),
		asleepMins:  make(map[string]int, len(sleeps)),
		hasSleep:    make(map[string]bool, len(sleeps)),
		sleepTarget: target,
	}
	for _, row := range rows {
		ctx.byDay[row.DayKey] = readinessOf(row)
	}
	for _, sleep := range sleeps {
		ctx.asleepMins[sleep.DayKey] += sleep.Row.TotalMins
		ctx.hasSleep[sleep.DayKey] = true
	}
	return ctx
}

func readinessOf(row store.DayMetric) dayReadiness {
	info := dayReadiness{score: row.Readiness, values: make(map[string]*float64)}
	if row.ReadinessStatus != nil {
		info.status = *row.ReadinessStatus
	}
	if len(row.ReadinessComponents) == 0 {
		return info
	}
	var decoded struct {
		Status     string `json:"status"`
		Components []struct {
			Name  string   `json:"name"`
			Value *float64 `json:"value"`
		} `json:"components"`
	}
	if err := json.Unmarshal(row.ReadinessComponents, &decoded); err != nil {
		return info
	}
	if info.status == "" {
		info.status = decoded.Status
	}
	for _, comp := range decoded.Components {
		info.values[comp.Name] = comp.Value
	}
	return info
}

func (c daysContext) sleepDebt(dayKey string) *int {
	if c.sleepTarget == nil || !c.hasSleep[dayKey] {
		return nil
	}
	debt := *c.sleepTarget - c.asleepMins[dayKey]
	if debt < 0 {
		debt = 0
	}
	return &debt
}

func verdictOf(info dayReadiness) *string {
	if info.status != readiness.StatusScored || info.score == nil {
		return nil
	}
	verdict := readiness.Verdict(*info.score)
	return &verdict
}

func recoveryBaselineOf(dayKey string, byDay map[string]dayReadiness) recoveryBaselineJSON {
	day, err := health.ParseDay(dayKey)
	if err != nil {
		return recoveryBaselineJSON{}
	}
	sum, nights := 0, 0
	for offset := -recoveryBaselineDays; offset <= -1; offset++ {
		key := formatDay(day.AddDate(0, 0, offset))
		info, ok := byDay[key]
		if !ok || info.status != readiness.StatusScored || info.score == nil {
			continue
		}
		sum += *info.score
		nights++
	}
	out := recoveryBaselineJSON{NightsScored: nights}
	if nights > 0 {
		average := health.RoundHalfUp(float64(sum) / float64(nights))
		out.Average = &average
	}
	return out
}

func enrichComponents(raw json.RawMessage, dayKey string, byDay map[string]dayReadiness) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return raw
	}
	componentsRaw, ok := top["components"]
	if !ok {
		return raw
	}
	var components []map[string]json.RawMessage
	if err := json.Unmarshal(componentsRaw, &components); err != nil {
		return raw
	}
	day, err := health.ParseDay(dayKey)
	if err != nil {
		return raw
	}
	for _, comp := range components {
		name, _ := decodeString(comp["name"])
		value := decodeFloat(comp["value"])
		center := decodeFloat(comp["center"])
		z := decodeFloat(comp["z"])
		var delta *float64
		if value != nil && center != nil {
			v := *value - readiness.CenterInValueUnits(name, *center)
			delta = &v
		}
		series := make([]*float64, series7Days)
		for i := range series7Days {
			key := formatDay(day.AddDate(0, 0, -(series7Days - 1 - i)))
			if info, ok := byDay[key]; ok {
				if v, ok := info.values[name]; ok {
					series[i] = v
				}
			}
		}
		comp["delta"] = marshalOptional(delta)
		comp["effect"] = marshalOptional(contributorEffect(name, z))
		comp["series7"] = marshalJSON(series)
	}
	updated, err := json.Marshal(components)
	if err != nil {
		return raw
	}
	top["components"] = updated
	out, err := json.Marshal(top)
	if err != nil {
		return raw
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

func decodeFloat(raw json.RawMessage) *float64 {
	if len(raw) == 0 {
		return nil
	}
	var out *float64
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func marshalOptional[T any](value *T) json.RawMessage {
	if value == nil {
		return json.RawMessage("null")
	}
	return marshalJSON(*value)
}

func marshalJSON(value any) json.RawMessage {
	out, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage("null")
	}
	return out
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
