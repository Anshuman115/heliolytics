package api

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type activityLoads struct {
	params  readiness.Params
	profile store.Profile
	sex     string
	resting map[int]float64
	prior   []activitydetail.LoadWorkout
	rawByID map[string]*float64
}

func (h *metricsHandler) newActivityLoads(ctx context.Context, profile store.Profile, from, to time.Time) (*activityLoads, error) {
	params := readiness.DefaultParams()
	fromDay := health.DayOf(from).AddDate(0, 0, -params.BaselineDays)
	toDay := health.DayOf(to)
	days, err := h.st.ListDays(ctx, formatDay(fromDay), formatDay(toDay))
	if err != nil {
		return nil, err
	}
	resting := make(map[int]float64, len(days))
	for _, day := range days {
		if day.RestingHr == nil {
			continue
		}
		parsed, err := health.ParseDay(day.DayKey)
		if err != nil {
			continue
		}
		resting[readiness.DateKey(parsed)] = *day.RestingHr
	}
	sex := ""
	if profile.Sex != nil {
		sex = *profile.Sex
	}
	out := &activityLoads{
		params: params, profile: profile, sex: sex, resting: resting,
		rawByID: make(map[string]*float64),
	}
	inputs, err := h.st.ServedWorkoutLoadInputs(ctx, from, to)
	if err != nil {
		return nil, err
	}
	out.prior = make([]activitydetail.LoadWorkout, 0, len(inputs))
	for _, input := range inputs {
		raw := out.loadOf(input.StartedAt, input.Samples)
		out.rawByID[input.ID] = raw
		out.prior = append(out.prior, activitydetail.LoadWorkout{StartedAt: input.StartedAt, Load: raw})
	}
	return out, nil
}

func (l *activityLoads) loadOf(workoutStart time.Time, samples []health.HeartRateSample) *float64 {
	day := health.DayOf(workoutStart)
	var currentResting *float64
	if value, ok := l.resting[readiness.DateKey(day)]; ok {
		currentResting = new(value)
	}
	return rollup.WorkoutLoad(day, samples, l.profile.BirthDate, l.sex, l.resting, currentResting, l.params)
}

// figures returns the rounded workout load and usual load. A listed workout
// uses the preloaded load for its id; detail passes its own samples.
func (l *activityLoads) figures(id string, start time.Time, samples []health.HeartRateSample) (*float64, *float64) {
	raw, ok := l.rawByID[id]
	if !ok && len(samples) > 0 {
		raw = l.loadOf(start, samples)
	}
	return round1(raw), round1(activitydetail.LoadUsual(start, l.prior))
}
