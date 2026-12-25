package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/fitness"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	vo2TotalDays   = 30
	vo2Sources     = 5
	vo2NightDays   = 14
	minNightHRVN   = 6
	vo2SourceStrap = "strap_workout"
	vo2SourceLast  = "strap_last_valid"
	vo2SourceOwn   = "profile"
)

var vo2BandLabels = [5]string{"Low", "Fair", "Good", "Great", "Top"}

type vo2Band struct {
	Label string   `json:"label"`
	Low   *float64 `json:"low"`
	High  *float64 `json:"high"`
}

type vo2Scale struct {
	Caption string    `json:"caption"`
	Bands   []vo2Band `json:"bands"`
}

type vo2FitnessAge struct {
	Low  int `json:"low"`
	High int `json:"high"`
}

type vo2Nights struct {
	N  int `json:"n"`
	Of int `json:"of"`
}

type vo2Withheld struct {
	Reason string `json:"reason"`
	Have   *int   `json:"have"`
	Need   *int   `json:"need"`
}

type vo2Profile struct {
	AsOf         string         `json:"asOf"`
	Value        *int           `json:"value"`
	Low          *int           `json:"low"`
	High         *int           `json:"high"`
	Band         *vo2Band       `json:"band"`
	FitnessAge   *vo2FitnessAge `json:"fitnessAge"`
	RestingHRBpm *int           `json:"restingHrBpm"`
	Nights       vo2Nights      `json:"nights"`
	Withheld     *vo2Withheld   `json:"withheld"`
}

type vo2SourceWorkout struct {
	ActivityID string `json:"activityId"`
	DayKey     string `json:"dayKey"`
	Value      int    `json:"value"`
	SportName  string `json:"sportName"`
}

type vo2Day struct {
	DayKey         string  `json:"dayKey"`
	Value          *int    `json:"value"`
	Classification *string `json:"classification"`
}

type vo2MaxResponse struct {
	DayKey     string             `json:"dayKey"`
	Unit       string             `json:"unit"`
	Source     *string            `json:"source"`
	Value      *int               `json:"value"`
	Low        *int               `json:"low"`
	High       *int               `json:"high"`
	ValueDay   *string            `json:"valueDay"`
	ActivityID *string            `json:"activityId"`
	Band       *vo2Band           `json:"band"`
	Scale      *vo2Scale          `json:"scale"`
	Profile    vo2Profile         `json:"profile"`
	Sources    []vo2SourceWorkout `json:"sources"`
	Totals30   []vo2Day           `json:"totals30"`
}

func (h *metricsHandler) vo2max(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	ctx, dayEnd := r.Context(), day.AddDate(0, 0, 1)
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		writeStoreFailure(w, "vo2 max", err, "")
		return
	}
	anchor := profileWeekStart(day, profile.WeekStart)
	habitDays, err := h.st.ListHabitDays(ctx, anchor.AddDate(0, 0, 1-vo2NightDays), anchor)
	if err != nil {
		writeStoreFailure(w, "vo2 max", err, "")
		return
	}
	missing, err := h.st.CountDaysWithoutHabits(ctx, anchor.AddDate(0, 0, 1-vo2NightDays), anchor)
	if err != nil {
		writeStoreFailure(w, "vo2 max", err, "")
		return
	}
	workouts, err := h.st.ListStrapVO2(ctx, health.Day(1970, time.January, 1), dayEnd)
	if err != nil {
		writeStoreFailure(w, "vo2 max", err, "")
		return
	}

	estimate, unrounded := vo2Estimate(profile, anchor, habitDays, missing > 0)
	out := vo2MaxResponse{
		DayKey: formatDay(day), Unit: "ml/kg/min",
		Profile: estimate, Sources: []vo2SourceWorkout{}, Totals30: vo2Totals(day, workouts),
	}
	for i := len(workouts) - 1; i >= 0 && len(out.Sources) < vo2Sources; i-- {
		workout := workouts[i]
		out.Sources = append(out.Sources, vo2SourceWorkout{
			ActivityID: workout.ID, DayKey: formatDay(health.DayOf(workout.StartedAt)),
			Value: health.RoundHalfUp(workout.Value), SportName: workout.SportName,
		})
	}

	var value float64
	if len(out.Sources) > 0 {
		value = workouts[len(workouts)-1].Value
		out.Source = new(vo2SourceStrap)
		out.ValueDay, out.ActivityID = &out.Sources[0].DayKey, &out.Sources[0].ActivityID
	} else {
		last, at, ok, err := h.st.LastValidVO2(ctx, dayEnd)
		if err != nil {
			writeStoreFailure(w, "vo2 max", err, "")
			return
		}
		switch {
		case ok:
			value = float64(last)
			out.Source, out.ValueDay = new(vo2SourceLast), new(formatDay(health.DayOf(at)))
		case estimate.Value != nil:
			value = unrounded
			out.Source, out.ValueDay = new(vo2SourceOwn), &out.Profile.AsOf
			out.Low, out.High = estimate.Low, estimate.High
		}
	}
	if out.Source != nil {
		out.Value = new(health.RoundHalfUp(value))
	}
	if cuts, caption, ok := vo2Cuts(profile, day); ok {
		out.Scale = &vo2Scale{Caption: caption, Bands: vo2Bands(cuts)}
		if out.Source != nil {
			out.Band = &out.Scale.Bands[cuts.Band(value)]
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// vo2Estimate is the profile estimate of the week that starts at anchor, with
// its unrounded value.
func vo2Estimate(p store.Profile, anchor time.Time, days []store.HabitDay,
	preparing bool) (vo2Profile, float64) {
	nights := make([]fitness.Night, 0, len(days))
	for _, d := range days {
		if d.NightLow != nil && d.NightRMSSDN >= minNightHRVN {
			nights = append(nights, fitness.Night{Morning: d.DayKey, BPM: *d.NightLow})
		}
	}
	resting, used := fitness.RecentRestingHR(anchor, nights)
	out := vo2Profile{AsOf: formatDay(anchor), Nights: vo2Nights{N: used, Of: fitness.MinNights}}
	if reason := vo2Gate(p, anchor); reason != "" {
		out.Withheld = &vo2Withheld{Reason: reason}
		return out, 0
	}
	if preparing {
		out.Withheld = &vo2Withheld{Reason: "preparing"}
		return out, 0
	}
	if used < fitness.MinNights {
		out.Withheld = &vo2Withheld{Reason: "not_enough_nights", Have: &used, Need: new(fitness.MinNights)}
		return out, 0
	}
	age := health.CompletedAge(anchor, *p.BirthDate)
	value := fitness.ProfileVO2(age, *p.Sex, *p.WeightKg, *p.HeightCm, resting, *p.ActivityLevel)
	low, high := fitness.ProfileRange(value)
	ageLow, ageHigh := fitness.FitnessAge(value, *p.Sex)
	cuts := fitness.CutsFor(age, *p.Sex)
	out.Value, out.Low, out.High = new(health.RoundHalfUp(value)), &low, &high
	out.Band = &vo2Bands(cuts)[cuts.Band(value)]
	out.FitnessAge = &vo2FitnessAge{Low: ageLow, High: ageHigh}
	out.RestingHRBpm = new(health.RoundHalfUp(resting))
	return out, value
}

// vo2Gate is the first profile answer the estimate still needs, empty when it
// has them all.
func vo2Gate(p store.Profile, anchor time.Time) string {
	switch {
	case p.BirthDate == nil:
		return "needs_birth_date"
	case !vo2AgeCovered(health.CompletedAge(anchor, *p.BirthDate)):
		return "age_out_of_range"
	case p.Sex == nil:
		return "needs_sex"
	case p.HeightCm == nil || p.WeightKg == nil:
		return "needs_body"
	case p.BodyConfirmedAt == nil || anchor.Sub(*p.BodyConfirmedAt) > fitness.BodyFreshFor:
		return "confirm_body"
	case p.ActivityLevel == nil:
		return "needs_activity"
	case p.ActivityAnsweredAt == nil || anchor.Sub(*p.ActivityAnsweredAt) > fitness.ActivityFreshFor:
		return "confirm_activity"
	case p.VO2NotApplicable():
		return "not_applicable"
	}
	return ""
}

func vo2AgeCovered(age int) bool { return age >= fitness.MinAge && age <= fitness.MaxAge }

func vo2Cuts(p store.Profile, day time.Time) (fitness.Cuts, string, bool) {
	if p.BirthDate == nil || p.Sex == nil {
		return fitness.Cuts{}, "", false
	}
	age := health.CompletedAge(day, *p.BirthDate)
	if !vo2AgeCovered(age) {
		return fitness.Cuts{}, "", false
	}
	group := "WOMEN"
	if *p.Sex == "male" {
		group = "MEN"
	}
	decade := age / 10 * 10
	return fitness.CutsFor(age, *p.Sex), fmt.Sprintf("FOR %s %d–%d", group, decade, decade+9), true
}

func vo2Bands(c fitness.Cuts) []vo2Band {
	edges := []*float64{nil, &c.P30, &c.P50, &c.P70, &c.P90, nil}
	out := make([]vo2Band, len(vo2BandLabels))
	for i, label := range vo2BandLabels {
		out[i] = vo2Band{Label: label, Low: edges[i], High: edges[i+1]}
	}
	return out
}

// vo2Totals is the last strap workout value on each of the 30 days to day.
func vo2Totals(day time.Time, workouts []store.StrapVO2) []vo2Day {
	out := make([]vo2Day, 0, vo2TotalDays)
	next := 0
	var value *int
	for d := day.AddDate(0, 0, 1-vo2TotalDays); !d.After(day); d = d.AddDate(0, 0, 1) {
		row, kind := vo2Day{DayKey: formatDay(d)}, "carried"
		for ; next < len(workouts) && workouts[next].StartedAt.Before(d.AddDate(0, 0, 1)); next++ {
			value = new(health.RoundHalfUp(workouts[next].Value))
			if !workouts[next].StartedAt.Before(d) {
				kind = "new"
			}
		}
		if value != nil {
			row.Value, row.Classification = value, &kind
		}
		out = append(out, row)
	}
	return out
}

func profileWeekStart(day time.Time, start *string) time.Time {
	first := time.Monday
	if start != nil {
		switch *start {
		case "sunday":
			first = time.Sunday
		case "saturday":
			first = time.Saturday
		}
	}
	return day.AddDate(0, 0, -(int(day.Weekday()-first)+7)%7)
}
