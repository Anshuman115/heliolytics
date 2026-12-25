package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	breathingBandWindowNights = 14
	breathingBandMinNights    = 7
	breathingMinAsleepMinutes = 120

	breathingReasonNoNight        = "no_night"
	breathingReasonMultipleNights = "multiple_nights"
	breathingReasonNoMainSleep    = "no_main_sleep"
	breathingReasonTrimmed        = "trimmed"
	breathingReasonShortSleep     = "short_sleep"
)

type breathingBand struct {
	Low  *float64 `json:"low"`
	High *float64 `json:"high"`
}

type breathingNight struct {
	DayKey  string   `json:"dayKey"`
	PerHour *float64 `json:"perHour"`
}

type breathingDayResponse struct {
	DayKey  string           `json:"dayKey"`
	Events  *int             `json:"events"`
	PerHour *float64         `json:"perHour"`
	Band    *breathingBand   `json:"band"`
	Nights7 []breathingNight `json:"nights7"`
	Reason  *string          `json:"reason"`
}

type breathingNightResult struct {
	events  *int
	perHour *float64
	reason  string
}

func breathingForDay(dayKey string, nights []store.BreathingNight, sleeps []store.SleepMetric) breathingNightResult {
	switch len(nights) {
	case 0:
		return breathingNightResult{reason: breathingReasonNoNight}
	case 1:
	default:
		return breathingNightResult{reason: breathingReasonMultipleNights}
	}
	events := nights[0].EventCount
	result := breathingNightResult{events: &events}
	main := mainSleepMetric(sleeps)
	switch {
	case main == nil:
		result.reason = breathingReasonNoMainSleep
	case main.Edited:
		result.reason = breathingReasonTrimmed
	case main.Row.TotalMins < breathingMinAsleepMinutes:
		result.reason = breathingReasonShortSleep
	default:
		perHour := float64(events) * 60 / float64(main.Row.TotalMins)
		result.perHour = &perHour
	}
	return result
}

func (h *metricsHandler) breathing(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	out, err := h.breathingDay(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "breathing", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *metricsHandler) breathingDay(ctx context.Context, day time.Time) (breathingDayResponse, error) {
	from := day.AddDate(0, 0, -breathingBandWindowNights)
	fromText, toText := formatDay(from), formatDay(day)
	nights, err := h.st.ListBreathingNights(ctx, fromText, toText)
	if err != nil {
		return breathingDayResponse{}, err
	}
	sleeps, err := h.st.ListSleep(ctx, fromText, toText)
	if err != nil {
		return breathingDayResponse{}, err
	}
	nightsByDay := make(map[string][]store.BreathingNight, breathingBandWindowNights+1)
	for _, night := range nights {
		nightsByDay[night.DayKey] = append(nightsByDay[night.DayKey], night)
	}
	sleepsByDay := make(map[string][]store.SleepMetric, breathingBandWindowNights+1)
	for _, sleep := range sleeps {
		sleepsByDay[sleep.DayKey] = append(sleepsByDay[sleep.DayKey], sleep)
	}
	results := make(map[string]breathingNightResult, breathingBandWindowNights+1)
	bandValues := make([]float64, 0, breathingBandWindowNights)
	for offset := breathingBandWindowNights; offset >= 0; offset-- {
		key := formatDay(day.AddDate(0, 0, -offset))
		result := breathingForDay(key, nightsByDay[key], sleepsByDay[key])
		results[key] = result
		if offset > 0 && result.perHour != nil {
			bandValues = append(bandValues, *result.perHour)
		}
	}
	var band *breathingBand
	if low, high := health.PercentileBandMin(bandValues, breathingBandMinNights); low != nil && high != nil {
		band = &breathingBand{Low: round1(low), High: round1(high)}
	}
	nights7 := make([]breathingNight, 0, 7)
	for offset := 6; offset >= 0; offset-- {
		key := formatDay(day.AddDate(0, 0, -offset))
		nights7 = append(nights7, breathingNight{DayKey: key, PerHour: round1(results[key].perHour)})
	}
	current := results[toText]
	response := breathingDayResponse{
		DayKey:  toText,
		Events:  current.events,
		PerHour: round1(current.perHour),
		Band:    band,
		Nights7: nights7,
	}
	if current.reason != "" {
		response.Reason = &current.reason
	}
	return response, nil
}
