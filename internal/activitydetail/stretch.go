package activitydetail

import (
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type stretchPoint struct {
	active time.Duration
	metres int
}

// FastestStretches returns, for each of lengths, the least active time over any
// stretch of at least that many metres inside [startedAt, endedAt], or 0 when
// the samples never cover it.
func FastestStretches(samples []TrackSample, pauses []health.Pause, startedAt, endedAt time.Time,
	lengths ...int) []time.Duration {
	points := stretchPoints(samples, health.PauseIntervals(pauses, endedAt), startedAt, endedAt)
	out := make([]time.Duration, len(lengths))
	for i, length := range lengths {
		out[i] = fastestStretch(points, length)
	}
	return out
}

// stretchPoints puts the samples on an active-time axis. Metres gained in no
// active time are dropped, and a sample whose distance decreases is ignored.
func stretchPoints(samples []TrackSample, pauses []health.InstantInterval,
	startedAt, endedAt time.Time) []stretchPoint {
	inside := make([]TrackSample, 0, len(samples))
	for _, sample := range samples {
		if sample.DistanceM != nil && !sample.At.Before(startedAt) && !sample.At.After(endedAt) {
			inside = append(inside, sample)
		}
	}
	slices.SortStableFunc(inside, func(a, b TrackSample) int { return a.At.Compare(b.At) })
	points := make([]stretchPoint, 0, len(inside))
	var point stretchPoint
	var previousAt time.Time
	previousMetres := 0
	for i, sample := range inside {
		if i > 0 {
			if *sample.DistanceM < previousMetres {
				continue
			}
			if active := health.ActiveDuration(pauses, previousAt, sample.At); active > 0 {
				point.active += active
				point.metres += *sample.DistanceM - previousMetres
			}
		}
		previousAt, previousMetres = sample.At, *sample.DistanceM
		points = append(points, point)
	}
	return points
}

// fastestStretch tries every stretch that starts or ends on a sample, which
// includes the fastest one because pace is constant between samples.
func fastestStretch(points []stretchPoint, length int) time.Duration {
	var best time.Duration
	keep := func(took time.Duration) {
		if best == 0 || took < best {
			best = took
		}
	}
	end := 0
	for _, from := range points {
		mark := from.metres + length
		for end < len(points) && points[end].metres < mark {
			end++
		}
		if end == len(points) {
			break
		}
		keep(crossedAt(points[end-1], points[end], mark) - from.active)
	}
	start := 0
	for _, to := range points {
		mark := to.metres - length
		if mark < 0 {
			continue
		}
		for points[start+1].metres <= mark {
			start++
		}
		keep(to.active - crossedAt(points[start], points[start+1], mark))
	}
	return best
}

func crossedAt(a, b stretchPoint, mark int) time.Duration {
	share := float64(mark-a.metres) / float64(b.metres-a.metres)
	return a.active + time.Duration(share*float64(b.active-a.active))
}
