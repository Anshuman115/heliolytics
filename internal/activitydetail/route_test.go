package activitydetail

import (
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// metersNorth is a position the given distance north of the origin.
func routeAt(sec float64, metersNorth float64, distanceM, hr int) RoutePoint {
	const metersPerDegree = 111_194.9
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	point := RoutePoint{
		At:  start.Add(time.Duration(sec * float64(time.Second))),
		Lat: 12.97 + metersNorth/metersPerDegree, Lng: 77.59,
	}
	if distanceM >= 0 {
		point.DistanceM = &distanceM
	}
	if hr > 0 {
		point.HR = &hr
	}
	return point
}

func TestSegmentRoute(t *testing.T) {
	start := routeAt(0, 0, 0, 0).At
	paused := []health.Pause{{StartedAt: start.Add(2 * time.Second), EndedAt: new(start.Add(4 * time.Second))}}
	cases := []struct {
		name   string
		next   RoutePoint
		pauses []health.Pause
		breaks bool
	}{
		{"steady", routeAt(5, 15, 15, 0), nil, false},
		{"pause in between", routeAt(5, 15, 15, 0), paused, true},
		{"gap of 60 s and 200 m", routeAt(60, 200, 200, 0), nil, true},
		{"stop at a light", routeAt(60, 4, 4, 0), nil, false},
		{"long gap but near", routeAt(60, 40, 40, 0), nil, false},
		{"far but recent", routeAt(30, 80, 80, 0), nil, false},
		{"re-anchored", routeAt(5, 15, 0, 0), nil, true},
		{"jitter without distance", routeAt(5, 2, 0, 0), nil, false},
		{"moved without distance field", routeAt(5, 15, -1, 0), nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			points := []RoutePoint{routeAt(0, 0, 0, 0), tc.next}
			SegmentRoute(points, tc.pauses, start.Add(time.Hour))
			if got := points[1].Segment == 1; got != tc.breaks {
				t.Fatalf("segment = %d, want break %v", points[1].Segment, tc.breaks)
			}
		})
	}
}

func TestFillHeartRate(t *testing.T) {
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	at := func(seconds int) time.Time { return start.Add(time.Duration(seconds) * time.Second) }
	points := []RoutePoint{{At: at(0)}, {At: at(9)}, {At: at(20)}, {At: at(31)}}
	FillHeartRate(points, []Sample{{At: at(1), BPM: 101}, {At: at(8), BPM: 108}, {At: at(10), BPM: 110}, {At: at(30), BPM: 130}})
	for i, want := range []int{101, 110, 0, 130} {
		got := 0
		if points[i].HR != nil {
			got = *points[i].HR
		}
		if got != want {
			t.Fatalf("point %d hr = %d, want %d", i, got, want)
		}
	}
	FillHeartRate(points[2:3], nil)
	if points[2].HR != nil {
		t.Fatal("heart rate without samples")
	}
}

func TestRouteSplits(t *testing.T) {
	seg := func(segment int, point RoutePoint) RoutePoint {
		point.Segment = segment
		return point
	}
	cases := []struct {
		name   string
		points []RoutePoint
		want   string
	}{
		{"no distance", []RoutePoint{routeAt(0, 0, -1, 100), routeAt(600, 0, -1, 100)}, ""},
		{"under one km", []RoutePoint{routeAt(0, 0, 0, 100), routeAt(300, 0, 999, 100)}, ""},
		{"interpolated mark", []RoutePoint{
			routeAt(0, 0, 0, 100), routeAt(200, 0, 800, 111), routeAt(300, 0, 1200, 150), routeAt(500, 0, 2000, 0),
		}, "1:250:106 2:250:150 "},
		{"point on the mark belongs to the km it ends", []RoutePoint{
			routeAt(0, 0, 0, 100), routeAt(300, 0, 1000, 120), routeAt(600, 0, 2000, 160),
		}, "1:300:110 2:300:160 "},
		{"two marks in one step without heart rate", []RoutePoint{
			routeAt(0, 0, 0, 0), routeAt(600.5, 0, 2000, 0),
		}, "1:300:- 2:300:- "},
		{"segment boundary counts for neither", []RoutePoint{
			routeAt(0, 0, 0, 0), routeAt(100, 0, 600, 0),
			seg(1, routeAt(1000, 0, 900, 0)), seg(1, routeAt(1100, 0, 1500, 0)),
		}, "1:167:- "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			splits := RouteSplits(tc.points)
			if splits == nil {
				t.Fatal("splits = nil, want a slice")
			}
			got := ""
			for _, split := range splits {
				hr := "-"
				if split.HR != nil {
					hr = fmt.Sprint(*split.HR)
				}
				got += fmt.Sprintf("%d:%d:%s ", split.Km, split.Sec, hr)
			}
			if got != tc.want {
				t.Fatalf("splits = %q, want %q", got, tc.want)
			}
		})
	}
}
