package rollup

import (
	"math"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type EnergyHRMinute struct {
	Minute time.Time
	BPM    int
}

type EnergyWorkout struct {
	Start    time.Time
	End      time.Time
	Calories *int
}

type EnergyPhoneWorkout struct {
	Start time.Time
	End   time.Time
	HR    []EnergyHRMinute
}

type EnergyDayInput struct {
	Day             time.Time
	WeightKg        *float64
	HeightCm        *float64
	BirthDate       *time.Time
	Sex             string
	MaxHR           *int
	Steps           []health.StepSample
	HeartRate       []EnergyHRMinute
	Sleep           []health.SleepRow
	Workouts        []EnergyWorkout
	PhoneWorkouts   []EnergyPhoneWorkout
	DailyRestingHR  []health.DailyHR
	ServedRestingHR []health.DailyHR
}

type EnergyResult struct {
	TotalKcal       int
	MinutesWithData int
	rawTotal        float64
}

// BMR is the Mifflin-St Jeor basal rate with the unset-sex offset.
func BMR(weightKg, heightCm float64, age int, sex string) float64 {
	offset := -78.0
	switch sex {
	case "male":
		offset = 5
	case "female":
		offset = -161
	}
	return 10*weightKg + 6.25*heightCm - 5*float64(age) + offset
}

func NetKcal(met, weightKg float64) float64 {
	net := (met - 1) * 3.5 * weightKg / 200
	if net < 0 {
		return 0
	}
	return net
}

func WalkingMET(steps, age int, weightKg, heightCm float64) float64 {
	if age < 21 {
		age = 21
	}
	if age > 84 {
		age = 84
	}
	heightM := heightCm / 100
	bmi := weightKg / (heightM * heightM)
	c := float64(steps)
	a := float64(age)
	vo2 := -0.4367 + 0.001430*c*c - 0.001455*a*c -
		0.000009012*bmi*c*c + 0.0008086*a*heightCm
	met := vo2 / 3.5
	if met < 1 {
		return 1
	}
	return met
}

func RunningMET(steps int, heightCm float64) float64 {
	v := float64(steps) * 0.45 * heightCm / 100
	return (3.5 + 0.2*v) / 3.5
}

type energyMinute struct {
	steps          int
	hasSteps       bool
	hr             int
	hasHR          bool
	asleep         bool
	workout        *EnergyWorkout
	workoutRate    float64
	workoutOverlap float64
	phone          bool
	phoneHrSum     int
	phoneHrCount   int
}

func EnergyForDay(in EnergyDayInput) *EnergyResult {
	if in.WeightKg == nil || in.HeightCm == nil || in.BirthDate == nil {
		return nil
	}
	age := health.CompletedAge(in.Day, *in.BirthDate)
	if age < 0 {
		return nil
	}
	w, h := *in.WeightKg, *in.HeightCm
	bmr := BMR(w, h, age, in.Sex)
	b := bmr / 1440
	rest := health.RestingHRMedian(in.DailyRestingHR, in.ServedRestingHR, in.Day)
	maxHR := health.MaxHRForDay(in.Day, in.MaxHR, in.BirthDate)

	dayStart := health.DayOf(in.Day)
	dayEnd := dayStart.AddDate(0, 0, 1)
	minutes := make(map[int64]*energyMinute)
	get := func(at time.Time) *energyMinute {
		key := at.Unix()
		if m, ok := minutes[key]; ok {
			return m
		}
		m := &energyMinute{}
		minutes[key] = m
		return m
	}

	for _, s := range in.Steps {
		if s.OutOfRange || s.Steps < 0 || s.Steps > 250 {
			continue
		}
		at := s.At.Truncate(time.Minute)
		if at.Before(dayStart) || !at.Before(dayEnd) {
			continue
		}
		m := get(at)
		m.steps, m.hasSteps = s.Steps, true
	}
	for _, hr := range in.HeartRate {
		at := hr.Minute.Truncate(time.Minute)
		if at.Before(dayStart) || !at.Before(dayEnd) {
			continue
		}
		m := get(at)
		m.hr, m.hasHR = hr.BPM, true
	}
	for _, sleep := range in.Sleep {
		if !sleep.EndedAt.After(sleep.StartedAt) {
			continue
		}
		forEachOverlapMinute(dayStart, dayEnd, sleep.StartedAt, sleep.EndedAt, func(at time.Time, _ time.Duration) {
			get(at).asleep = true
		})
	}
	for i := range in.Workouts {
		workout := &in.Workouts[i]
		if !workout.End.After(workout.Start) {
			continue
		}
		duration := workout.End.Sub(workout.Start).Seconds()
		calories := 0
		if workout.Calories != nil {
			calories = *workout.Calories
		}
		rate := float64(calories) / duration
		forEachOverlapMinute(dayStart, dayEnd, workout.Start, workout.End, func(at time.Time, overlap time.Duration) {
			m := get(at)
			if m.workout == nil || (m.workout.Calories == nil && workout.Calories != nil) {
				m.workout = workout
				m.workoutRate = rate
				m.workoutOverlap = overlap.Seconds()
			}
		})
	}
	for i := range in.PhoneWorkouts {
		workout := &in.PhoneWorkouts[i]
		if !workout.End.After(workout.Start) {
			continue
		}
		forEachOverlapMinute(dayStart, dayEnd, workout.Start, workout.End, func(at time.Time, _ time.Duration) {
			get(at).phone = true
		})
		for _, hr := range workout.HR {
			if hr.Minute.Before(dayStart) || !hr.Minute.Before(dayEnd) ||
				hr.Minute.Before(workout.Start) || !hr.Minute.Before(workout.End) {
				continue
			}
			m := get(hr.Minute.Truncate(time.Minute))
			m.phone = true
			m.phoneHrSum += hr.BPM
			m.phoneHrCount++
		}
	}
	for _, m := range minutes {
		if m.phoneHrCount > 0 {
			m.hr = m.phoneHrSum / m.phoneHrCount
			m.hasHR = true
		}
	}

	if len(minutes) == 0 {
		return nil
	}
	keys := make([]int64, 0, len(minutes))
	for key := range minutes {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	hrRun := make([]bool, len(keys))
	if rest != nil && maxHR != nil && *maxHR > *rest {
		for i := 0; i < len(keys); {
			j := i
			for j < len(keys) {
				if j > i && keys[j]-keys[j-1] != 60 {
					break
				}
				m := minutes[keys[j]]
				if !m.hasHR || health.HRReserveFraction(m.hr, *rest, float64(*maxHR)) < health.HRReserveModerate {
					break
				}
				j++
			}
			if j-i >= 5 {
				for k := i; k < j; k++ {
					hrRun[k] = true
				}
			}
			if j == i {
				i++
			} else {
				i = j
			}
		}
	}

	neighborStep := func(i, delta int) (int, bool) {
		if i+delta < 0 || i+delta >= len(keys) {
			return 0, false
		}
		if keys[i+delta]-keys[i] != 60*int64(delta) {
			return 0, false
		}
		m := minutes[keys[i+delta]]
		if !m.hasSteps {
			return 0, false
		}
		return m.steps, true
	}
	stepRule := func(i, steps int) float64 {
		prevSteps, prevOK := neighborStep(i, -1)
		nextSteps, nextOK := neighborStep(i, 1)
		switch {
		case steps >= 145 && ((prevOK && prevSteps >= 145) || (nextOK && nextSteps >= 145)):
			return b + NetKcal(RunningMET(steps, h), w)
		case steps >= 60:
			return b + NetKcal(WalkingMET(steps, age, w, h), w)
		case steps > 0 || (prevOK && prevSteps > 0) || (nextOK && nextSteps > 0):
			return 1.3 * b
		default:
			return 1.15 * b
		}
	}

	total := 0.0
	for i, key := range keys {
		m := minutes[key]
		steps := 0
		if m.hasSteps {
			steps = m.steps
		}
		awake := !m.asleep
		var value float64
		switch {
		case m.workout != nil:
			value = math.Max(b, m.workoutRate*m.workoutOverlap)
		case m.phone:
			if m.hasHR && rest != nil && maxHR != nil && *maxHR > *rest {
				hrr := health.HRReserveFraction(m.hr, *rest, float64(*maxHR))
				met := 1 + hrr*(35/3.5-1)
				value = b + NetKcal(met, w)
			} else {
				value = stepRule(i, steps)
			}
		case !awake:
			value = 0.95 * b
		default:
			value = stepRule(i, steps)
		}
		if m.workout == nil && !m.phone && awake && steps < 20 && m.hasHR && hrRun[i] &&
			rest != nil && maxHR != nil && *maxHR > *rest {
			hrr := health.HRReserveFraction(m.hr, *rest, float64(*maxHR))
			met := math.Min(6, 1+hrr*(35/3.5-1))
			value = math.Max(value, b+NetKcal(met, w))
		}
		total += value
	}
	return &EnergyResult{
		TotalKcal:       health.RoundHalfUp(total),
		MinutesWithData: len(keys),
		rawTotal:        total,
	}
}

func forEachOverlapMinute(dayStart, dayEnd, start, end time.Time, fn func(time.Time, time.Duration)) {
	if !end.After(dayStart) || !start.Before(dayEnd) {
		return
	}
	first := start.Truncate(time.Minute)
	if first.Before(dayStart) {
		first = dayStart
	}
	last := end.Add(-time.Nanosecond).Truncate(time.Minute)
	dayLast := dayEnd.Add(-time.Minute)
	if last.After(dayLast) {
		last = dayLast
	}
	for at := first; !at.After(last); at = at.Add(time.Minute) {
		from := at
		if start.After(from) {
			from = start
		}
		to := at.Add(time.Minute)
		if end.Before(to) {
			to = end
		}
		fn(at, to.Sub(from))
	}
}
