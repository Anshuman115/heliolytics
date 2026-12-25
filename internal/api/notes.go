package api

import (
	"context"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/notes"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	notesSeriesDays = 180
	napLeadIn       = 10 * time.Minute
	stageAwake      = 7
)

type notesHandler struct {
	st        *store.Store
	now       func() time.Time
	metrics   *metricsHandler
	normal    *yourNormalHandler
	steps     *stepsHandler
	sleepPlan *sleepPlanHandler
}

type notesResponse struct {
	DayKey string            `json:"dayKey"`
	Notes  map[string]string `json:"notes"`
}

func (h *notesHandler) get(w http.ResponseWriter, r *http.Request) {
	now := h.now()
	day, failure := optionalDay(r, now)
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	in := notes.Input{Day: day, Today: health.DayOf(now)}
	if !day.After(in.Today) {
		h.fill(r.Context(), &in, now)
	}
	writeJSON(w, http.StatusOK, notesResponse{DayKey: formatDay(day), Notes: notes.Lines(in)})
}

// fill reads each source on its own. A source that fails leaves its values
// out, so only its lines are missing.
func (h *notesHandler) fill(ctx context.Context, in *notes.Input, now time.Time) {
	sources := []struct {
		name string
		read func(context.Context, *notes.Input) error
	}{
		{"days", h.readDays},
		{"your-normal", h.readNormal},
		{"sdnn", h.readSDNN},
		{"sleep", h.readSleep},
		{"series", h.readSeries},
		{"night-vitals", h.readNightVitals},
		{"breathing", h.readBreathing},
		{"distance", h.readDistance},
		{"on-your-feet", h.readOnYourFeet},
		{"regularity", h.readRegularity},
		{"steps", h.readSteps},
		{"recovery-time", func(ctx context.Context, in *notes.Input) error { return h.readRecoveryTime(ctx, in, now) }},
		{"sleep-plan", func(ctx context.Context, in *notes.Input) error { return h.readSleepPlan(ctx, in, now) }},
		{"morning-summary", h.readMorning},
		{"activities", h.readActivities},
	}
	for _, source := range sources {
		if ctx.Err() != nil {
			return
		}
		if err := source.read(ctx, in); err != nil {
			log.Printf("route=/api/notes source=%s error: %v", source.name, err)
		}
	}
}

func (h *notesHandler) readDays(ctx context.Context, in *notes.Input) error {
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return err
	}
	weekStart := profileWeekStart(in.Day, profile.WeekStart)
	yearFrom, _ := yearTrendBounds(in.Day)
	to := weekStart.AddDate(0, 0, weekSummaryDays-1)
	if to.After(in.Today) {
		to = in.Today
	}
	rows, err := h.st.ListDays(ctx, formatDay(yearFrom), formatDay(to))
	if err != nil {
		return err
	}
	byDay := make(map[string]store.DayMetric, len(rows))
	recorded := make(map[string]store.DayMetric, len(rows))
	for _, row := range rows {
		byDay[row.DayKey] = row
		if !row.StrapOnly {
			recorded[row.DayKey] = row
		}
	}
	keys := windowKeys(in.Day, 0, notesSeriesDays-1)
	slices.Reverse(keys)
	series := func(value func(store.DayMetric) *float64) notes.Series {
		out := make(notes.Series, len(keys))
		for i, key := range keys {
			out[i] = value(byDay[key])
		}
		return out
	}
	in.AvgHR = series(func(d store.DayMetric) *float64 { return round1(d.AvgHr) })
	in.Breath = series(func(d store.DayMetric) *float64 { return round1(d.RespRate) })
	in.HRV = series(func(d store.DayMetric) *float64 { return round1(d.HrvRmssd) })
	in.Load = series(func(d store.DayMetric) *float64 { return round1(d.TrainingLoad) })
	in.Readiness = series(func(d store.DayMetric) *float64 { return intToFloat(d.Readiness) })
	in.RestingHR = series(func(d store.DayMetric) *float64 { return round1(d.RestingHr) })
	in.SleepMins = series(func(d store.DayMetric) *float64 { return intToFloat(d.SleepMins) })
	in.SleepScore = series(func(d store.DayMetric) *float64 { return intToFloat(d.SleepScore) })
	in.SpO2Avg = series(func(d store.DayMetric) *float64 { return round1(d.Spo2Avg) })
	in.Stress = series(func(d store.DayMetric) *float64 { return round1(d.StressAvg) })
	in.SkinTemp = series(func(d store.DayMetric) *float64 { return round2(d.SkinTempDeviationC) })

	day := byDay[formatDay(in.Day)]
	in.Workouts = day.WorkoutCount
	in.SleepWakeMins, in.InBedMins = day.SleepWakeMins, day.TimeInBedMins
	in.RecoveryAverage = recoveryBaselineOf(formatDay(in.Day), byDay).Average

	score := func(key string) *float64 { return intToFloat(byDay[key].Readiness) }
	points, _ := buildYearTrend(yearFrom, in.Day, score, score)
	slices.Reverse(points)
	for _, point := range points {
		in.RecoveryYear = append(in.RecoveryYear, notes.WeekAverage{Avg: point.Avg, Days: point.DaysWithData})
	}

	week := notes.WeekSteps{Elapsed: daysInclusive(weekStart, to)}
	for d := weekStart; !d.After(to); d = d.AddDate(0, 0, 1) {
		row, ok := recorded[formatDay(d)]
		if !ok {
			continue
		}
		week.Recorded++
		if row.Steps != nil {
			week.Steps += *row.Steps
		}
	}
	for offset := 1; offset <= weekSummaryDays; offset++ {
		if row := recorded[formatDay(weekStart.AddDate(0, 0, -offset))]; row.Steps != nil {
			week.LastWeekDays++
			week.LastWeek += *row.Steps
		}
	}
	in.Week = &week
	return nil
}

func (h *notesHandler) readNormal(ctx context.Context, in *notes.Input) error {
	normal, err := h.normal.forDay(ctx, in.Day)
	if err != nil {
		return err
	}
	for _, signal := range normal.Signals {
		band := notes.Band{Low: signal.Low, High: signal.High}
		in.Overnight = append(in.Overnight, notes.Signal{Value: signal.Today, Band: band})
		if signal.ID == "hrv" {
			in.HRVBand = band
		}
	}
	return nil
}

func (h *notesHandler) readSDNN(ctx context.Context, in *notes.Input) error {
	days, err := h.st.ListSdnnDays(ctx, formatDay(in.Day.AddDate(0, 0, -(sdnnWindowDays-1))), formatDay(in.Day))
	if err != nil {
		return err
	}
	byDay := make(map[string]store.SdnnDay, len(days))
	for _, day := range days {
		byDay[day.DayKey] = day
	}
	summary := sdnnSummary(formatDay(in.Day), byDay)
	if summary == nil {
		return nil
	}
	in.SDNNToday, in.SDNNDays = summary.TodayMs, summary.Days30
	in.SDNNWeek = notes.Band{Low: summary.UsualLow7Ms, High: summary.UsualHigh7Ms}
	in.SDNNMonth = notes.Band{Low: summary.UsualLow30Ms, High: summary.UsualHigh30Ms}
	return nil
}

func (h *notesHandler) readSleep(ctx context.Context, in *notes.Input) error {
	sleeps, err := h.st.ListSleep(ctx, formatDay(in.Day), formatDay(in.Day))
	if err != nil {
		return err
	}
	if main := mainSleepMetric(sleeps); main != nil {
		if len(main.Row.Stages) > 0 && !main.Row.StagesTruncated {
			wakes := 0
			for _, stage := range main.Row.Stages {
				if stage.Type == stageAwake {
					wakes++
				}
			}
			in.Wakes = &wakes
		}
		need, err := h.metrics.sleepNeed(ctx)
		if err != nil {
			return err
		}
		factors := sleepScoreOf(formatDay(in.Day), &main.Row, need).Factors
		in.AsleepRating, in.StayingAsleep = noteRating(factors[0].Rating), noteRating(factors[1].Rating)
	}
	var naps []health.SleepRow
	for _, sleep := range sleeps {
		if sleep.Row.IsNap {
			naps = append(naps, sleep.Row)
		}
	}
	// The slot does not say which nap it is for, so a second nap leaves it out.
	if len(naps) != 1 {
		return nil
	}
	in.NapHRDrop, err = h.napDrop(ctx, naps[0])
	return err
}

// napDrop is the mean heart rate of the ten minutes before a nap minus the
// lowest five-minute mean inside it.
func (h *notesHandler) napDrop(ctx context.Context, nap health.SleepRow) (*float64, error) {
	from := nap.StartedAt.Add(-napLeadIn)
	samples, err := h.heartRate(ctx, from, nap.EndedAt)
	if err != nil {
		return nil, err
	}
	split, _ := slices.BinarySearchFunc(samples, nap.StartedAt,
		func(s metricSample, at time.Time) int { return s.at.Compare(at) })
	before, inside := samples[:split], fiveMinuteMeans(samples[split:])
	if len(before) == 0 || len(inside) == 0 {
		return nil, nil
	}
	sum := 0.0
	for _, sample := range before {
		sum += sample.value
	}
	lowest := inside[0].Value
	for _, point := range inside[1:] {
		lowest = min(lowest, point.Value)
	}
	return new(sum/float64(len(before)) - lowest), nil
}

// heartRate returns the minute heart rate the app charts, from inclusive to
// exclusive.
func (h *notesHandler) heartRate(ctx context.Context, from, to time.Time) ([]metricSample, error) {
	days, err := h.st.ListHeartRateSamplesCompact(ctx, formatDay(health.DayOf(from)), formatDay(health.DayOf(to)))
	if err != nil {
		return nil, err
	}
	series := make([]store.SeriesDay, len(days))
	for i, day := range days {
		series[i] = store.SeriesDay{Metric: "hr", CompactDay: day}
	}
	return seriesSamples(series, "hr", from, to), nil
}

func noteRating(rating *string) notes.Rating {
	if rating == nil {
		return notes.Unrated
	}
	switch *rating {
	case sleepRatingHoldingBack:
		return notes.HoldingBack
	case sleepRatingHoldingBackALittle:
		return notes.HoldingBackALittle
	}
	return notes.Fine
}

func (h *notesHandler) readSeries(ctx context.Context, in *notes.Input) error {
	night, err := h.metrics.mainSleepRow(ctx, in.Day)
	if err != nil {
		return err
	}
	next := in.Day.AddDate(0, 0, 1)
	from := in.Day
	if night != nil && night.StartedAt.Before(from) {
		from = health.DayOf(night.StartedAt)
	}
	series, err := h.st.ListHealthSamplesCompact(ctx, formatDay(from), formatDay(in.Day))
	if err != nil {
		return err
	}
	values := func(metric string) []float64 {
		samples := seriesSamples(series, metric, in.Day, next)
		out := make([]float64, len(samples))
		for i, sample := range samples {
			out[i] = sample.value
		}
		return out
	}
	in.DayHRV, in.DayBreath, in.DaySpO2 = values("hrv"), values("resp"), values("spo2")
	if night != nil {
		for _, point := range fiveMinuteMeans(seriesSamples(series, "hrv", night.StartedAt, night.EndedAt)) {
			in.NightHRV = append(in.NightHRV, point.Value)
		}
	}
	return nil
}

func (h *notesHandler) readNightVitals(ctx context.Context, in *notes.Input) error {
	vitals, err := h.metrics.nightVitalsDay(ctx, in.Day)
	if err != nil {
		return err
	}
	if vitals.SleepStart == nil || vitals.SleepEnd == nil {
		return nil
	}
	start, err := time.Parse(time.RFC3339, *vitals.SleepStart)
	if err != nil {
		return err
	}
	end, err := time.Parse(time.RFC3339, *vitals.SleepEnd)
	if err != nil {
		return err
	}
	points := make([]notes.Point, len(vitals.HrSeries))
	for i, point := range vitals.HrSeries {
		at, err := time.Parse(time.RFC3339, point.Ts)
		if err != nil {
			return err
		}
		points[i] = notes.Point{At: at, Value: point.Value}
	}
	in.NightStart, in.NightEnd, in.NightHRMin, in.NightHR = start, end, vitals.HrMin, points
	return nil
}

func (h *notesHandler) readBreathing(ctx context.Context, in *notes.Input) error {
	breathing, err := h.metrics.breathingDay(ctx, in.Day)
	if err != nil {
		return err
	}
	in.BreathingPerHour = breathing.PerHour
	if breathing.Band != nil {
		in.BreathingBand = notes.Band{Low: breathing.Band.Low, High: breathing.Band.High}
	}
	for _, night := range breathing.Nights7 {
		in.BreathingWeek = append(in.BreathingWeek, night.PerHour)
	}
	return nil
}

func (h *notesHandler) readDistance(ctx context.Context, in *notes.Input) error {
	distance, err := h.metrics.distanceDay(ctx, in.Day)
	if err != nil {
		return err
	}
	in.DistanceM = distance.TotalM
	for _, hour := range distance.Hourly {
		in.RouteDistanceM += hour.RouteM
	}
	return nil
}

func (h *notesHandler) readOnYourFeet(ctx context.Context, in *notes.Input) error {
	feet, err := h.metrics.onYourFeetDay(ctx, in.Day)
	if err != nil {
		return err
	}
	in.LongSit = feet.Totals != nil && feet.Totals.LongSit
	return nil
}

func (h *notesHandler) readRegularity(ctx context.Context, in *notes.Input) error {
	regularity, err := h.metrics.regularityDay(ctx, in.Day)
	if err != nil {
		return err
	}
	in.RegularityIndex = regularity.Index
	last := regularity.Nights[len(regularity.Nights)-1]
	// The usual onset comes from a few nights at least, as the index does.
	if regularity.Index == nil || last.Onset == nil || regularity.Usual == nil {
		return nil
	}
	usual, _ := clockMinutes(*regularity.Usual.Onset)
	onset, _ := clockMinutes(*last.Onset)
	in.OnsetShiftMin = new(shortestClockDelta(usual, onset))
	return nil
}

func (h *notesHandler) readSteps(ctx context.Context, in *notes.Input) error {
	steps, err := h.steps.forDay(ctx, in.Day)
	if err != nil {
		return err
	}
	if len(steps.Hourly) == 0 {
		return nil
	}
	total := 0
	for _, hour := range steps.Hourly {
		total += hour
	}
	in.Steps, in.StepsGoal, in.UsualSteps = &total, steps.Goal, steps.UsualByNow
	return nil
}

func (h *notesHandler) readRecoveryTime(ctx context.Context, in *notes.Input, now time.Time) error {
	recovery, err := h.metrics.recoveryTimeDay(ctx, in.Day, now)
	if err != nil {
		return err
	}
	in.RecoveryHoursLeft, in.Recovered = recovery.HoursLeft, recovery.Recovered
	return nil
}

func (h *notesHandler) readSleepPlan(ctx context.Context, in *notes.Input, now time.Time) error {
	if !in.Day.Equal(in.Today) {
		return nil
	}
	plan, err := h.st.GetSleepPlan(ctx)
	if err != nil {
		return err
	}
	if plan == nil {
		in.HasSleepPlan = new(false)
		return nil
	}
	served, err := h.sleepPlan.planResponse(ctx, now)
	if err != nil {
		return err
	}
	in.HasSleepPlan = new(true)
	in.NightsWorn, in.NightsOf = served.NightsWorn.N, served.NightsWorn.Of
	if wake, ok := nextPlanWake(plan, now); ok {
		in.PlanWake = formatClock(wake)
	}
	return nil
}

// nextPlanWake is the first planned wake time after now.
func nextPlanWake(plan *store.SleepPlan, now time.Time) (int, bool) {
	today := health.DayOf(now)
	for offset := range 8 {
		wake, ok := sleepPlanWake(plan, today.AddDate(0, 0, offset))
		if ok && (offset > 0 || wake > clockMinute(now)) {
			return wake, true
		}
	}
	return 0, false
}

func (h *notesHandler) readMorning(ctx context.Context, in *notes.Input) error {
	morning, err := h.sleepPlan.morningSummaryDay(ctx, in.Day)
	if err != nil {
		return err
	}
	need := morning.Plan.TargetMin
	if need == nil {
		need = morning.Plan.SleepNeedMin
	}
	if morning.Plan.Wake == nil || morning.Actual.AsleepMin == nil || need == nil {
		return nil
	}
	in.Morning = &notes.Morning{
		LateMin: morning.Deltas.BedMin, AsleepMin: *morning.Actual.AsleepMin, NeedMin: *need,
	}
	if delta := morning.Deltas.WakeMin; delta != nil {
		in.Morning.EarlyMin = new(-*delta)
	}
	return nil
}

func (h *notesHandler) readActivities(ctx context.Context, in *notes.Input) error {
	served, err := h.st.ListServedActivities(ctx, in.Day, in.Day.AddDate(0, 0, 1))
	if err != nil {
		return err
	}
	for _, activity := range served {
		if !health.DayOf(activity.Row.StartedAt).Equal(in.Day) {
			continue
		}
		out, hard, err := h.noteActivity(ctx, activity)
		if err != nil {
			log.Printf("route=/api/notes source=activity error: %v", err)
			continue
		}
		in.Activities = append(in.Activities, out)
		if hard {
			in.HardRuns++
		}
	}
	return nil
}

// noteActivity reads what the summary page of one activity shows. The second
// result is true for a run with time in zone 4 or 5.
func (h *notesHandler) noteActivity(ctx context.Context, served store.ServedActivity) (notes.Activity, bool, error) {
	out := notes.Activity{ID: served.ID}
	seconds, err := served.DurationSec()
	if err != nil {
		return out, false, err
	}
	out.DurationSec = seconds
	sport := rowSportType(served.Row)
	out.DetectedWalk = served.Row.Kind == health.KindAuto && sport == 3
	run := served.Row.Kind == health.KindWorkout && isRun(served.SportID, sport)

	var zoneSamples []activitydetail.Sample
	var track []activitydetail.TrackSample
	var pauses []health.Pause
	switch {
	case served.Origin == store.ActivityOriginPhone:
		workout, err := h.st.GetFinishedPhoneWorkoutByID(ctx, served.ID)
		if err != nil || workout == nil {
			return out, false, err
		}
		parts, err := parsePhoneDetail(workout)
		if err != nil {
			return out, false, err
		}
		out.Sets = len(parts.sets)
		for _, round := range parts.rounds {
			out.Rounds = append(out.Rounds, notes.Round{Number: round.Round, PeakBPM: round.Bpm})
		}
		pauses = parts.pauses
		zoneSamples, _, track, err = h.metrics.phoneSamples(ctx, served, workout)
		if err != nil {
			return out, false, err
		}
	case run && served.Origin == store.ActivityOriginManual:
		samples, err := h.st.ManualHeartRate(ctx, served)
		if err != nil {
			return out, false, err
		}
		for _, sample := range samples[served.ID] {
			zoneSamples = append(zoneSamples, activitydetail.Sample{At: sample.At, BPM: sample.BPM})
		}
	case run:
		if start, ok := served.StrapWorkoutStart(); ok {
			zoneSamples, _, err = h.metrics.strapHeartRate(ctx, start, served.Row.StartedAt.UTC(), served.Row.EndedAt.UTC())
			if err != nil {
				return out, false, err
			}
		}
	}

	if isMindBody(served.SportID, sport) {
		out.MindBody = true
		// The page charts the strap's minutes and falls back to the phone's.
		samples, err := h.heartRate(ctx, served.Row.StartedAt, served.Row.EndedAt.Add(time.Nanosecond))
		if err != nil {
			return out, false, err
		}
		switch {
		case len(samples) > 0:
			out.StartHR = new(int(samples[0].value))
			out.EndHR = new(int(samples[len(samples)-1].value))
		case len(zoneSamples) > 0:
			out.StartHR = new(zoneSamples[0].BPM)
			out.EndHR = new(zoneSamples[len(zoneSamples)-1].BPM)
		}
	}
	if !run {
		return out, false, nil
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return out, false, err
	}
	maxHR, _, err := resolveMaxHR(ctx, h.st, profile, h.now())
	if err != nil {
		return out, false, err
	}
	for _, split := range activitydetail.Splits(track, pauses, served.Row.StartedAt.UTC(), served.Row.EndedAt.UTC(),
		maxHR, zoneStarts(profile)) {
		out.RunSplitSec = append(out.RunSplitSec, split.Sec)
	}
	zones := activitydetail.Zones(zoneSamples, maxHR, zoneStarts(profile))
	hard := len(zones) > 5 && zones[4].Sec+zones[5].Sec > 0
	return out, hard, nil
}

func isRun(sportID *string, sportType int) bool {
	if sportID != nil {
		return slices.Contains([]string{"run", "trail_run", "treadmill"}, *sportID)
	}
	return slices.Contains([]int{1, 2, 11}, sportType)
}

func isMindBody(sportID *string, sportType int) bool {
	if sportID != nil {
		return slices.Contains([]string{"yoga", "pilates", "stretching", "tai_chi"}, *sportID)
	}
	return slices.Contains([]int{53, 60, 61, 100}, sportType)
}
