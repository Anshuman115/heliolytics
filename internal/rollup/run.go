package rollup

import (
	"context"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type AutoTrigger struct {
	SessionID  string
	ObservedAt time.Time
}

type RunInput struct {
	TouchedDays       []time.Time
	MutationIntervals []health.InstantInterval
	Auto              *AutoTrigger
}

func Run(ctx context.Context, tx *store.Tx, in RunInput) error {
	return runAt(ctx, tx, in, health.DayOf(time.Now()))
}

func runAt(ctx context.Context, tx *store.Tx, in RunInput, today time.Time) error {
	affected, err := affectedDays(ctx, tx, in)
	if err != nil {
		return err
	}
	if affected.empty() {
		return nil
	}

	_, last, err := tx.CanonicalDayBounds(ctx)
	if err != nil {
		return err
	}
	start := affected.min()
	if last7 := today.AddDate(0, 0, -6); last7.Before(start) {
		start = last7
	}
	end := today
	if latest := affected.max(); latest.After(end) {
		end = latest
	}
	if last != nil && last.After(end) {
		end = *last
	}

	days := calendarRange(start, end)
	supported, err := tx.ListCanonicalDayKeys(ctx, days)
	if err != nil {
		return err
	}
	if len(supported) == 0 {
		deleted, err := tx.NormalizeDailyDomain(ctx, days)
		if err != nil {
			return err
		}
		deleteDays := append(append([]time.Time(nil), days...), deleted...)
		return tx.WriteDailyEnergy(ctx, nilEnergyUpdates(deleteDays))
	}
	if err := tx.EnsureDailyMetricsRows(ctx, supported); err != nil {
		return err
	}

	profile, err := tx.GetProfile(ctx)
	if err != nil {
		return err
	}
	inputs, err := tx.ReadRollupInputs(ctx, start, end)
	if err != nil {
		return err
	}

	params := readiness.DefaultParams()
	history, err := tx.ReadReadinessHistory(ctx, start.AddDate(0, 0, -params.BaselineDays),
		start.AddDate(0, 0, -1))
	if err != nil {
		return err
	}
	nights := make(map[int]readiness.Night, len(history)+len(supported))
	resting := make(map[int]float64, len(history)+len(supported))
	for _, row := range history {
		nights[readiness.DateKey(row.DayKey)] = nightOf(row)
		if row.RestingHR != nil {
			resting[readiness.DateKey(row.DayKey)] = *row.RestingHR
		}
	}
	aggregates := make([]store.DailyAggregate, 0, len(supported))
	for _, day := range supported {
		agg := aggregateDay(day, inputs)
		aggregates = append(aggregates, agg)
		nights[readiness.DateKey(day)] = nightOf(agg)
		if agg.RestingHR != nil {
			resting[readiness.DateKey(day)] = *agg.RestingHR
		}
	}

	loads := computeLoads(supported, inputs.HR, profile, nights, resting, params)
	ready, err := computeReadiness(supported, nights, params)
	if err != nil {
		return err
	}

	if err := tx.WriteDailyAggregates(ctx, aggregates); err != nil {
		return err
	}
	if err := tx.WriteLoad(ctx, loads); err != nil {
		return err
	}
	if err := tx.WriteReadiness(ctx, ready); err != nil {
		return err
	}
	deleted, err := tx.NormalizeDailyDomain(ctx, days)
	if err != nil {
		return err
	}
	if err := writeDailyEnergy(ctx, tx, supported, deleted, profile); err != nil {
		return err
	}
	return updateHabits(ctx, tx, affected, supported, deleted, in.Auto != nil, today)
}

func writeDailyEnergy(ctx context.Context, tx *store.Tx, days, deleted []time.Time,
	profile store.Profile) error {
	updates := make([]store.EnergyUpdate, 0, len(days)+len(deleted))
	if len(days) > 0 {
		from, to := days[0], days[0]
		for _, day := range days[1:] {
			if day.Before(from) {
				from = day
			}
			if day.After(to) {
				to = day
			}
		}
		energyInputs, err := tx.ReadEnergyInputs(ctx, from, to)
		if err != nil {
			return err
		}
		hr := make([]EnergyHRMinute, 0, len(energyInputs.HeartRate))
		for _, row := range energyInputs.HeartRate {
			hr = append(hr, EnergyHRMinute{Minute: row.MinuteAt, BPM: row.BPM})
		}
		workouts := make([]EnergyWorkout, 0, len(energyInputs.Workouts))
		for _, row := range energyInputs.Workouts {
			workouts = append(workouts, EnergyWorkout{
				Start: row.StartedAt, End: row.EndedAt, Calories: row.Calories,
			})
		}
		phoneWorkouts := make([]EnergyPhoneWorkout, 0, len(energyInputs.PhoneWorkouts))
		for _, row := range energyInputs.PhoneWorkouts {
			phoneHR := make([]EnergyHRMinute, 0, len(row.HR))
			for _, hr := range row.HR {
				phoneHR = append(phoneHR, EnergyHRMinute{Minute: hr.At, BPM: hr.BPM})
			}
			phoneWorkouts = append(phoneWorkouts, EnergyPhoneWorkout{
				Start: row.Start, End: row.End, HR: phoneHR,
			})
		}
		for _, day := range days {
			res := EnergyForDay(EnergyDayInput{
				Day:             day,
				WeightKg:        profile.WeightKg,
				HeightCm:        profile.HeightCm,
				BirthDate:       profile.BirthDate,
				Sex:             sexOf(profile),
				MaxHR:           profile.MaxHR,
				Steps:           energyInputs.Steps,
				HeartRate:       hr,
				Sleep:           energyInputs.Sleep,
				Workouts:        workouts,
				PhoneWorkouts:   phoneWorkouts,
				DailyRestingHR:  energyInputs.DailyRestingHR,
				ServedRestingHR: energyInputs.ServedRestingHR,
			})
			update := store.EnergyUpdate{DayKey: day}
			if res != nil {
				update.TotalKcal = new(res.TotalKcal)
				update.MinutesWithData = new(res.MinutesWithData)
			}
			updates = append(updates, update)
		}
	}
	for _, day := range deleted {
		updates = append(updates, store.EnergyUpdate{DayKey: day})
	}
	return tx.WriteDailyEnergy(ctx, updates)
}

func nilEnergyUpdates(days []time.Time) []store.EnergyUpdate {
	updates := make([]store.EnergyUpdate, 0, len(days))
	for _, day := range days {
		updates = append(updates, store.EnergyUpdate{DayKey: day})
	}
	return updates
}

// affectedDays applies the wear, sleep and auto-activity side effects of the
// mutation and returns every day the run must recompute.
func affectedDays(ctx context.Context, tx *store.Tx, in RunInput) (*daySet, error) {
	affected := newDaySet()
	for _, d := range in.TouchedDays {
		affected.add(d)
	}
	intervals := health.MergeIntervals(in.MutationIntervals)
	if from, to, ok := intervalBounds(intervals); ok {
		// Wear compares temperature and activity in the same UTC minute, so
		// the refresh range needs one minute of halo on both edges.
		proxyFrom := from.Add(-time.Minute)
		proxyTo := to.Add(time.Minute)
		proxy, err := tx.RecomputeTemperatureWear(ctx, proxyFrom, proxyTo)
		if err != nil {
			return nil, err
		}
		for _, d := range proxy.Days {
			affected.add(d)
		}
		sleepDays, err := tx.AffectedSleepDays(ctx, proxyFrom, proxyTo)
		if err != nil {
			return nil, err
		}
		for _, d := range sleepDays {
			affected.add(d)
		}
	}
	if in.Auto != nil && len(intervals) > 0 {
		mut, err := replaceAuto(ctx, tx, intervals, *in.Auto)
		if err != nil {
			return nil, err
		}
		for _, d := range mut.Days {
			affected.add(d)
		}
	}
	return affected, nil
}

// computeLoads derives each day's TRIMP and stores it on that day's night, so
// readiness sees the load.
func computeLoads(days []time.Time, hr []health.HeartRateSample, profile store.Profile,
	nights map[int]readiness.Night, resting map[int]float64, p readiness.Params) []store.LoadUpdate {
	loads := make([]store.LoadUpdate, 0, len(days))
	for _, day := range days {
		from := health.DayOf(day)
		var current *float64
		if value, ok := resting[readiness.DateKey(day)]; ok {
			current = new(value)
		}
		value := Load(day, between(hr, hrAt, from, from.AddDate(0, 0, 1)), profile.BirthDate, sexOf(profile), resting, current, p)
		loads = append(loads, store.LoadUpdate{DayKey: day, TRIMP: value})
		night := nights[readiness.DateKey(day)]
		night.TRIMP = value
		nights[readiness.DateKey(day)] = night
	}
	return loads
}

func computeReadiness(days []time.Time, nights map[int]readiness.Night,
	p readiness.Params) ([]store.ReadinessUpdate, error) {
	ready := make([]store.ReadinessUpdate, 0, len(days))
	for _, day := range days {
		res := readiness.Compute(day, nights, p)
		components, err := res.JSON()
		if err != nil {
			return nil, err
		}
		ready = append(ready, store.ReadinessUpdate{
			DayKey:         day,
			Score:          res.Score,
			Components:     components,
			TempDeviationC: res.TempDeviationC,
		})
	}
	return ready, nil
}

func aggregateDay(day time.Time, in store.RollupInputs) store.DailyAggregate {
	from := health.DayOf(day)
	to := from.AddDate(0, 0, 1)

	hr := between(in.HR, hrAt, from, to)
	steps := between(in.Steps, stepAt, from, to)
	stress := between(in.Stress, stressAt, from, to)
	spo2 := between(in.SpO2, spo2At, from, to)
	night := summarizeSleep(in.Sleep, day)
	workouts, autos, calories := activityCounts(byActivityDay(in.Activities, day))

	agg := store.DailyAggregate{
		DayKey:             day,
		Steps:              sumSteps(steps),
		AvgHR:              meanDayHeartRate(hr),
		StressAvg:          meanStress(stress),
		NapCount:           night.naps,
		PAIScore:           paiScore(byPAIDay(in.PAI, day)),
		WorkoutCount:       workouts,
		AutoActivityCount:  autos,
		WorkoutCalories:    calories,
		SleepScore:         night.score,
		SleepMins:          night.asleep,
		SleepDeepMins:      night.deep,
		SleepRemMins:       night.rem,
		SleepLightMins:     night.light,
		SleepWakeMins:      night.wake,
		TimeInBedMins:      night.inBed,
		SleepEfficiencyPct: night.efficiency,
	}
	agg.SpO2Avg, agg.SpO2Min, agg.SpO2N = spo2Summary(spo2)

	if night.quality {
		agg.RestingHR = restingHeartRate(inSpans(in.HR, hrAt, night.union), night.union)
		agg.HRVRMSSDMS = meanNightHRV(inSpans(in.HRV, hrvAt, night.union), night.union)
		agg.RespRate = meanNightResp(inSpans(in.Resp, respAt, night.union))
		agg.SpO2SleepAvg, agg.SpO2SleepMin, _ = spo2Summary(inSpans(in.SpO2, spo2At, night.union))
		agg.SkinTempNightC = meanNightTemp(inSpans(in.Temperatures, tempAt, night.union), night.union)
	}
	return agg
}

func nightOf(a store.DailyAggregate) readiness.Night {
	night := readiness.Night{
		HRV:        a.HRVRMSSDMS,
		SleepingHR: a.RestingHR,
		RespRate:   a.RespRate,
		SkinTempC:  a.SkinTempNightC,
		TRIMP:      a.TRIMP,
	}
	if a.SleepScore != nil {
		night.SleepScore = new(float64(*a.SleepScore))
	}
	return night
}

func sexOf(p store.Profile) string {
	if p.Sex == nil {
		return ""
	}
	return *p.Sex
}

func between[T any](rows []T, at func(T) time.Time, from, to time.Time) []T {
	lo := sort.Search(len(rows), func(i int) bool { return !at(rows[i]).Before(from) })
	hi := sort.Search(len(rows), func(i int) bool { return !at(rows[i]).Before(to) })
	if lo >= hi {
		return nil
	}
	return rows[lo:hi]
}

func inSpans[T any](rows []T, at func(T) time.Time, spans []span) []T {
	out := make([]T, 0, len(rows))
	for _, s := range spans {
		out = append(out, between(rows, at, s.Start, s.End)...)
	}
	return out
}

func byActivityDay(rows []health.ActivityRow, day time.Time) []health.ActivityRow {
	out := make([]health.ActivityRow, 0, 2)
	for _, r := range rows {
		if sameDay(health.DayOf(r.StartedAt), day) {
			out = append(out, r)
		}
	}
	return out
}

func byPAIDay(rows []health.PAIScore, day time.Time) []health.PAIScore {
	out := make([]health.PAIScore, 0, 1)
	for _, r := range rows {
		if sameDay(r.DayKey, day) {
			out = append(out, r)
		}
	}
	return out
}

func hrAt(r health.HeartRateSample) time.Time     { return r.At }
func stepAt(r health.StepSample) time.Time        { return r.At }
func tempAt(r store.TemperatureReadRow) time.Time { return r.At }
func hrvAt(r health.HRVSample) time.Time          { return r.At }
func stressAt(r health.StressSample) time.Time    { return r.At }
func respAt(r health.RespSample) time.Time        { return r.At }
func spo2At(r health.SpO2Sample) time.Time        { return r.At }

func calendarRange(start, end time.Time) []time.Time {
	out := make([]time.Time, 0, 32)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		out = append(out, d)
	}
	return out
}

func intervalBounds(in []health.InstantInterval) (time.Time, time.Time, bool) {
	if len(in) == 0 {
		return time.Time{}, time.Time{}, false
	}
	from, to := in[0].From, in[0].To
	for _, s := range in[1:] {
		if s.From.Before(from) {
			from = s.From
		}
		if s.To.After(to) {
			to = s.To
		}
	}
	return from, to, to.After(from)
}

type daySet struct {
	byKey map[int]time.Time
}

func newDaySet() *daySet { return &daySet{byKey: map[int]time.Time{}} }

func (s *daySet) add(t time.Time) {
	day := health.DayOf(t)
	s.byKey[readiness.DateKey(day)] = day
}

func (s *daySet) empty() bool { return len(s.byKey) == 0 }

func (s *daySet) has(day time.Time) bool {
	_, ok := s.byKey[readiness.DateKey(day)]
	return ok
}

func (s *daySet) min() time.Time {
	var out time.Time
	for _, d := range s.byKey {
		if out.IsZero() || d.Before(out) {
			out = d
		}
	}
	return out
}

func (s *daySet) max() time.Time {
	var out time.Time
	for _, d := range s.byKey {
		if d.After(out) {
			out = d
		}
	}
	return out
}
