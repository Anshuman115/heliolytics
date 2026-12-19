// Package onfeet derives one IST day of standing, sitting, walking and running
// minutes from served 0x58 minutes and the 0x01 off-wrist flag.
package onfeet

import (
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const LongSitMin = 60

type Minute struct {
	At    time.Time
	Run   int
	Walk  int
	Stand int
	Sit   int
}

type Hour struct {
	Hour     int `json:"hour"`
	RunMin   int `json:"runMin"`
	WalkMin  int `json:"walkMin"`
	StandMin int `json:"standMin"`
	SitMin   int `json:"sitMin"`
}

type OffWrist struct {
	StartedAt time.Time
	EndedAt   time.Time
}

type Totals struct {
	RunMin              int
	WalkMin             int
	StandMin            int
	SitMin              int
	OnFeetMin           int
	LongestSitMin       int
	LongestSitStartedAt *time.Time
	LongSit             bool
}

type Coverage struct {
	RecordedMin int
	OffWristMin int
}

type Day struct {
	DayKey   string
	Totals   *Totals
	Coverage Coverage
	OffWrist []OffWrist
	Hourly   []Hour
}

const (
	classNone = iota
	classRun
	classWalk
	classStand
	classSit
)

func classify(m Minute) int {
	switch {
	case m.Run == 1:
		return classRun
	case m.Walk == 1:
		return classWalk
	case m.Stand == 1:
		return classStand
	case m.Sit == 1:
		return classSit
	default:
		return classNone
	}
}

// Compute derives the day from served 0x58 minutes and usable 0x01 minutes in
// the day, both oldest first.
func Compute(day time.Time, minutes []Minute, wear []health.WearMinute) Day {
	out := Day{
		DayKey:   day.Format(health.DateLayout),
		OffWrist: []OffWrist{},
		Hourly:   []Hour{},
	}
	if !slices.IsSortedFunc(minutes, func(a, b Minute) int { return a.At.Compare(b.At) }) {
		ordered := slices.Clone(minutes)
		slices.SortStableFunc(ordered, func(a, b Minute) int { return a.At.Compare(b.At) })
		minutes = ordered
	}

	var offSet map[int64]struct{}
	var offTimes []time.Time
	for _, w := range wear {
		if !w.OffWrist {
			continue
		}
		if offSet == nil {
			offSet = map[int64]struct{}{}
		}
		key := w.At.Unix()
		if _, ok := offSet[key]; ok {
			continue
		}
		offSet[key] = struct{}{}
		offTimes = append(offTimes, w.At)
	}
	slices.SortFunc(offTimes, func(a, b time.Time) int { return a.Compare(b) })
	for _, at := range offTimes {
		end := at.Add(time.Minute)
		if len(out.OffWrist) > 0 && at.Equal(out.OffWrist[len(out.OffWrist)-1].EndedAt) {
			out.OffWrist[len(out.OffWrist)-1].EndedAt = end
		} else {
			out.OffWrist = append(out.OffWrist, OffWrist{StartedAt: at, EndedAt: end})
		}
	}
	out.Coverage.OffWristMin = len(offTimes)

	var totals Totals
	recorded := 0
	var hourly [24]struct{ run, walk, stand, sit int }
	var hasData [24]bool

	sitLen := 0
	var sitStart, lastSit time.Time
	bestLen := 0
	var bestStart time.Time

	for _, m := range minutes {
		if _, off := offSet[m.At.Unix()]; off {
			sitLen = 0
			continue
		}
		hour := m.At.In(health.IST).Hour()
		hasData[hour] = true
		class := classify(m)
		if class == classNone {
			sitLen = 0
			continue
		}
		recorded++
		switch class {
		case classRun:
			totals.RunMin++
			hourly[hour].run++
			sitLen = 0
		case classWalk:
			totals.WalkMin++
			hourly[hour].walk++
			sitLen = 0
		case classStand:
			totals.StandMin++
			hourly[hour].stand++
			sitLen = 0
		case classSit:
			totals.SitMin++
			hourly[hour].sit++
			if sitLen > 0 && m.At.Equal(lastSit.Add(time.Minute)) {
				sitLen++
			} else {
				sitLen = 1
				sitStart = m.At
			}
			lastSit = m.At
			if sitLen > bestLen {
				bestLen = sitLen
				bestStart = sitStart
			}
		}
	}

	for hour := range 24 {
		if !hasData[hour] {
			continue
		}
		out.Hourly = append(out.Hourly, Hour{
			Hour:     hour,
			RunMin:   hourly[hour].run,
			WalkMin:  hourly[hour].walk,
			StandMin: hourly[hour].stand,
			SitMin:   hourly[hour].sit,
		})
	}
	out.Coverage.RecordedMin = recorded
	if recorded == 0 {
		return out
	}
	totals.OnFeetMin = totals.RunMin + totals.WalkMin + totals.StandMin
	totals.LongestSitMin = bestLen
	if bestLen > 0 {
		start := bestStart
		totals.LongestSitStartedAt = &start
	}
	totals.LongSit = bestLen >= LongSitMin
	out.Totals = &totals
	return out
}
