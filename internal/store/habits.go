package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/fitness"
	"github.com/Anshuman115/heliolytics/internal/habitage"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	sportCoreTraining = 50
	sportStrength     = 52
)

// HabitDay is one day's inputs for the VO2 max and Habit Age estimates. Steps
// and NightLow are nil when the day or the night does not qualify.
type HabitDay struct {
	DayKey      time.Time
	Worn        []byte
	Steps       *int
	NightLow    *float64
	NightRMSSDN int
}

// StrapVO2 is one strap workout with the VO2 max the strap gave it.
type StrapVO2 struct {
	ID        string
	StartedAt time.Time
	SportName string
	Value     float64
}

// MinuteHR is the mean of one minute's valid readings from every heart rate
// source; at one instant a dedicated reading replaces the activity minute's.
type MinuteHR struct {
	At  time.Time
	BPM int
}

type HabitInputs struct {
	Minutes []MinuteHR
	Steps   []health.StepSample
	HRV     []health.HRVSample
	Sleep   []health.SleepRow
}

// ReadHabitInputs reads what the habit rows of [fromDay, toDay] need, from the
// start of the first night on.
func (t *Tx) ReadHabitInputs(ctx context.Context, fromDay, toDay time.Time) (HabitInputs, error) {
	var out HabitInputs
	views, err := listSleepViews(ctx, t.q, fromDay, toDay)
	if err != nil {
		return HabitInputs{}, err
	}
	from, to := fromDay, nextDay(toDay)
	for _, view := range views {
		if view.DeletedAt == nil {
			from = health.Earlier(from, view.Row.StartedAt)
			out.Sleep = append(out.Sleep, view.Row)
		}
	}
	rows, err := t.q.ListMergedMinuteHeartRate(ctx, db.ListMergedMinuteHeartRateParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return HabitInputs{}, err
	}
	for _, r := range rows {
		out.Minutes = append(out.Minutes, MinuteHR{At: r.MinuteAt.Time.UTC(), BPM: int(r.Bpm)})
	}
	if out.Steps, err = listSteps(ctx, t.q, fromDay, to); err != nil {
		return HabitInputs{}, err
	}
	if out.HRV, err = listHRV(ctx, t.q, from, to); err != nil {
		return HabitInputs{}, err
	}
	return out, nil
}

func (t *Tx) WriteHabitDays(ctx context.Context, days []HabitDay) error {
	for _, d := range days {
		low := pgtype.Float8{}
		if d.NightLow != nil {
			low = pgtype.Float8{Float64: *d.NightLow, Valid: true}
		}
		if err := t.q.UpsertHabitDay(ctx, db.UpsertHabitDayParams{
			DayKey: pgDate(d.DayKey), WornMinutes: d.Worn, Steps: int4Ptr(d.Steps),
			NightLowBpm: low, NightRmssdN: int16(d.NightRMSSDN),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) DeleteHabitDays(ctx context.Context, days []time.Time) error {
	if len(days) == 0 {
		return nil
	}
	return t.q.DeleteHabitDays(ctx, pgDates(days))
}

// NewestDayWithoutHabits is the newest stored day that has no habit row yet, nil
// when every day has one.
func (t *Tx) NewestDayWithoutHabits(ctx context.Context) (*time.Time, error) {
	day, err := t.q.NewestDayWithoutHabits(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return dateVal(day), nil
}

// CountDaysWithoutHabits counts the stored days of [from, to] still to be filled.
func (s *Store) CountDaysWithoutHabits(ctx context.Context, from, to time.Time) (int, error) {
	return countDaysWithoutHabits(ctx, s.q, from, to)
}

func countDaysWithoutHabits(ctx context.Context, q *db.Queries, from, to time.Time) (int, error) {
	n, err := q.CountDaysWithoutHabits(ctx, db.CountDaysWithoutHabitsParams{FromDay: pgDate(from), ToDay: pgDate(to)})
	return int(n), err
}

func (s *Store) ListHabitDays(ctx context.Context, from, to time.Time) ([]HabitDay, error) {
	return listHabitDays(ctx, s.q, from, to)
}

func listHabitDays(ctx context.Context, q *db.Queries, from, to time.Time) ([]HabitDay, error) {
	rows, err := q.ListHabitDays(ctx, db.ListHabitDaysParams{FromDay: pgDate(from), ToDay: pgDate(to)})
	if err != nil {
		return nil, err
	}
	out := make([]HabitDay, 0, len(rows))
	for _, r := range rows {
		out = append(out, HabitDay{
			DayKey: dateOf(r.DayKey), Worn: r.WornMinutes, Steps: int4Val(r.Steps),
			NightLow: float8Val(r.NightLowBpm), NightRMSSDN: int(r.NightRmssdN),
		})
	}
	return out, nil
}

// ListStrapVO2 returns the strap workouts started in [from, to) that have a VO2
// max, oldest first. The workout's own value wins over its effect's.
func (s *Store) ListStrapVO2(ctx context.Context, from, to time.Time) ([]StrapVO2, error) {
	served, err := listServedActivities(ctx, s.q, from.Add(-12*time.Hour), to)
	if err != nil {
		return nil, err
	}
	return strapVO2(ctx, s.q, served, from, to)
}

func strapVO2(ctx context.Context, q *db.Queries, served []ServedActivity, from, to time.Time) ([]StrapVO2, error) {
	rows, err := q.ListVO2EffectsBetween(ctx, db.ListVO2EffectsBetweenParams{
		FromAt: tsAt(from), ToAt: tsAt(to.Add(12 * time.Hour)),
	})
	if err != nil {
		return nil, err
	}
	effects := make([]fitness.Effect, 0, len(rows))
	for _, r := range rows {
		effect := fitness.Effect{End: r.EndedAt.Time.UTC()}
		if r.Vo2max.Valid {
			effect.VO2 = float64(r.Vo2max.Float32)
		}
		effects = append(effects, effect)
	}
	starts := make([]time.Time, 0, len(served))
	for _, a := range served {
		if start, ok := a.StrapWorkoutStart(); ok {
			starts = append(starts, start)
		}
	}
	values := fitness.EffectValues(starts, effects)
	out := make([]StrapVO2, 0, len(starts))
	for _, a := range served {
		start, ok := a.StrapWorkoutStart()
		if !ok || start.Before(from) || !start.Before(to) {
			continue
		}
		strap, _ := a.StrapRow()
		value := values[start]
		if strap.VO2MaxRaw != nil && *strap.VO2MaxRaw > 0 {
			value = float64(*strap.VO2MaxRaw)
		}
		if value > 0 {
			out = append(out, StrapVO2{
				ID: a.ID, StartedAt: start, SportName: health.SportName(strap.SportType), Value: value,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b StrapVO2) int { return a.StartedAt.Compare(b.StartedAt) })
	return out, nil
}

// LastValidVO2 is the newest carried VO2 max the strap sent before an instant.
func (s *Store) LastValidVO2(ctx context.Context, before time.Time) (value int, at time.Time, ok bool, err error) {
	row, err := s.q.LatestValidVO2Before(ctx, tsAt(before))
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, time.Time{}, false, nil
	}
	if err != nil {
		return 0, time.Time{}, false, err
	}
	return int(row.LastValidVo2max.Int64), row.EndedAt.Time.UTC(), true, nil
}

// HabitWeek returns the Habit Age of the week that holds day. The current week
// is computed; an earlier one is the saved reply, computed only without one.
func (s *Store) HabitWeek(ctx context.Context, day, today time.Time) (habitage.Reply, error) {
	asOf := habitage.Sunday(day)
	var reply *habitage.Reply
	err := s.WithReadOnlyTx(ctx, func(t *Tx) error {
		var err error
		if asOf.Before(habitage.Sunday(today)) {
			if reply, _, err = t.habitWeekRow(ctx, asOf); err != nil {
				return err
			}
		}
		if reply == nil {
			computed, err := t.computeHabitWeek(ctx, asOf)
			if err != nil {
				return err
			}
			reply = &computed
		}
		earlier, _, err := t.habitWeekRow(ctx, asOf.AddDate(0, 0, -7))
		if err != nil {
			return err
		}
		reply.ChangeFromLastWeek = reply.ChangeSince(earlier)
		return nil
	})
	if err != nil {
		return habitage.Reply{}, err
	}
	return *reply, nil
}

// SaveHabitWeeks saves the current Sunday, and any earlier saved Sunday whose
// window reaches changedFrom and now holds more evidence: its history was still
// arriving when it was saved. Any other earlier Sunday keeps what was shown.
func (t *Tx) SaveHabitWeeks(ctx context.Context, today, changedFrom time.Time) error {
	current := habitage.Sunday(today)
	rows, err := t.q.ListHabitAgeWeeks(ctx, db.ListHabitAgeWeeksParams{
		AfterDay: pgDate(health.DayOf(changedFrom)), ModelVersion: habitage.Version,
	})
	if err != nil {
		return err
	}
	for _, r := range rows {
		asOf := dateOf(r.AsOf)
		if !asOf.Before(current) {
			continue
		}
		reply, err := t.computeHabitWeek(ctx, asOf)
		if err != nil {
			return err
		}
		oldRules := r.ModelVersion != habitage.Version
		switch {
		case reply.Withheld == nil && (oldRules || reply.Coverage.Evidence() > int(r.Evidence)):
			err = t.putHabitWeek(ctx, asOf, reply)
		case oldRules && reply.Withheld != nil && reply.Withheld.Reason != habitage.Preparing:
			err = t.q.DeleteHabitAgeWeek(ctx, pgDate(asOf))
		}
		if err != nil {
			return err
		}
	}
	return t.SaveHabitWeek(ctx, current)
}

// SaveHabitWeek computes and saves one Sunday, or removes it when withheld.
func (t *Tx) SaveHabitWeek(ctx context.Context, asOf time.Time) error {
	reply, err := t.computeHabitWeek(ctx, asOf)
	if err != nil {
		return err
	}
	if reply.Withheld != nil {
		return t.q.DeleteHabitAgeWeek(ctx, pgDate(asOf))
	}
	return t.putHabitWeek(ctx, asOf, reply)
}

// ListHabitWeekDays are the saved Sundays, oldest first.
func (t *Tx) ListHabitWeekDays(ctx context.Context) ([]time.Time, error) {
	rows, err := t.q.ListHabitAgeWeeks(ctx, db.ListHabitAgeWeeksParams{
		AfterDay: pgDate(health.Day(1970, time.January, 1)), ModelVersion: habitage.Version,
	})
	if err != nil {
		return nil, err
	}
	out := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		out = append(out, dateOf(r.AsOf))
	}
	return out, nil
}

func (t *Tx) putHabitWeek(ctx context.Context, asOf time.Time, reply habitage.Reply) error {
	raw, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	return t.q.UpsertHabitAgeWeek(ctx, db.UpsertHabitAgeWeekParams{
		AsOf: pgDate(asOf), ModelVersion: habitage.Version,
		Evidence: int32(reply.Coverage.Evidence()), Reply: raw,
	})
}

func (t *Tx) habitWeekRow(ctx context.Context, asOf time.Time) (*habitage.Reply, int, error) {
	row, err := t.q.GetHabitAgeWeek(ctx, db.GetHabitAgeWeekParams{
		AsOf: pgDate(asOf), ModelVersion: habitage.Version,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var reply habitage.Reply
	if err := json.Unmarshal(row.Reply, &reply); err != nil {
		return nil, 0, err
	}
	return &reply, int(row.Evidence), nil
}

func (t *Tx) computeHabitWeek(ctx context.Context, asOf time.Time) (habitage.Reply, error) {
	profile, err := getProfile(ctx, t.q)
	if err != nil {
		return habitage.Reply{}, err
	}
	person := habitage.Person{Sex: profile.Sex, NotApplicable: profile.VO2NotApplicable()}
	if profile.BirthDate != nil {
		person.Age = new(health.CompletedAge(asOf, *profile.BirthDate))
	}
	history, err := t.habitHistory(ctx, asOf)
	if err != nil {
		return habitage.Reply{}, err
	}
	return habitage.Evaluate(asOf, person, history).Reply(person.Age), nil
}

// VO2NotApplicable reports a state that changes heart rate for reasons other
// than fitness.
func (p Profile) VO2NotApplicable() bool {
	return (p.OnBetaBlockers != nil && *p.OnBetaBlockers) || (p.Pregnant != nil && *p.Pregnant)
}

func (t *Tx) habitHistory(ctx context.Context, asOf time.Time) (habitage.History, error) {
	from, last := habitage.StartOf(asOf), asOf.AddDate(0, 0, -1)
	days, err := listHabitDays(ctx, t.q, from, last)
	if err != nil {
		return habitage.History{}, err
	}
	missing, err := countDaysWithoutHabits(ctx, t.q, from, last)
	if err != nil {
		return habitage.History{}, err
	}
	views, err := listSleepViews(ctx, t.q, from, last)
	if err != nil {
		return habitage.History{}, err
	}
	served, err := listServedActivities(ctx, t.q, from, asOf)
	if err != nil {
		return habitage.History{}, err
	}
	vo2, err := strapVO2(ctx, t.q, served, from, asOf)
	if err != nil {
		return habitage.History{}, err
	}

	out := habitage.History{MissingDays: missing}
	for _, d := range days {
		out.Days = append(out.Days, habitage.Day{Start: d.DayKey, Worn: d.Worn, Steps: d.Steps, NightLow: d.NightLow})
	}
	mains := make(map[time.Time]health.SleepRow)
	for _, view := range views {
		if view.DeletedAt != nil {
			continue
		}
		row := view.Row
		out.Stages = append(out.Stages, stageSpans(row)...)
		if main, ok := mains[row.DayKey]; !row.IsNap && (!ok || health.LongerSleep(row, main)) {
			mains[row.DayKey] = row
		}
	}
	for morning, row := range mains {
		out.Sleeps = append(out.Sleeps, habitage.MainSleep{Morning: morning, Minutes: asleepMinutes(row)})
	}
	for _, w := range vo2 {
		out.VO2 = append(out.VO2, habitage.VO2Workout{Start: w.StartedAt, Value: w.Value})
	}
	for _, a := range served {
		strap, ok := a.StrapRow()
		start, workout := a.StrapWorkoutStart()
		if !ok || !workout || (strap.SportType != sportCoreTraining && strap.SportType != sportStrength) {
			continue
		}
		seconds, err := a.DurationSec()
		if err != nil {
			return habitage.History{}, err
		}
		out.Strength = append(out.Strength, habitage.StrengthWorkout{Start: start, Seconds: seconds})
	}
	return out, nil
}

func asleepMinutes(row health.SleepRow) int {
	if row.TotalMins > 0 {
		return row.TotalMins
	}
	return max(0, int(row.EndedAt.Sub(row.StartedAt)/time.Minute)-row.WakeMins)
}

func stageSpans(row health.SleepRow) []habitage.StageSpan {
	if len(row.Stages) == 0 {
		return []habitage.StageSpan{{From: row.StartedAt, To: row.EndedAt, Asleep: true}}
	}
	out := make([]habitage.StageSpan, 0, len(row.Stages))
	for _, stage := range row.Stages {
		switch stage.Type {
		case 4, 5, 8:
			out = append(out, habitage.StageSpan{From: stage.Start, To: stage.End, Asleep: true})
		case 7:
			out = append(out, habitage.StageSpan{From: stage.Start, To: stage.End})
		}
	}
	return out
}
