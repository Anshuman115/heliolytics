package api

import (
	"encoding/json"
	"net/http"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	sdnnWindowDays = 30
	sdnnBandMin7   = 5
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
	DayKey              string          `json:"dayKey"`
	Steps               *int            `json:"steps"`
	AvgHr               *float64        `json:"avgHr"`
	RestingHr           *float64        `json:"restingHr"`
	HrvRmssd            *float64        `json:"hrvRmssd"`
	RespRate            *float64        `json:"respRate"`
	Spo2Avg             *float64        `json:"spo2Avg"`
	Spo2Min             *int            `json:"spo2Min"`
	Spo2SleepAvg        *float64        `json:"spo2SleepAvg"`
	Spo2SleepMin        *int            `json:"spo2SleepMin"`
	Spo2Samples         int             `json:"spo2Samples"`
	StressAvg           *float64        `json:"stressAvg"`
	SkinTempNightC      *float64        `json:"skinTempNightC"`
	SkinTempDeviationC  *float64        `json:"skinTempDeviationC"`
	SleepScore          *int            `json:"sleepScore"`
	SleepMins           *int            `json:"sleepMins"`
	SleepDeepMins       *int            `json:"sleepDeepMins"`
	SleepRemMins        *int            `json:"sleepRemMins"`
	SleepLightMins      *int            `json:"sleepLightMins"`
	SleepWakeMins       *int            `json:"sleepWakeMins"`
	TimeInBedMins       *int            `json:"timeInBedMins"`
	SleepEfficiencyPct  *int            `json:"sleepEfficiencyPct"`
	NapCount            int             `json:"napCount"`
	WorkoutCount        int             `json:"workoutCount"`
	AutoActivityCount   int             `json:"autoActivityCount"`
	WorkoutCalories     *int            `json:"workoutCalories"`
	TrainingLoad        *float64        `json:"trainingLoad"`
	PaiScore            *int            `json:"paiScore"`
	Readiness           *int            `json:"readiness"`
	ReadinessStatus     *string         `json:"readinessStatus"`
	ReadinessBand       *string         `json:"readinessBand"`
	ReadinessComponents json.RawMessage `json:"readinessComponents"`
	HrvSdnn             *hrvSdnnSummary `json:"hrvSdnn"`
	UpdatedAt           string          `json:"updatedAt"`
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
	rows, err := h.st.ListDays(r.Context(), formatDay(from), formatDay(to))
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
	sdnnByDay := make(map[string]store.SdnnDay, len(sdnnDays))
	for _, day := range sdnnDays {
		sdnnByDay[day.DayKey] = day
	}
	out := make([]dayMetric, 0, len(rows))
	for _, row := range rows {
		out = append(out, dayMetricOf(row, sdnnByDay))
	}
	writeJSON(w, http.StatusOK, daysResponse{Days: out})
}

func dayMetricOf(row store.DayMetric, sdnnByDay map[string]store.SdnnDay) dayMetric {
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
		ReadinessComponents: row.ReadinessComponents,
		HrvSdnn:             sdnnSummary(row.DayKey, sdnnByDay),
		UpdatedAt:           formatInstant(row.UpdatedAt),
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
