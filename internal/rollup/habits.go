package rollup

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/habitage"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	minWornMinutes = 600
	maxHabitSteps  = 250
	minNightHR     = 120
	minNightWindow = 20
	nightWindow    = 30 * time.Minute
	minNightRMSSD  = 5
	maxNightRMSSD  = 200
	habitChunkDays = 7
)

// updateHabits refreshes the habit inputs of the changed days and of the nights
// that began on them, and saves the weeks they feed.
func updateHabits(ctx context.Context, tx *store.Tx, affected *daySet, supported, deleted []time.Time,
	uploaded bool, today time.Time) error {
	if err := tx.DeleteHabitDays(ctx, deleted); err != nil {
		return err
	}
	var days []time.Time
	for _, day := range supported {
		if affected.has(day) || affected.has(day.AddDate(0, 0, -1)) {
			days = append(days, day)
		}
	}
	for len(days) > 0 {
		n := 1
		for n < len(days) && days[n].Before(days[0].AddDate(0, 0, habitChunkDays)) {
			n++
		}
		in, err := tx.ReadHabitInputs(ctx, days[0], days[n-1])
		if err != nil {
			return err
		}
		if err := tx.WriteHabitDays(ctx, habitDays(days[:n], in)); err != nil {
			return err
		}
		days = days[n:]
	}
	changedFrom := today
	if uploaded {
		changedFrom = affected.min()
	}
	return tx.SaveHabitWeeks(ctx, today, changedFrom)
}

// FillHabits computes the habit inputs of every stored day that has none, newest
// first, then saves the current week. Each day is its own transaction, so
// uploads wait for one day at most and a restart goes on where it stopped.
func FillHabits(ctx context.Context, st *store.Store) (filled int, err error) {
	for done := false; !done; {
		if err := st.WithTx(ctx, func(tx *store.Tx) error {
			day, err := tx.NewestDayWithoutHabits(ctx)
			if err != nil {
				return err
			}
			if day == nil {
				done = true
				today := health.DayOf(time.Now())
				return tx.SaveHabitWeeks(ctx, today, today)
			}
			in, err := tx.ReadHabitInputs(ctx, *day, *day)
			if err != nil {
				return err
			}
			return tx.WriteHabitDays(ctx, habitDays([]time.Time{*day}, in))
		}); err != nil {
			return filled, err
		}
		if !done {
			filled++
		}
	}
	return filled, nil
}

func habitDays(days []time.Time, in store.HabitInputs) []store.HabitDay {
	out := make([]store.HabitDay, 0, len(days))
	for _, day := range days {
		out = append(out, habitDay(health.DayOf(day), in))
	}
	return out
}

func habitDay(from time.Time, in store.HabitInputs) store.HabitDay {
	to := from.AddDate(0, 0, 1)
	out := store.HabitDay{DayKey: from, Worn: make([]byte, habitage.WornBitmapBytes)}
	minutes := between(in.Minutes, minuteAt, from, to)
	for _, m := range minutes {
		minute := int(m.At.Sub(from) / time.Minute)
		out.Worn[minute/8] |= 1 << (minute % 8)
	}
	if len(minutes) >= minWornMinutes {
		out.Steps = habitSteps(between(in.Steps, stepAt, from, to))
	}
	main := mainSleep(in.Sleep, from)
	if main == nil || main.EndedAt.Sub(main.StartedAt) < nightFloorMinutes*time.Minute {
		return out
	}
	out.NightLow = nightLow(between(in.Minutes, minuteAt, main.StartedAt, main.EndedAt))
	for _, sample := range between(in.HRV, hrvAt, main.StartedAt, main.EndedAt) {
		if sample.RMSSDMS >= minNightRMSSD && sample.RMSSDMS <= maxNightRMSSD {
			out.NightRMSSDN++
		}
	}
	return out
}

func habitSteps(samples []health.StepSample) *int {
	total, usable := 0, false
	for _, sample := range samples {
		if sample.Steps >= 0 && sample.Steps <= maxHabitSteps {
			total += sample.Steps
			usable = true
		}
	}
	if !usable {
		return nil
	}
	return &total
}

func minuteAt(m store.MinuteHR) time.Time { return m.At }

// nightLow is the lowest mean of any 30 minutes that hold at least 20 readings.
func nightLow(minutes []store.MinuteHR) *float64 {
	if len(minutes) < minNightHR {
		return nil
	}
	var low *float64
	sum, first := 0, 0
	for i, m := range minutes {
		sum += m.BPM
		for m.At.Sub(minutes[first].At) >= nightWindow {
			sum -= minutes[first].BPM
			first++
		}
		if n := i - first + 1; n >= minNightWindow {
			if mean := float64(sum) / float64(n); low == nil || mean < *low {
				low = &mean
			}
		}
	}
	return low
}

func mainSleep(rows []health.SleepRow, day time.Time) *health.SleepRow {
	var main *health.SleepRow
	for i := range rows {
		if rows[i].IsNap || !sameDay(rows[i].DayKey, day) {
			continue
		}
		if main == nil || health.LongerSleep(rows[i], *main) {
			main = &rows[i]
		}
	}
	return main
}
