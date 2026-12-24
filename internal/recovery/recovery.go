// Package recovery associates 0x3B workout effects with canonical workouts and
// computes recovery windows and heart-rate drop.
package recovery

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// EndSlack is how far an effect's end time may follow a workout's clipped HR
// span end. The strap stamps end_time one second after the summary end.
const EndSlack = 2 * time.Second

// StartWindow is how late after the start it keeps the strap may really begin
// a workout. Its durations, and so its end, count from the real start.
const StartWindow = 120 * time.Second

// Effect is one unflagged workout_effects row with an end time.
type Effect struct {
	EndTime     time.Time
	RecoveryMin *int
}

// Workout is one canonical workout and its linked valid HR sample span.
type Workout struct {
	ID        string
	StartedAt time.Time
	SpanStart time.Time
	SpanEnd   time.Time
	HasSpan   bool
}

// Sample is one valid linked 0x06 heart-rate reading.
type Sample struct {
	At  time.Time
	BPM int
}

// Day is the served recovery-time value for one IST day.
type Day struct {
	DayKey      string
	HoursLeft   *int
	ReadyAt     *time.Time
	WorkoutID   *string
	Recovered   *bool
	WindowHours *int
}

// Associate maps each workout ID to its winning effect: an effect matches when
// exactly one workout starts at or before its end time and its HR span covers
// it, allowing EndSlack past the span end, with the latest end time winning.
func Associate(effects []Effect, workouts []Workout) map[string]Effect {
	out := make(map[string]Effect)
	for _, effect := range effects {
		matched := ""
		count := 0
		for _, workout := range workouts {
			if !workout.HasSpan || workout.StartedAt.After(effect.EndTime) {
				continue
			}
			if effect.EndTime.Before(workout.SpanStart) ||
				effect.EndTime.After(workout.SpanEnd.Add(EndSlack)) {
				continue
			}
			count++
			if count > 1 {
				break
			}
			matched = workout.ID
		}
		if count != 1 {
			continue
		}
		if previous, ok := out[matched]; ok && !effect.EndTime.After(previous.EndTime) {
			continue
		}
		out[matched] = effect
	}
	return out
}

// Compute returns the recovery value for the most recent associated workout on
// day, with readyAt and hoursLeft evaluated at now.
func Compute(day, now time.Time, effects []Effect, workouts []Workout) Day {
	dayStart := health.DayOf(day)
	out := Day{DayKey: dayStart.Format(health.DateLayout)}
	associated := Associate(effects, workouts)
	if len(associated) == 0 {
		return out
	}
	var chosen *Workout
	var effect Effect
	for i := range workouts {
		workout := workouts[i]
		candidate, ok := associated[workout.ID]
		if !ok || !health.DayOf(workout.StartedAt).Equal(dayStart) {
			continue
		}
		if chosen != nil && !workout.StartedAt.After(chosen.StartedAt) {
			continue
		}
		chosen = &workout
		effect = candidate
	}
	if chosen == nil || effect.RecoveryMin == nil {
		return out
	}
	windowHours := WindowHours(*effect.RecoveryMin)
	readyAt := effect.EndTime.Add(time.Duration(*effect.RecoveryMin) * time.Minute)
	hoursLeft, recovered := hoursLeft(readyAt, now)
	workoutID := chosen.ID
	out.WorkoutID = &workoutID
	out.ReadyAt = &readyAt
	out.WindowHours = &windowHours
	out.HoursLeft = &hoursLeft
	out.Recovered = &recovered
	return out
}

// WindowHours is ceil(recovery minutes / 60).
func WindowHours(recoveryMin int) int {
	if recoveryMin <= 0 {
		return 0
	}
	return (recoveryMin + 59) / 60
}

func hoursLeft(readyAt, now time.Time) (int, bool) {
	remaining := readyAt.Sub(now)
	if remaining <= 0 {
		return 0, true
	}
	return int((remaining + time.Hour - 1) / time.Hour), false
}

// HRDrop returns the HR one minute before endTime minus one minute after it,
// each the nearest valid sample within 2 seconds (ties earlier), or nil when
// the before target is outside the sample span or a target has no sample.
func HRDrop(samples []Sample, endTime time.Time) *int {
	if len(samples) == 0 {
		return nil
	}
	first, last := samples[0].At, samples[0].At
	for _, sample := range samples[1:] {
		if sample.At.Before(first) {
			first = sample.At
		}
		if sample.At.After(last) {
			last = sample.At
		}
	}
	beforeTarget := endTime.Add(-time.Minute)
	afterTarget := endTime.Add(time.Minute)
	if beforeTarget.Before(first) || beforeTarget.After(last) {
		return nil
	}
	before, ok := nearestBPM(samples, beforeTarget)
	if !ok {
		return nil
	}
	after, ok := nearestBPM(samples, afterTarget)
	if !ok {
		return nil
	}
	drop := before - after
	return &drop
}

func nearestBPM(samples []Sample, target time.Time) (int, bool) {
	found := false
	var best Sample
	var bestDistance time.Duration
	for _, sample := range samples {
		distance := sample.At.Sub(target)
		if distance < 0 {
			distance = -distance
		}
		if distance > 2*time.Second {
			continue
		}
		if !found || distance < bestDistance ||
			(distance == bestDistance && sample.At.Before(best.At)) {
			best = sample
			bestDistance = distance
			found = true
		}
	}
	if !found {
		return 0, false
	}
	return best.BPM, true
}
