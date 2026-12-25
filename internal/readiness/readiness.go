// Package readiness compares a night's readings with the prior nights and names
// the band and verdict of the strap's readiness score.
package readiness

import (
	"encoding/json"
	"math"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	NameHRV        = "hrv"
	NameHRVBalance = "hrv_balance"
	NameSleepingHR = "sleeping_hr"
	NameSleep      = "sleep"
	NameSkinTemp   = "skin_temp"
	NameRespRate   = "resp_rate"
	NameLoad       = "load"
)

// CenterInValueUnits converts a component's baseline center to the units of
// its value. HRV is baselined on ln(ms) while its value stays in ms.
func CenterInValueUnits(name string, center float64) float64 {
	if name == NameHRV {
		return math.Exp(center)
	}
	return center
}

type Night struct {
	HRV        *float64
	SleepingHR *float64
	RespRate   *float64
	SkinTempC  *float64
	SleepScore *float64
	TRIMP      *float64
}

type Component struct {
	Name   string   `json:"name"`
	Value  *float64 `json:"value"`
	X      *float64 `json:"x"`
	Center *float64 `json:"center"`
	SD     *float64 `json:"sd"`
	N      *int     `json:"n"`
	Nights *int     `json:"nights"`
	Z      *float64 `json:"z"`
}

type Result struct {
	BaselineNights int         `json:"baselineNights"`
	Components     []Component `json:"components"`
	Flags          []string    `json:"flags"`
	TempDeviationC *float64    `json:"-"`
}

func (r Result) JSON() ([]byte, error) { return json.Marshal(r) }

type Params struct {
	BaselineDays     int
	RecencyDays      int
	MinBaseline      int
	MinRecent        int
	ShrinkNights     float64
	BalanceDays      int
	BalanceMinNights int
	ChronicDays      int
	ChronicMinDays   int
	AcuteDays        int
	LoadFloor        float64
	LoadSpikeRatio   float64
	TempFlagZ        float64

	PriorHRV      float64
	PriorSleepHR  float64
	PriorRespRate float64
	PriorSkinTemp float64

	FloorHRV      float64
	FloorSleepHR  float64
	FloorRespRate float64
	FloorSkinTemp float64
}

func DefaultParams() Params {
	return Params{
		BaselineDays:     60,
		RecencyDays:      28,
		MinBaseline:      3,
		MinRecent:        3,
		ShrinkNights:     7,
		BalanceDays:      6,
		BalanceMinNights: 3,
		ChronicDays:      28,
		ChronicMinDays:   14,
		AcuteDays:        7,
		LoadFloor:        10,
		LoadSpikeRatio:   1.5,
		TempFlagZ:        2,

		PriorHRV:      0.10,
		PriorSleepHR:  2.5,
		PriorRespRate: 0.5,
		PriorSkinTemp: 0.35,

		FloorHRV:      0.05,
		FloorSleepHR:  1.0,
		FloorRespRate: 0.25,
		FloorSkinTemp: 0.15,
	}
}

// reading is one component. It is missing without tonight's value, and stale
// when the value has no usable baseline.
type reading struct {
	comp    Component
	missing bool
	stale   bool
}

// Compute compares one day's readings with their baselines. nights is keyed by
// DateKey and holds the target day and the days before it.
func Compute(day time.Time, nights map[int]Night, p Params) Result {
	c := &calc{p: p, day: dateOnly(day), nights: nights}
	c.target, _ = c.at(0)

	hrv := c.vital(NameHRV, c.target.HRV, logHRV, p.PriorHRV, p.FloorHRV)
	temp := c.vital(NameSkinTemp, c.target.SkinTempC,
		func(n Night) *float64 { return finitePtr(n.SkinTempC) }, p.PriorSkinTemp, p.FloorSkinTemp)
	load, spike := c.load()
	readings := []reading{
		hrv,
		c.balance(hrv),
		c.vital(NameSleepingHR, c.target.SleepingHR,
			func(n Night) *float64 { return finitePtr(n.SleepingHR) }, p.PriorSleepHR, p.FloorSleepHR),
		c.sleep(),
		temp,
		c.vital(NameRespRate, c.target.RespRate,
			func(n Night) *float64 { return finitePtr(n.RespRate) }, p.PriorRespRate, p.FloorRespRate),
		load,
	}

	res := Result{Components: make([]Component, len(readings)), Flags: []string{}}
	if hrv.comp.N != nil {
		res.BaselineNights = *hrv.comp.N
	}
	if temp.comp.Center != nil {
		res.TempDeviationC = new(*temp.comp.Value - *temp.comp.Center)
	}
	for i, r := range readings {
		res.Components[i] = r.comp
		if r.missing {
			res.Flags = append(res.Flags, "missing:"+r.comp.Name)
		}
	}
	for _, r := range readings {
		if r.stale {
			res.Flags = append(res.Flags, "baseline_stale:"+r.comp.Name)
		}
	}
	if z := temp.comp.Z; z != nil {
		switch {
		case *z >= p.TempFlagZ:
			res.Flags = append(res.Flags, "temp_high")
		case *z <= -p.TempFlagZ:
			res.Flags = append(res.Flags, "temp_low")
		}
	}
	if spike {
		res.Flags = append(res.Flags, "load_spike")
	}
	return res
}

type calc struct {
	p      Params
	day    time.Time
	nights map[int]Night
	target Night
}

func (c *calc) at(offset int) (Night, bool) {
	n, ok := c.nights[DateKey(c.day.AddDate(0, 0, offset))]
	return n, ok
}

func (c *calc) values(from, to int, get func(Night) *float64) []float64 {
	out := make([]float64, 0, 8)
	for off := from; off >= to; off-- {
		n, ok := c.at(off)
		if !ok {
			continue
		}
		if v := get(n); v != nil {
			out = append(out, *v)
		}
	}
	return out
}

func (c *calc) baseline(get func(Night) *float64, prior, floor float64) (center, sd float64, n int, ok bool) {
	all := c.values(-1, -c.p.BaselineDays, get)
	recent := c.values(-1, -c.p.RecencyDays, get)
	n = len(all)
	if n < c.p.MinBaseline || len(recent) < c.p.MinRecent {
		return 0, 0, n, false
	}
	center = health.Median(all)
	deviations := make([]float64, n)
	for i, v := range all {
		deviations[i] = math.Abs(v - center)
	}
	personal := 1.4826 * health.Median(deviations)
	variance := (float64(n)*personal*personal + c.p.ShrinkNights*prior*prior) /
		(float64(n) + c.p.ShrinkNights)
	return center, max(math.Sqrt(variance), floor), n, true
}

// vital compares tonight's value with its baseline. get returns the baselined
// form of a night's value, or nil when it is unusable.
func (c *calc) vital(name string, value *float64, get func(Night) *float64, prior, floor float64) reading {
	r := reading{comp: Component{Name: name}}
	x := get(c.target)
	if x == nil {
		r.missing = true
		return r
	}
	r.comp.Value = new(*value)
	r.comp.X = new(*x)
	center, sd, n, ok := c.baseline(get, prior, floor)
	r.comp.N = new(n)
	if !ok {
		r.stale = true
		return r
	}
	r.comp.Center = new(center)
	r.comp.SD = new(sd)
	r.comp.Z = new((*x - center) / sd)
	return r
}

// balance compares the mean log HRV of the last days with the HRV baseline.
func (c *calc) balance(hrv reading) reading {
	r := reading{comp: Component{Name: NameHRVBalance}, missing: hrv.missing, stale: hrv.stale}
	if r.missing || r.stale {
		return r
	}
	logs := c.values(0, -c.p.BalanceDays, logHRV)
	if len(logs) < c.p.BalanceMinNights {
		r.missing = true
		return r
	}
	value := mean(logs)
	center, sd := *hrv.comp.Center, *hrv.comp.SD
	r.comp.Value = new(value)
	r.comp.X = new(value)
	r.comp.Center = new(center)
	r.comp.SD = new(sd)
	r.comp.Nights = new(len(logs))
	r.comp.Z = new((value - center) / (0.5 * sd))
	return r
}

func (c *calc) sleep() reading {
	r := reading{comp: Component{Name: NameSleep}}
	v := finitePtr(c.target.SleepScore)
	if v == nil {
		r.missing = true
		return r
	}
	r.comp.Value = new(*v)
	r.comp.X = new(*v)
	return r
}

// load is the training load of the day before. The spike compares the last
// week with the last month.
func (c *calc) load() (r reading, spike bool) {
	r.comp.Name = NameLoad
	prior, _ := c.at(-1)
	value := trimpValue(prior)
	if value == nil {
		r.missing = true
		return r, false
	}
	r.comp.Value = new(*value)
	r.comp.X = new(*value)
	chronic := c.values(-1, -c.p.ChronicDays, trimpValue)
	r.comp.N = new(len(chronic))
	if len(chronic) < c.p.ChronicMinDays {
		r.stale = true
		return r, false
	}
	acute := c.values(-1, -c.p.AcuteDays, trimpValue)
	return r, len(acute) == c.p.AcuteDays &&
		mean(acute)/max(mean(chronic), c.p.LoadFloor) >= c.p.LoadSpikeRatio
}

func logHRV(n Night) *float64 {
	v := finitePtr(n.HRV)
	if v == nil || *v <= 0 {
		return nil
	}
	return new(math.Log(*v))
}

func trimpValue(n Night) *float64 { return finitePtr(n.TRIMP) }

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// DateKey is the yyyymmdd calendar key of t in its own zone.
func DateKey(t time.Time) int { return t.Year()*10000 + int(t.Month())*100 + t.Day() }

func finitePtr(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	return v
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	var sum float64
	for _, v := range xs {
		sum += v
	}
	return sum / float64(len(xs))
}
