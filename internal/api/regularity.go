package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/wear"
)

const (
	regularityWindowNights = 7
	regularitySeriesNights = 30
)

type regularityNight struct {
	DayKey string  `json:"dayKey"`
	Onset  *string `json:"onset"`
	Wake   *string `json:"wake"`
	Score  *int    `json:"score"`
}

type regularityNightScore struct {
	DayKey string `json:"dayKey"`
	Score  *int   `json:"score"`
}

type regularityUsual struct {
	Onset *string `json:"onset"`
	Wake  *string `json:"wake"`
}

type regularityResponse struct {
	DayKey     string                 `json:"dayKey"`
	Index      *int                   `json:"index"`
	NightsUsed int                    `json:"nightsUsed"`
	MinNights  int                    `json:"minNights"`
	Usual      *regularityUsual       `json:"usual"`
	Nights     []regularityNight      `json:"nights"`
	Series30   []regularityNightScore `json:"series30"`
}

// regularity serves the Sleep Regularity Index for the seven completed sleep
// days ending on date, with the seven nights and the thirty-night score strip.
func (h *metricsHandler) regularity(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	today := health.DayOf(h.now())
	seriesStart := day.AddDate(0, 0, -(regularitySeriesNights - 1))
	stateStart := seriesStart.AddDate(0, 0, -1)
	sleepFrom := stateStart.AddDate(0, 0, -1)
	sleepTo := day.AddDate(0, 0, 1)

	sleeps, err := h.st.ListSleep(r.Context(), formatDay(sleepFrom), formatDay(sleepTo))
	if err != nil {
		writeStoreFailure(w, "regularity", err, "")
		return
	}
	wearMinutes, err := h.st.ListWearMinutes(r.Context(), stateStart, day.AddDate(0, 0, 1))
	if err != nil {
		writeStoreFailure(w, "regularity", err, "")
		return
	}

	mainByDay := make(map[string]health.SleepRow)
	for _, metric := range sleeps {
		if metric.Row.IsNap {
			continue
		}
		rowDay := health.DayOf(metric.Row.DayKey)
		if !rowDay.Before(today) {
			continue
		}
		key := formatDay(rowDay)
		existing, ok := mainByDay[key]
		if !ok || metric.Row.TotalMins > existing.TotalMins ||
			(metric.Row.TotalMins == existing.TotalMins && metric.Row.StartedAt.Before(existing.StartedAt)) {
			mainByDay[key] = metric.Row
		}
	}

	states := make(map[string][]health.RegularityState, regularitySeriesNights+1)
	for d := stateStart; !d.After(day); d = d.AddDate(0, 0, 1) {
		if !d.Before(today) {
			continue
		}
		states[formatDay(d)] = make([]health.RegularityState, health.MinutesPerDay)
	}
	for _, minute := range wearMinutes {
		if wear.MinuteState(minute) != wear.StateWorn {
			continue
		}
		d := health.DayOf(minute.At)
		if !d.Before(today) {
			continue
		}
		arr, ok := states[formatDay(d)]
		if !ok {
			continue
		}
		pos := int(minute.At.In(health.IST).Sub(d) / time.Minute)
		if pos >= 0 && pos < len(arr) {
			arr[pos] = health.RegularityAwake
		}
	}
	for _, row := range mainByDay {
		markRegularityAsleep(states, row.StartedAt, row.EndedAt)
	}

	nightly := make(map[string]*int, regularitySeriesNights)
	for d := seriesStart; !d.After(day); d = d.AddDate(0, 0, 1) {
		if !d.Before(today) {
			continue
		}
		previous := states[formatDay(d.AddDate(0, 0, -1))]
		current := states[formatDay(d)]
		if previous == nil || current == nil {
			continue
		}
		nightly[formatDay(d)] = health.RegularityPairScore(previous, current)
	}

	windowStart := day.AddDate(0, 0, -(regularityWindowNights - 1))
	nights := make([]regularityNight, 0, regularityWindowNights)
	indexDays := make([][]health.RegularityState, 0, regularityWindowNights)
	nightsUsed := 0
	for d := windowStart; !d.After(day); d = d.AddDate(0, 0, 1) {
		key := formatDay(d)
		entry := regularityNight{DayKey: key, Score: nightly[key]}
		if row, ok := mainByDay[key]; ok && d.Before(today) {
			onset := clockIST(row.StartedAt)
			wake := clockIST(row.EndedAt)
			entry.Onset = &onset
			entry.Wake = &wake
			nightsUsed++
		}
		nights = append(nights, entry)
		indexDays = append(indexDays, states[key])
	}
	var index *int
	if nightsUsed >= health.RegularityMinNights {
		index = health.RegularityIndex(indexDays)
	}

	series := make([]regularityNightScore, 0, regularitySeriesNights)
	for d := seriesStart; !d.After(day); d = d.AddDate(0, 0, 1) {
		key := formatDay(d)
		series = append(series, regularityNightScore{DayKey: key, Score: nightly[key]})
	}

	onsets := make([]int, 0, regularitySeriesNights)
	wakes := make([]int, 0, regularitySeriesNights)
	for d := seriesStart; !d.After(day); d = d.AddDate(0, 0, 1) {
		row, ok := mainByDay[formatDay(d)]
		if !ok {
			continue
		}
		onsets = append(onsets, clockMinute(row.StartedAt))
		wakes = append(wakes, clockMinute(row.EndedAt))
	}
	var usual *regularityUsual
	if len(onsets) > 0 {
		onsetMinute, onsetOK := health.CircularMedianMinute(onsets)
		wakeMinute, wakeOK := health.CircularMedianMinute(wakes)
		if onsetOK && wakeOK {
			onset, wake := formatClock(onsetMinute), formatClock(wakeMinute)
			usual = &regularityUsual{Onset: &onset, Wake: &wake}
		}
	}

	writeJSON(w, http.StatusOK, regularityResponse{
		DayKey: formatDay(day), Index: index, NightsUsed: nightsUsed,
		MinNights: health.RegularityMinNights, Usual: usual, Nights: nights, Series30: series,
	})
}

func markRegularityAsleep(states map[string][]health.RegularityState, start, end time.Time) {
	if !end.After(start) {
		return
	}
	lastDay := health.DayOf(end.Add(-time.Nanosecond))
	for d := health.DayOf(start); !d.After(lastDay); d = d.AddDate(0, 0, 1) {
		arr, ok := states[formatDay(d)]
		if !ok {
			continue
		}
		dayEnd := d.AddDate(0, 0, 1)
		from, to := start, end
		if from.Before(d) {
			from = d
		}
		if to.After(dayEnd) {
			to = dayEnd
		}
		if !to.After(from) {
			continue
		}
		first := int(from.Sub(d) / time.Minute)
		last := int((to.Sub(d) - time.Nanosecond) / time.Minute)
		if first < 0 {
			first = 0
		}
		if last >= len(arr) {
			last = len(arr) - 1
		}
		for minute := first; minute <= last; minute++ {
			arr[minute] = health.RegularityAsleep
		}
	}
}

func clockIST(at time.Time) string {
	local := at.In(health.IST)
	return fmt.Sprintf("%02d:%02d", local.Hour(), local.Minute())
}

func clockMinute(at time.Time) int {
	local := at.In(health.IST)
	return local.Hour()*60 + local.Minute()
}

func formatClock(minute int) string {
	return fmt.Sprintf("%02d:%02d", minute/60, minute%60)
}
