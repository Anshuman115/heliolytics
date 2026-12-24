// Package activitydetail computes activity detail figures from stored inputs.
// It performs no I/O.
package activitydetail

import (
	"math"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type Sample struct {
	At  time.Time
	BPM int
}

type Zone struct {
	Zone int `json:"zone"`
	Sec  int `json:"sec"`
}

type TrackSample struct {
	At        time.Time
	HR        *int
	DistanceM *int
}

type Split struct {
	Km   int  `json:"km"`
	Sec  int  `json:"sec"`
	Zone *int `json:"zone"`
}

type LiftSet struct {
	Kg   *float64
	Reps *int
}

type WorkoutCompare struct {
	ID          string
	DayKey      string
	DurationSec int
	DistanceM   *int
	AvgHR       *int
	Sets        []LiftSet
}

type Compare struct {
	ID            string  `json:"id"`
	DistanceM     *int    `json:"distanceM"`
	PaceDeltaSec  *int    `json:"paceDeltaSec"`
	Label         *string `json:"label"`
	DayKey        string  `json:"dayKey"`
	AvgHrDelta    *int    `json:"avgHrDelta"`
	LiftedKgDelta *int    `json:"liftedKgDelta"`
}

type LoadWorkout struct {
	StartedAt time.Time
	Load      *float64
}

const (
	zoneCount   = 6
	maxDwellSec = 5
	lastDwell   = 1
)

func Bounds(maxHrBpm int, startsPct [5]int) [5]int {
	var out [5]int
	for i, pct := range startsPct {
		out[i] = int(math.Round(float64(maxHrBpm) * float64(pct) / 100))
	}
	return out
}

func zoneFor(bpm float64, bounds [5]int) int {
	zone := 0
	for i, bound := range bounds {
		if bpm >= float64(bound) {
			zone = i + 1
		}
	}
	return zone
}

// Zones is the time in each zone from readings a few seconds apart.
func Zones(samples []Sample, maxHrBpm int, startsPct [5]int) []Zone {
	return zones(samples, maxHrBpm, startsPct, maxDwellSec)
}

// MinuteZones is Zones for one reading a minute, so a reading lasts up to a minute.
func MinuteZones(samples []Sample, maxHrBpm int, startsPct [5]int) []Zone {
	return zones(samples, maxHrBpm, startsPct, 60)
}

func zones(samples []Sample, maxHrBpm int, startsPct [5]int, maxDwell int) []Zone {
	if len(samples) == 0 {
		return []Zone{}
	}
	sorted := append([]Sample(nil), samples...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })
	bounds := Bounds(maxHrBpm, startsPct)
	var seconds [zoneCount]int
	for i, sample := range sorted {
		dwell := lastDwell
		if i+1 < len(sorted) {
			dwell = int(sorted[i+1].At.Sub(sample.At) / time.Second)
			if dwell < 0 {
				dwell = 0
			}
			if dwell > maxDwell {
				dwell = maxDwell
			}
		}
		seconds[zoneFor(float64(sample.BPM), bounds)] += dwell
	}
	out := make([]Zone, zoneCount)
	for i := range zoneCount {
		out[i] = Zone{Zone: i, Sec: seconds[i]}
	}
	return out
}

// Kcal estimates energy with the Keytel heart-rate formula (J Sports Sci 2005),
// as the app does while recording. A sample counts until the next one, at most
// maxDwellSec, minus pauses. samples must be oldest first.
func Kcal(samples []Sample, pauses []health.Pause, endedAt time.Time,
	weightKg float64, age int, sex string) *int {
	if len(samples) == 0 || age < 10 || age > 100 {
		return nil
	}
	var base, perBpm float64
	switch sex {
	case "male":
		base, perBpm = -55.0969+0.1988*weightKg+0.2017*float64(age), 0.6309
	case "female":
		base, perBpm = -20.4022-0.1263*weightKg+0.074*float64(age), 0.4472
	default:
		return nil
	}
	pauseIntervals := health.PauseIntervals(pauses, endedAt)
	kj := 0.0
	for i, sample := range samples {
		until := endedAt
		if i+1 < len(samples) {
			until = samples[i+1].At
		}
		until = health.Earlier(until, sample.At.Add(maxDwellSec*time.Second))
		rate := max(0, base+perBpm*float64(sample.BPM))
		kj += rate * health.ActiveDuration(pauseIntervals, sample.At, until).Minutes()
	}
	return new(health.RoundHalfUp(kj / 4.184))
}

// Splits returns nil when no sample carries a distance. Each split's zone is
// the zone of the mean HR of distance-bearing samples in that split.
func Splits(samples []TrackSample, pauses []health.Pause, startedAt, endedAt time.Time,
	maxHrBpm int, startsPct [5]int) []Split {
	distance := make([]TrackSample, 0, len(samples))
	for _, sample := range samples {
		if sample.DistanceM != nil {
			distance = append(distance, sample)
		}
	}
	if len(distance) == 0 {
		return nil
	}
	sort.SliceStable(distance, func(i, j int) bool { return distance[i].At.Before(distance[j].At) })
	maxDistance := 0
	for _, sample := range distance {
		if *sample.DistanceM > maxDistance {
			maxDistance = *sample.DistanceM
		}
	}
	pauseIntervals := health.PauseIntervals(pauses, endedAt)
	bounds := Bounds(maxHrBpm, startsPct)
	out := make([]Split, 0, maxDistance/1000)
	previousTime := startedAt
	for km := 1; km*1000 <= maxDistance; km++ {
		mark := km * 1000
		markTime := time.Time{}
		found := false
		for _, sample := range distance {
			if *sample.DistanceM >= mark {
				markTime = sample.At
				found = true
				break
			}
		}
		if !found {
			break
		}
		sec := activeSeconds(previousTime, markTime, pauseIntervals)
		var hrSum int
		var hrCount int
		for _, sample := range distance {
			if sample.HR == nil {
				continue
			}
			if sample.At.Before(previousTime) || sample.At.After(markTime) {
				continue
			}
			if km > 1 && !sample.At.After(previousTime) {
				continue
			}
			hrSum += *sample.HR
			hrCount++
		}
		var zone *int
		if hrCount > 0 {
			value := zoneFor(float64(hrSum)/float64(hrCount), bounds)
			zone = &value
		}
		out = append(out, Split{Km: km, Sec: sec, Zone: zone})
		previousTime = markTime
	}
	return out
}

func activeSeconds(from, to time.Time, pauses []health.InstantInterval) int {
	return int(health.ActiveDuration(pauses, from, to) / time.Second)
}

func LiftKg(sets []LiftSet) *float64 {
	total := 0.0
	found := false
	for _, set := range sets {
		if set.Kg == nil || set.Reps == nil {
			continue
		}
		total += *set.Kg * float64(*set.Reps)
		found = true
	}
	if !found {
		return nil
	}
	return &total
}

func CompareWorkouts(current, previous WorkoutCompare) *Compare {
	out := &Compare{
		ID:        previous.ID,
		DistanceM: previous.DistanceM,
		DayKey:    previous.DayKey,
	}
	if current.DistanceM != nil && previous.DistanceM != nil &&
		*current.DistanceM > 0 && *previous.DistanceM > 0 {
		currentPace := float64(current.DurationSec) * 1000 / float64(*current.DistanceM)
		previousPace := float64(previous.DurationSec) * 1000 / float64(*previous.DistanceM)
		delta := int(math.Round(currentPace - previousPace))
		out.PaceDeltaSec = &delta
	}
	if current.AvgHR != nil && previous.AvgHR != nil {
		delta := *current.AvgHR - *previous.AvgHR
		out.AvgHrDelta = &delta
	}
	currentLift := LiftKg(current.Sets)
	previousLift := LiftKg(previous.Sets)
	if currentLift != nil && previousLift != nil {
		delta := int(math.Round(*currentLift - *previousLift))
		out.LiftedKgDelta = &delta
	}
	return out
}

// LoadUsual is the mean load of workouts started in the 30 days before
// startedAt that have a load.
func LoadUsual(startedAt time.Time, workouts []LoadWorkout) *float64 {
	cutoff := startedAt.Add(-30 * 24 * time.Hour)
	sum := 0.0
	count := 0
	for _, workout := range workouts {
		if workout.Load == nil || !workout.StartedAt.Before(startedAt) || workout.StartedAt.Before(cutoff) {
			continue
		}
		sum += *workout.Load
		count++
	}
	if count == 0 {
		return nil
	}
	mean := sum / float64(count)
	return &mean
}
