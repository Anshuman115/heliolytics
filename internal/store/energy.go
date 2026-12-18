package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

// EnergyInputs holds one day-range's served inputs for the calorie model.
type EnergyInputs struct {
	Steps           []health.StepSample
	HeartRate       []HeartRateMinuteMean
	Sleep           []health.SleepRow
	Workouts        []health.ActivityRow
	PhoneWorkouts   []PhoneWorkoutEnergy
	DailyRestingHR  []DailyHRValue
	ServedRestingHR []DailyHRValue
}

// EnergyUpdate stores one derived day; nil total deletes the row.
type EnergyUpdate struct {
	DayKey          time.Time
	TotalKcal       *int
	MinutesWithData *int
}

// EnergyDay is one stored daily_energy row.
type EnergyDay struct {
	DayKey          string
	TotalKcal       int
	MinutesWithData int
}

func (t *Tx) ReadEnergyInputs(ctx context.Context, fromDay, toDay time.Time) (EnergyInputs, error) {
	from := health.DayOf(fromDay)
	to := health.DayOf(toDay).AddDate(0, 0, 1)

	steps, err := listSteps(ctx, t.q, from, to)
	if err != nil {
		return EnergyInputs{}, err
	}
	hr, err := listIntensityHeartRate(ctx, t.q, from, to)
	if err != nil {
		return EnergyInputs{}, err
	}
	views, err := listSleepViewsOverlapping(ctx, t.q, from, to)
	if err != nil {
		return EnergyInputs{}, err
	}
	sleep := make([]health.SleepRow, 0, len(views))
	for _, view := range views {
		if view.DeletedAt == nil {
			sleep = append(sleep, view.Row)
		}
	}
	activityViews, err := listStrapActivityViews(ctx, t.q, from, to)
	if err != nil {
		return EnergyInputs{}, err
	}
	workouts := make([]health.ActivityRow, 0, len(activityViews))
	for _, view := range activityViews {
		if view.Deleted || view.Row.Kind != health.KindWorkout {
			continue
		}
		workouts = append(workouts, view.Row)
	}
	phoneRows, err := t.q.ListFinishedPhoneWorkoutsEnergyRange(ctx, db.ListFinishedPhoneWorkoutsEnergyRangeParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return EnergyInputs{}, err
	}
	phoneIDs := make([]string, 0, len(phoneRows))
	for _, r := range phoneRows {
		phoneIDs = append(phoneIDs, r.ID)
	}
	phoneEdits, err := activityEditsByIDs(ctx, t.q, phoneIDs)
	if err != nil {
		return EnergyInputs{}, err
	}
	phoneWorkouts := make([]PhoneWorkoutEnergy, 0, len(phoneRows))
	phoneIndex := make(map[string]int, len(phoneRows))
	for _, r := range phoneRows {
		edit := phoneEdits[r.ID]
		if edit != nil && edit.DeletedAt != nil {
			continue
		}
		start, end := r.StartedAt.Time, r.EndedAt.Time
		if edit != nil && edit.EditedStart != nil && edit.EditedEnd != nil {
			start, end = *edit.EditedStart, *edit.EditedEnd
		}
		phoneIndex[r.ClientID] = len(phoneWorkouts)
		phoneWorkouts = append(phoneWorkouts, PhoneWorkoutEnergy{
			Start: start, End: end,
		})
	}
	manualRows, err := t.q.ListManualWorkoutsOverlapping(ctx, db.ListManualWorkoutsOverlappingParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return EnergyInputs{}, err
	}
	manualIDs := make([]string, 0, len(manualRows))
	for _, r := range manualRows {
		manualIDs = append(manualIDs, r.ID)
	}
	manualEdits, err := activityEditsByIDs(ctx, t.q, manualIDs)
	if err != nil {
		return EnergyInputs{}, err
	}
	for _, r := range manualRows {
		edit := manualEdits[r.ID]
		if edit != nil && edit.DeletedAt != nil {
			continue
		}
		start, end := r.StartedAt.Time, r.EndedAt.Time
		if edit != nil && edit.EditedStart != nil && edit.EditedEnd != nil {
			start, end = *edit.EditedStart, *edit.EditedEnd
		}
		phoneWorkouts = append(phoneWorkouts, PhoneWorkoutEnergy{Start: start, End: end})
	}
	phoneSamples, err := t.q.ListFinishedPhoneHRSamplesRange(ctx, db.ListFinishedPhoneHRSamplesRangeParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return EnergyInputs{}, err
	}
	for _, r := range phoneSamples {
		if !r.Hr.Valid {
			continue
		}
		if index, ok := phoneIndex[r.ClientID]; ok {
			phoneWorkouts[index].HR = append(phoneWorkouts[index].HR, PhoneHRSample{
				At: r.Ts.Time, BPM: int(r.Hr.Int32),
			})
		}
	}

	restFrom := from.AddDate(0, 0, -90)
	restTo := health.DayOf(toDay).AddDate(0, 0, -1)
	dailyRows, err := t.q.DailyRestingHr(ctx, db.DailyRestingHrParams{
		FromDay: pgDate(restFrom), ToDay: pgDate(restTo),
	})
	if err != nil {
		return EnergyInputs{}, err
	}
	dailyResting := make([]DailyHRValue, 0, len(dailyRows))
	for _, r := range dailyRows {
		dailyResting = append(dailyResting, DailyHRValue{Day: dateOf(r.DayKey), BPM: float64(r.Bpm)})
	}
	servedRows, err := t.q.ListServedRestingHr(ctx, db.ListServedRestingHrParams{
		FromDay: pgDate(restFrom), ToDay: pgDate(restTo),
	})
	if err != nil {
		return EnergyInputs{}, err
	}
	servedResting := make([]DailyHRValue, 0, len(servedRows))
	for _, r := range servedRows {
		servedResting = append(servedResting, DailyHRValue{
			Day: dateOf(r.DayKey), BPM: float64(r.RestingHr.Float32),
		})
	}
	return EnergyInputs{
		Steps:           steps,
		HeartRate:       hr,
		Sleep:           sleep,
		Workouts:        workouts,
		PhoneWorkouts:   phoneWorkouts,
		DailyRestingHR:  dailyResting,
		ServedRestingHR: servedResting,
	}, nil
}

func (t *Tx) WriteDailyEnergy(ctx context.Context, rows []EnergyUpdate) error {
	order := make([]int64, 0, len(rows))
	byKey := make(map[int64]EnergyUpdate, len(rows))
	for _, row := range rows {
		day := health.DayOf(row.DayKey)
		key := day.UnixNano()
		if _, ok := byKey[key]; !ok {
			order = append(order, key)
		}
		row.DayKey = day
		byKey[key] = row
	}
	var upserts db.UpsertDailyEnergyParams
	var deletes []time.Time
	for _, key := range order {
		row := byKey[key]
		if row.TotalKcal == nil || row.MinutesWithData == nil {
			deletes = append(deletes, row.DayKey)
			continue
		}
		upserts.DayKey = append(upserts.DayKey, pgDate(row.DayKey))
		upserts.TotalKcal = append(upserts.TotalKcal, int32(*row.TotalKcal))
		upserts.MinutesWithData = append(upserts.MinutesWithData, int32(*row.MinutesWithData))
	}
	if len(deletes) > 0 {
		if err := t.q.DeleteDailyEnergy(ctx, pgDates(deletes)); err != nil {
			return err
		}
	}
	if len(upserts.DayKey) == 0 {
		return nil
	}
	return t.q.UpsertDailyEnergy(ctx, upserts)
}

func (s *Store) ListDailyEnergy(ctx context.Context, from, to string) ([]EnergyDay, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListDailyEnergy(ctx, db.ListDailyEnergyParams{
		FromDay: pgDate(fromDay), ToDay: pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	out := make([]EnergyDay, 0, len(rows))
	for _, r := range rows {
		out = append(out, EnergyDay{
			DayKey:          dayKeyOf(r.DayKey),
			TotalKcal:       int(r.TotalKcal),
			MinutesWithData: int(r.MinutesWithData),
		})
	}
	return out, nil
}
