package api

import (
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const yourNormalWindowNights = 30

type yourNormalHandler struct {
	st  *store.Store
	now func() time.Time
}

type yourNormalBaseline struct {
	Nights int `json:"nights"`
	Of     int `json:"of"`
}

type yourNormalSignal struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Today         *float64 `json:"today"`
	Low           *float64 `json:"low"`
	High          *float64 `json:"high"`
	PreviousLow   *float64 `json:"previousLow"`
	PreviousHigh  *float64 `json:"previousHigh"`
	NightsCounted int      `json:"nightsCounted"`
	PartialNights int      `json:"partialNights"`
}

type yourNormalResponse struct {
	DayKey   string             `json:"dayKey"`
	Baseline yourNormalBaseline `json:"baseline"`
	Signals  []yourNormalSignal `json:"signals"`
}

type yourNormalSpec struct {
	id    string
	label string
	value func(*store.DayMetric) *float64
	round func(*float64) *float64
}

func yourNormalSpecs() []yourNormalSpec {
	return []yourNormalSpec{
		{id: "hrv", label: "HRV", value: func(day *store.DayMetric) *float64 { return day.HrvRmssd }, round: round1},
		{id: "rhr", label: "Resting HR", value: func(day *store.DayMetric) *float64 { return day.RestingHr }, round: round1},
		{id: "breath", label: "Breath", value: func(day *store.DayMetric) *float64 { return day.RespRate }, round: round1},
		{id: "temp", label: "Skin temperature", value: func(day *store.DayMetric) *float64 { return day.SkinTempDeviationC }, round: round2},
	}
}

func (h *yourNormalHandler) get(w http.ResponseWriter, r *http.Request) {
	day, failure := h.dayParam(r)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	from := day.AddDate(0, 0, -2*yourNormalWindowNights)
	rows, err := h.st.ListDays(r.Context(), formatDay(from), formatDay(day))
	if err != nil {
		writeStoreFailure(w, "your-normal", err, "")
		return
	}
	byDay := make(map[string]*store.DayMetric, len(rows))
	for i := range rows {
		byDay[rows[i].DayKey] = &rows[i]
	}
	mainSleepDays, err := h.st.ListMainSleepDays(r.Context(),
		formatDay(day.AddDate(0, 0, -yourNormalWindowNights)), formatDay(day.AddDate(0, 0, -1)))
	if err != nil {
		writeStoreFailure(w, "your-normal", err, "")
		return
	}
	response := yourNormalResponse{
		DayKey:   formatDay(day),
		Baseline: yourNormalBaseline{Nights: len(mainSleepDays), Of: health.BandMinNights},
		Signals:  make([]yourNormalSignal, 0, 4),
	}
	today := byDay[formatDay(day)]
	mainSleepSet := make(map[string]struct{}, len(mainSleepDays))
	for _, key := range mainSleepDays {
		mainSleepSet[key] = struct{}{}
	}
	currentKeys := windowKeys(day, 1, yourNormalWindowNights)
	previousKeys := windowKeys(day, yourNormalWindowNights+1, 2*yourNormalWindowNights)
	for _, spec := range yourNormalSpecs() {
		signal, present := buildYourNormalSignal(spec, byDay, today, currentKeys, previousKeys, mainSleepSet)
		if present {
			response.Signals = append(response.Signals, signal)
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *yourNormalHandler) dayParam(r *http.Request) (time.Time, *middleware.Error) {
	date, present, failure := singleParam(r.URL.Query(), "date")
	if failure != nil {
		return time.Time{}, failure
	}
	if !present {
		return health.DayOf(h.now()), nil
	}
	return parseDay(date)
}

func windowKeys(day time.Time, firstOffset, lastOffset int) []string {
	keys := make([]string, 0, lastOffset-firstOffset+1)
	for offset := firstOffset; offset <= lastOffset; offset++ {
		keys = append(keys, formatDay(day.AddDate(0, 0, -offset)))
	}
	return keys
}

func buildYourNormalSignal(spec yourNormalSpec, byDay map[string]*store.DayMetric, today *store.DayMetric,
	currentKeys, previousKeys []string, mainSleepDays map[string]struct{}) (yourNormalSignal, bool) {
	var todayValue *float64
	if today != nil {
		todayValue = spec.value(today)
	}
	currentValues := make([]float64, 0, len(currentKeys))
	for _, key := range currentKeys {
		if day := byDay[key]; day != nil {
			if value := spec.value(day); value != nil {
				currentValues = append(currentValues, *value)
			}
		}
	}
	previousValues := make([]float64, 0, len(previousKeys))
	for _, key := range previousKeys {
		if day := byDay[key]; day != nil {
			if value := spec.value(day); value != nil {
				previousValues = append(previousValues, *value)
			}
		}
	}
	if todayValue == nil && len(currentValues) == 0 && len(previousValues) == 0 {
		return yourNormalSignal{}, false
	}
	low, high := health.PercentileBand(currentValues)
	previousLow, previousHigh := health.PercentileBand(previousValues)
	partial := 0
	for key := range mainSleepDays {
		day := byDay[key]
		if day == nil || spec.value(day) == nil {
			partial++
		}
	}
	return yourNormalSignal{
		ID:            spec.id,
		Label:         spec.label,
		Today:         spec.round(todayValue),
		Low:           spec.round(low),
		High:          spec.round(high),
		PreviousLow:   spec.round(previousLow),
		PreviousHigh:  spec.round(previousHigh),
		NightsCounted: len(currentValues),
		PartialNights: partial,
	}, true
}
