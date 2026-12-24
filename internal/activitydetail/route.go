package activitydetail

import (
	"math"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	gapAfter      = 30 * time.Second
	hrReach       = 5 * time.Second
	gapMeters     = 50.0
	reanchorMeter = 3.0
	earthRadiusM  = 6_371_000.0
)

type RoutePoint struct {
	At        time.Time
	Lat, Lng  float64
	HR        *int
	AccM      *int
	DistanceM *int
	Segment   int
}

type RouteSplit struct {
	Km  int  `json:"km"`
	Sec int  `json:"sec"`
	HR  *int `json:"hr"`
}

// FillHeartRate gives each point the nearest sample at most hrReach away. Both
// must be oldest first.
func FillHeartRate(points []RoutePoint, samples []Sample) {
	next := 0
	for i := range points {
		at := points[i].At
		for next+1 < len(samples) && samples[next+1].At.Sub(at).Abs() <= samples[next].At.Sub(at).Abs() {
			next++
		}
		if next < len(samples) && samples[next].At.Sub(at).Abs() <= hrReach {
			points[i].HR = new(samples[next].BPM)
		}
	}
}

func ZoneOf(bpm int, bounds [5]int) int { return zoneFor(float64(bpm), bounds) }

// SegmentRoute numbers each point's segment. points must be oldest first.
func SegmentRoute(points []RoutePoint, pauses []health.Pause, endedAt time.Time) {
	intervals := health.PauseIntervals(pauses, endedAt)
	segment := 0
	for i := range points {
		if i > 0 && routeBreaks(points[i-1], points[i], intervals) {
			segment++
		}
		points[i].Segment = segment
	}
}

func routeBreaks(previous, next RoutePoint, pauses []health.InstantInterval) bool {
	if health.PausedOverlap(pauses, previous.At, next.At) > 0 {
		return true
	}
	moved := greatCircleMeters(previous, next)
	if next.At.Sub(previous.At) > gapAfter && moved > gapMeters {
		return true
	}
	return moved > reanchorMeter && previous.DistanceM != nil && next.DistanceM != nil &&
		*next.DistanceM <= *previous.DistanceM
}

func greatCircleMeters(a, b RoutePoint) float64 {
	const radians = math.Pi / 180
	sinLat := math.Sin((b.Lat - a.Lat) * radians / 2)
	sinLng := math.Sin((b.Lng - a.Lng) * radians / 2)
	h := sinLat*sinLat + math.Cos(a.Lat*radians)*math.Cos(b.Lat*radians)*sinLng*sinLng
	return 2 * earthRadiusM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// RouteSplits times each whole km covered inside segments. points must be
// oldest first and already segmented.
func RouteSplits(points []RoutePoint) []RouteSplit {
	out := []RouteSplit{}
	var previous *RoutePoint
	var elapsed time.Duration
	covered, mark, hrSum, hrCount := 0, 1000, 0, 0
	addHR := func(hr *int) {
		if hr != nil {
			hrSum += *hr
			hrCount++
		}
	}
	for i := range points {
		point := &points[i]
		counted := false
		if point.DistanceM != nil {
			if previous != nil && previous.Segment == point.Segment {
				step := point.At.Sub(previous.At)
				delta := max(0, *point.DistanceM-*previous.DistanceM)
				var used time.Duration
				for covered+delta >= mark {
					if covered+delta == mark {
						addHR(point.HR)
						counted = true
					}
					crossed := time.Duration(float64(step) * float64(mark-covered) / float64(delta))
					split := RouteSplit{Km: mark / 1000, Sec: health.RoundHalfUp((elapsed + crossed - used).Seconds())}
					if hrCount > 0 {
						split.HR = new(health.RoundHalfUp(float64(hrSum) / float64(hrCount)))
					}
					out = append(out, split)
					elapsed, used, hrSum, hrCount = 0, crossed, 0, 0
					mark += 1000
				}
				elapsed += step - used
				covered += delta
			}
			previous = point
		}
		if !counted {
			addHR(point.HR)
		}
	}
	return out
}
