package api

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const weekSummaryDays = 7

type weekSummaryDay struct {
	DayKey      string  `json:"dayKey"`
	Recorded    bool    `json:"recorded"`
	Steps       *int    `json:"steps"`
	GoalMet     *bool   `json:"goalMet"`
	ActiveMin   *int    `json:"activeMin"`
	Workouts    *int    `json:"workouts"`
	AsleepAfter *string `json:"asleepAfter"`
}

type weekSummaryLastWeek struct {
	Steps     *int `json:"steps"`
	ActiveMin *int `json:"activeMin"`
	Workouts  *int `json:"workouts"`
}

type weekSummaryResponse struct {
	WeekStart  string               `json:"weekStart"`
	Days       []weekSummaryDay     `json:"days"`
	LastWeek   *weekSummaryLastWeek `json:"lastWeek"`
	BusiestDay *string              `json:"busiestDay"`
}

func (h *metricsHandler) weekSummary(w http.ResponseWriter, r *http.Request) {
	weekStart, failure := parseWeekStart(r)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	out, err := h.buildWeekSummary(r.Context(), weekStart)
	if err != nil {
		writeStoreFailure(w, "week-summary", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func parseWeekStart(r *http.Request) (time.Time, *middleware.Error) {
	text, present, failure := singleParam(r.URL.Query(), "weekStart")
	if failure != nil {
		return time.Time{}, failure
	}
	if !present {
		return time.Time{}, invalidDate()
	}
	day, failure := parseDay(text)
	if failure != nil {
		return time.Time{}, failure
	}
	if day.Weekday() != time.Monday {
		return time.Time{}, invalidDate()
	}
	return day, nil
}

func (h *metricsHandler) buildWeekSummary(ctx context.Context, weekStart time.Time) (weekSummaryResponse, error) {
	weekEnd := weekStart.AddDate(0, 0, weekSummaryDays-1)
	dataFrom := weekStart.AddDate(0, 0, -weekSummaryDays)

	dayRows, err := h.st.ListDays(ctx, formatDay(dataFrom), formatDay(weekEnd))
	if err != nil {
		return weekSummaryResponse{}, err
	}
	daysByKey := make(map[string]store.DayMetric, len(dayRows))
	for _, row := range dayRows {
		daysByKey[row.DayKey] = row
	}

	activities, err := h.st.ListActivities(ctx, formatDay(dataFrom), formatDay(weekEnd))
	if err != nil {
		return weekSummaryResponse{}, err
	}
	workoutsByDay := make(map[string]int)
	for _, row := range activities {
		if row.Row.Kind == health.KindWorkout {
			workoutsByDay[row.DayKey]++
		}
	}

	sleep, err := h.st.ListSleep(ctx,
		formatDay(dataFrom.AddDate(0, 0, -1)),
		formatDay(weekEnd.AddDate(0, 0, 1)))
	if err != nil {
		return weekSummaryResponse{}, err
	}
	sleepIntervals := make([]health.InstantInterval, 0, len(sleep))
	for _, row := range sleep {
		sleepIntervals = append(sleepIntervals, health.InstantInterval{
			From: row.Row.StartedAt,
			To:   row.Row.EndedAt,
		})
	}
	sleepIntervals = health.MergeIntervals(sleepIntervals)
	mainSleeps := mainSleepByDay(sleep)

	goals, err := h.st.GetGoals(ctx)
	if err != nil {
		return weekSummaryResponse{}, err
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return weekSummaryResponse{}, err
	}

	activeByDay, err := h.activeMinutesByDay(ctx, dataFrom, weekStart.AddDate(0, 0, weekSummaryDays),
		sleepIntervals, profile)
	if err != nil {
		return weekSummaryResponse{}, err
	}

	days := make([]weekSummaryDay, 0, weekSummaryDays)
	for offset := range weekSummaryDays {
		day := weekStart.AddDate(0, 0, offset)
		key := formatDay(day)
		item := weekSummaryDay{DayKey: key}
		if row, ok := daysByKey[key]; ok {
			item.Recorded = true
			item.Steps = row.Steps
			if row.Steps != nil && goals != nil {
				met := *row.Steps >= int(goals.Steps)
				item.GoalMet = &met
			}
			active := activeByDay[key]
			item.ActiveMin = &active
			workouts := workoutsByDay[key]
			item.Workouts = &workouts
			if mainSleep, ok := mainSleeps[formatDay(day.AddDate(0, 0, 1))]; ok {
				onset := mainSleep.Row.StartedAt.In(health.IST).Format("15:04")
				item.AsleepAfter = &onset
			}
		}
		days = append(days, item)
	}

	lastWeek := lastWeekTotals(weekStart, daysByKey, activeByDay, workoutsByDay)
	busiest := busiestDay(days)
	return weekSummaryResponse{
		WeekStart:  formatDay(weekStart),
		Days:       days,
		LastWeek:   lastWeek,
		BusiestDay: busiest,
	}, nil
}

func (h *metricsHandler) activeMinutesByDay(ctx context.Context, from, to time.Time,
	sleep []health.InstantInterval, profile store.Profile) (map[string]int, error) {
	wearMinutes, err := h.st.ListWearMinutes(ctx, from, to)
	if err != nil {
		return nil, err
	}
	stepMinutes, err := h.st.ListStepMinutes(ctx, from, to)
	if err != nil {
		return nil, err
	}
	heartRates, err := h.st.ListIntensityHeartRate(ctx, from, to)
	if err != nil {
		return nil, err
	}
	restingRows, err := h.st.DailyRestingHr(ctx, from.AddDate(0, 0, -90), to.AddDate(0, 0, -1))
	if err != nil {
		return nil, err
	}

	stepsByMinute := make(map[int64]int, len(stepMinutes))
	for _, row := range stepMinutes {
		stepsByMinute[minuteKey(row.At)] = row.Steps
	}
	hrByMinute := make(map[int64]int, len(heartRates))
	for _, row := range heartRates {
		hrByMinute[minuteKey(row.MinuteAt)] = row.BPM
	}
	restByDay := make(map[string]*float64, weekSummaryDays*2)
	maxByDay := make(map[string]*float64, weekSummaryDays*2)
	for day := from; day.Before(to); day = day.AddDate(0, 0, 1) {
		key := formatDay(day)
		restByDay[key] = restingHRMedian(restingRows, day)
		maxByDay[key] = maxHRForDay(day, profile)
	}

	active := make(map[string]int, len(restByDay))
	for _, minute := range wearMinutes {
		if minute.OffWrist || withinSleep(sleep, minute.At) {
			continue
		}
		key := minuteKey(minute.At)
		var hr *int
		if bpm, ok := hrByMinute[key]; ok {
			hr = new(bpm)
		}
		dayKey := formatDay(health.DayOf(minute.At))
		level := health.MinuteIntensity(hr, stepsByMinute[key], restByDay[dayKey], maxByDay[dayKey])
		if level == health.IntensityModerate || level == health.IntensityVigorous {
			active[dayKey]++
		}
	}
	return active, nil
}

func minuteKey(at time.Time) int64 { return at.Unix() / 60 }

func withinSleep(intervals []health.InstantInterval, at time.Time) bool {
	i := sort.Search(len(intervals), func(i int) bool {
		return intervals[i].To.After(at)
	})
	return i < len(intervals) && !intervals[i].From.After(at)
}

func restingHRMedian(rows []store.DailyHRValue, day time.Time) *float64 {
	from := day.AddDate(0, 0, -90)
	values := make([]float64, 0, len(rows))
	for _, row := range rows {
		if !row.Day.Before(from) && row.Day.Before(day) {
			values = append(values, float64(row.BPM))
		}
	}
	if len(values) == 0 {
		return nil
	}
	return new(health.Median(values))
}

func maxHRForDay(day time.Time, profile store.Profile) *float64 {
	if profile.MaxHR != nil {
		return new(float64(*profile.MaxHR))
	}
	if profile.BirthDate != nil {
		if age := health.CompletedAge(day, *profile.BirthDate); age >= 0 {
			return new(208 - 0.7*float64(age))
		}
	}
	return nil
}

func mainSleepByDay(rows []store.SleepMetric) map[string]store.SleepMetric {
	out := make(map[string]store.SleepMetric)
	for _, row := range rows {
		if row.Row.IsNap {
			continue
		}
		prev, ok := out[row.DayKey]
		if !ok || row.Row.TotalMins > prev.Row.TotalMins ||
			(row.Row.TotalMins == prev.Row.TotalMins && row.Row.StartedAt.Before(prev.Row.StartedAt)) {
			out[row.DayKey] = row
		}
	}
	return out
}

func lastWeekTotals(weekStart time.Time, daysByKey map[string]store.DayMetric,
	activeByDay, workoutsByDay map[string]int) *weekSummaryLastWeek {
	hasRecordedDay := false
	hasSteps := false
	stepsTotal, activeTotal, workoutsTotal := 0, 0, 0
	for offset := -weekSummaryDays; offset < 0; offset++ {
		key := formatDay(weekStart.AddDate(0, 0, offset))
		row, ok := daysByKey[key]
		if !ok {
			continue
		}
		hasRecordedDay = true
		if row.Steps != nil {
			stepsTotal += *row.Steps
			hasSteps = true
		}
		activeTotal += activeByDay[key]
		workoutsTotal += workoutsByDay[key]
	}
	if !hasRecordedDay {
		return nil
	}
	out := &weekSummaryLastWeek{
		ActiveMin: new(activeTotal),
		Workouts:  new(workoutsTotal),
	}
	if hasSteps {
		out.Steps = new(stepsTotal)
	}
	return out
}

func busiestDay(days []weekSummaryDay) *string {
	hasBest := false
	bestSteps := 0
	bestKey := ""
	for _, day := range days {
		if day.Steps == nil {
			continue
		}
		if !hasBest || *day.Steps > bestSteps {
			hasBest = true
			bestSteps = *day.Steps
			bestKey = day.DayKey
		}
	}
	if !hasBest {
		return nil
	}
	return new(bestKey)
}
