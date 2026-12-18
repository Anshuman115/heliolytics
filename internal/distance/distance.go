// Package distance derives one IST day of route and strap distance from served
// 0x58 minutes and finished phone workouts.
package distance

import (
	"math"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const TotalsDays = 30

const (
	ClassShort = "short"
	ClassUsual = "usual"
	ClassLong  = "long"
)

type Minute struct {
	At         time.Time
	DistanceCm int
}

type Sample struct {
	TS        time.Time
	DistanceM *int
}

type Pause struct {
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}

type Workout struct {
	ID        string
	StartedAt time.Time
	EndedAt   time.Time
	Pauses    []Pause
	Samples   []Sample
}

type Hour struct {
	Hour   int     `json:"hour"`
	RouteM float64 `json:"routeM"`
	StrapM float64 `json:"strapM"`
}

type Total struct {
	DayKey         string   `json:"dayKey"`
	M              *float64 `json:"m"`
	Classification *string  `json:"classification"`
}

type Day struct {
	DayKey   string
	TotalM   *float64
	Hourly   []Hour
	RouteIDs []string
	Totals30 []Total
}

// Compute derives the requested day and its thirty-day strip from served 0x58
// minutes across the strip and finished phone workouts overlapping it.
func Compute(day time.Time, minutes []Minute, workouts []Workout) Day {
	dayStart := health.DayOf(day)
	rangeStart := dayStart.AddDate(0, 0, -(TotalsDays - 1))
	rangeEnd := dayStart.AddDate(0, 0, 1)
	out := Day{
		DayKey:   dayStart.Format(health.DateLayout),
		Hourly:   []Hour{},
		RouteIDs: []string{},
		Totals30: make([]Total, 0, TotalsDays),
	}

	dayStarts := make([]time.Time, TotalsDays)
	dayIndex := make(map[string]int, TotalsDays)
	for i := range TotalsDays {
		d := rangeStart.AddDate(0, 0, i)
		dayStarts[i] = d
		dayIndex[d.Format(health.DateLayout)] = i
	}

	minutesByDay := make([][]Minute, TotalsDays)
	for _, m := range minutes {
		if idx, ok := dayIndex[health.DayOf(m.At).Format(health.DateLayout)]; ok {
			minutesByDay[idx] = append(minutesByDay[idx], m)
		}
	}

	covered := make(map[int64]struct{})
	routeDay := make([]float64, TotalsDays)
	var routeHour [TotalsDays][24]float64
	var routeHourSet [TotalsDays][24]bool
	routeByWorkout := make([]map[string]float64, TotalsDays)
	for i := range TotalsDays {
		routeByWorkout[i] = make(map[string]float64)
	}

	for _, w := range workouts {
		if w.EndedAt.IsZero() || !w.EndedAt.After(w.StartedAt) {
			continue
		}
		pauses := mergedPauses(w)
		markCovered(covered, w, rangeStart, rangeEnd)
		allocateRoute(w, pauses, rangeStart, rangeEnd, dayIndex, routeDay, &routeHour, &routeHourSet, routeByWorkout)
	}

	for i, ds := range dayStarts {
		var hourlyStrap [24]float64
		var hourHasMinute [24]bool
		dayStrap := 0.0
		for _, m := range minutesByDay[i] {
			hour := m.At.In(health.IST).Hour()
			hourHasMinute[hour] = true
			if _, ok := covered[minuteFloor(m.At).Unix()]; ok {
				continue
			}
			value := float64(m.DistanceCm) / 100
			dayStrap += value
			hourlyStrap[hour] += value
		}
		hasData := len(minutesByDay[i]) > 0 || routeDay[i] > 0
		var total *float64
		if hasData {
			rounded := round2(routeDay[i] + dayStrap)
			total = &rounded
		}
		if i == TotalsDays-1 {
			out.TotalM = total
			for hour := range 24 {
				if !hourHasMinute[hour] && !routeHourSet[i][hour] {
					continue
				}
				out.Hourly = append(out.Hourly, Hour{
					Hour:   hour,
					RouteM: round2(routeHour[i][hour]),
					StrapM: round2(hourlyStrap[hour]),
				})
			}
			ids := make([]string, 0, len(routeByWorkout[i]))
			for id, metres := range routeByWorkout[i] {
				if metres > 0 {
					ids = append(ids, id)
				}
			}
			sort.Strings(ids)
			out.RouteIDs = ids
		}
		out.Totals30 = append(out.Totals30, Total{
			DayKey: ds.Format(health.DateLayout),
			M:      total,
		})
	}

	values := make([]float64, 0, TotalsDays)
	for _, total := range out.Totals30 {
		if total.M != nil {
			values = append(values, *total.M)
		}
	}
	low, high := health.PercentileBandMin(values, health.BandMinNights)
	if low != nil && high != nil {
		for i := range out.Totals30 {
			total := &out.Totals30[i]
			if total.M == nil {
				continue
			}
			class := ClassUsual
			switch {
			case *total.M < *low:
				class = ClassShort
			case *total.M > *high:
				class = ClassLong
			}
			total.Classification = &class
		}
	}
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

func minuteFloor(at time.Time) time.Time { return at.UTC().Truncate(time.Minute) }

func mergedPauses(w Workout) []health.InstantInterval {
	raw := make([]health.InstantInterval, 0, len(w.Pauses))
	for _, p := range w.Pauses {
		end := w.EndedAt
		if p.EndedAt != nil {
			end = *p.EndedAt
		}
		if end.After(p.StartedAt) {
			raw = append(raw, health.InstantInterval{From: p.StartedAt, To: end})
		}
	}
	return health.MergeIntervals(raw)
}

func markCovered(covered map[int64]struct{}, w Workout, rangeStart, rangeEnd time.Time) {
	start := later(w.StartedAt, rangeStart)
	end := earlier(w.EndedAt, rangeEnd)
	if !end.After(start) {
		return
	}
	for m := minuteFloor(start); m.Before(end); m = m.Add(time.Minute) {
		covered[m.Unix()] = struct{}{}
	}
}

func allocateRoute(w Workout, pauses []health.InstantInterval, rangeStart, rangeEnd time.Time,
	dayIndex map[string]int, routeDay []float64, routeHour *[TotalsDays][24]float64,
	routeHourSet *[TotalsDays][24]bool, routeByWorkout []map[string]float64) {
	withDistance := make([]Sample, 0, len(w.Samples))
	for _, sample := range w.Samples {
		if sample.DistanceM != nil {
			withDistance = append(withDistance, sample)
		}
	}
	for i := 0; i+1 < len(withDistance); i++ {
		a, b := withDistance[i], withDistance[i+1]
		delta := *b.DistanceM - *a.DistanceM
		if delta <= 0 {
			continue
		}
		start := later(a.TS, w.StartedAt)
		end := earlier(b.TS, w.EndedAt)
		if !end.After(start) {
			continue
		}
		total := end.Sub(start)
		scanStart := later(start, rangeStart)
		scanEnd := earlier(end, rangeEnd)
		if !scanEnd.After(scanStart) {
			continue
		}
		for m := minuteFloor(scanStart); m.Before(scanEnd); m = m.Add(time.Minute) {
			minuteEnd := m.Add(time.Minute)
			overlapStart := later(start, m)
			overlapEnd := earlier(end, minuteEnd)
			if !overlapEnd.After(overlapStart) {
				continue
			}
			active := overlapEnd.Sub(overlapStart) - pausedOverlap(pauses, overlapStart, overlapEnd)
			if active <= 0 {
				continue
			}
			share := float64(delta) * active.Seconds() / total.Seconds()
			idx, ok := dayIndex[health.DayOf(m).Format(health.DateLayout)]
			if !ok {
				continue
			}
			hour := m.In(health.IST).Hour()
			routeDay[idx] += share
			routeHour[idx][hour] += share
			routeHourSet[idx][hour] = true
			routeByWorkout[idx][w.ID] += share
		}
	}
}

func pausedOverlap(pauses []health.InstantInterval, from, to time.Time) time.Duration {
	var total time.Duration
	for _, p := range pauses {
		if !p.To.After(from) || !p.From.Before(to) {
			continue
		}
		start := later(p.From, from)
		end := earlier(p.To, to)
		if end.After(start) {
			total += end.Sub(start)
		}
	}
	return total
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
