// Package readiness computes daily readiness from nightly vitals and prior load.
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

const (
	StatusScored      = "scored"
	StatusCalibrating = "calibrating"
	StatusNoBaseline  = "no_baseline"
	StatusNoData      = "no_data"
)

type Night struct {
	HRV        *float64
	SleepingHR *float64
	RespRate   *float64
	SkinTempC  *float64
	SleepScore *float64
	TRIMP      *float64
}

type Component struct {
	Name       string   `json:"name"`
	Value      *float64 `json:"value"`
	X          *float64 `json:"x"`
	Center     *float64 `json:"center"`
	SD         *float64 `json:"sd"`
	SDPersonal *float64 `json:"sdPersonal"`
	N          *int     `json:"n"`
	Z          *float64 `json:"z"`
	Sub        *float64 `json:"sub"`
	Weight     *float64 `json:"weight"`
	Points     *float64 `json:"points"`
	Nights     *int     `json:"nights"`
	Chronic    *float64 `json:"chronic"`
	Ratio      *float64 `json:"ratio"`
	Dev        *float64 `json:"dev"`
}

type Result struct {
	Status         string      `json:"status"`
	Score          *int        `json:"score"`
	Raw            *float64    `json:"raw"`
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
	MinScoredNights  int
	BalanceDays      int
	BalanceMinNights int
	ChronicDays      int
	ChronicMinDays   int
	AcuteDays        int
	LoadFloor        float64
	LoadSpikeRatio   float64
	LowCoverage      float64
	TempFlagZ        float64

	WeightHRV        float64
	WeightHRVBalance float64
	WeightSleepingHR float64
	WeightSleep      float64
	WeightSkinTemp   float64
	WeightRespRate   float64
	WeightLoad       float64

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
		MinScoredNights:  14,
		BalanceDays:      6,
		BalanceMinNights: 3,
		ChronicDays:      28,
		ChronicMinDays:   14,
		AcuteDays:        7,
		LoadFloor:        10,
		LoadSpikeRatio:   1.5,
		LowCoverage:      0.70,
		TempFlagZ:        2,

		WeightHRV:        0.30,
		WeightHRVBalance: 0.15,
		WeightSleepingHR: 0.20,
		WeightSleep:      0.15,
		WeightSkinTemp:   0.10,
		WeightRespRate:   0.05,
		WeightLoad:       0.05,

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

const componentCount = 7

type part struct {
	comp    Component
	weight  float64
	missing bool
	stale   bool
}

// Compute scores one day. nights is keyed by DateKey and holds the target day
// and the days before it.
func Compute(day time.Time, nights map[int]Night, p Params) Result {
	c := &calc{p: p, day: dateOnly(day), nights: nights}
	target, _ := c.at(0)

	parts := make([]part, 0, componentCount)
	add := func(weight float64, comp Component, missing, stale bool) {
		parts = append(parts, part{comp: comp, weight: weight, missing: missing, stale: stale})
	}

	comp, missing, stale := c.hrvComponent(target)
	add(p.WeightHRV, comp, missing, stale)
	hrvMissing, hrvStale := missing, stale

	comp, missing, stale = c.balanceComponent(target)
	add(p.WeightHRVBalance, comp, missing, stale)

	comp, missing, stale = c.baselineComponent(NameSleepingHR, target.SleepingHR,
		func(n Night) *float64 { return finitePtr(n.SleepingHR) },
		p.PriorSleepHR, p.FloorSleepHR, -1)
	add(p.WeightSleepingHR, comp, missing, stale)

	comp, missing = c.sleepComponent(target)
	add(p.WeightSleep, comp, missing, false)

	comp, missing, stale, tempZ := c.temperatureComponent(target)
	add(p.WeightSkinTemp, comp, missing, stale)
	tempDev := comp.Dev

	comp, missing, stale = c.baselineComponent(NameRespRate, target.RespRate,
		func(n Night) *float64 { return finitePtr(n.RespRate) },
		p.PriorRespRate, p.FloorRespRate, -1)
	add(p.WeightRespRate, comp, missing, stale)

	comp, missing, stale, spike := c.loadComponent(target)
	add(p.WeightLoad, comp, missing, stale)

	var baseWeight float64
	for _, pt := range parts {
		if pt.comp.Sub != nil {
			baseWeight += pt.weight
		}
	}
	var raw float64
	res := Result{
		BaselineNights: c.hrvN,
		Components:     make([]Component, len(parts)),
		Flags:          []string{},
		TempDeviationC: tempDev,
	}
	for i := range parts {
		pt := &parts[i]
		if baseWeight > 0 && pt.comp.Sub != nil {
			weight := pt.weight / baseWeight
			points := weight * *pt.comp.Sub
			pt.comp.Weight = new(weight)
			pt.comp.Points = new(points)
			raw += points
		}
		res.Components[i] = pt.comp
	}

	switch {
	case hrvMissing:
		res.Status = StatusNoData
	case hrvStale:
		res.Status = StatusNoBaseline
	case c.hrvN < p.MinScoredNights:
		res.Status = StatusCalibrating
	default:
		res.Status = StatusScored
	}
	if res.Status == StatusScored {
		res.Score = new(int(math.Round(raw)))
		res.Raw = new(raw)
	}

	for _, pt := range parts {
		if pt.missing {
			res.Flags = append(res.Flags, "missing:"+pt.comp.Name)
		}
	}
	for _, pt := range parts {
		if pt.stale {
			res.Flags = append(res.Flags, "baseline_stale:"+pt.comp.Name)
		}
	}
	if tempZ != nil {
		switch {
		case *tempZ >= p.TempFlagZ:
			res.Flags = append(res.Flags, "temp_high")
		case *tempZ <= -p.TempFlagZ:
			res.Flags = append(res.Flags, "temp_low")
		}
	}
	if spike {
		res.Flags = append(res.Flags, "load_spike")
	}
	if baseWeight < p.LowCoverage {
		res.Flags = append(res.Flags, "low_coverage")
	}
	return res
}

type calc struct {
	p      Params
	day    time.Time
	nights map[int]Night

	hrvCenter float64
	hrvSD     float64
	hrvN      int
	hrvOK     bool
}

func (c *calc) at(offset int) (Night, bool) {
	n, ok := c.nights[DateKey(c.day.AddDate(0, 0, offset))]
	return n, ok
}

func (c *calc) values(from, to int, get func(Night) *float64,
	transform func(float64) float64) []float64 {
	out := make([]float64, 0, 8)
	for off := from; off >= to; off-- {
		n, ok := c.at(off)
		if !ok {
			continue
		}
		v := get(n)
		if v == nil {
			continue
		}
		out = append(out, transform(*v))
	}
	return out
}

func (c *calc) baseline(get func(Night) *float64, transform func(float64) float64,
	prior, floor float64) (center, sd, personal float64, n int, ok bool) {
	all := c.values(-1, -c.p.BaselineDays, get, transform)
	recent := c.values(-1, -c.p.RecencyDays, get, transform)
	n = len(all)
	if len(all) < c.p.MinBaseline || len(recent) < c.p.MinRecent {
		return 0, 0, 0, n, false
	}
	center = health.Median(all)
	deviations := make([]float64, len(all))
	for i, v := range all {
		deviations[i] = math.Abs(v - center)
	}
	personal = 1.4826 * health.Median(deviations)
	variance := (float64(len(all))*personal*personal + c.p.ShrinkNights*prior*prior) /
		(float64(len(all)) + c.p.ShrinkNights)
	sd = math.Sqrt(variance)
	if sd < floor {
		sd = floor
	}
	return center, sd, personal, n, true
}

func (c *calc) hrvComponent(target Night) (Component, bool, bool) {
	comp := Component{Name: NameHRV}
	v := hrvValue(target)
	if v == nil {
		return comp, true, false
	}
	x := math.Log(*v)
	comp.Value = new(*v)
	comp.X = new(x)
	center, sd, personal, n, ok := c.baseline(hrvValue, math.Log, c.p.PriorHRV, c.p.FloorHRV)
	c.hrvN = n
	if !ok {
		comp.N = new(n)
		return comp, false, true
	}
	c.hrvCenter, c.hrvSD, c.hrvOK = center, sd, true
	z := (x - center) / sd
	comp.setBaseline(center, sd, personal, n, z)
	comp.Sub = new(clamp(50+25*z, 0, 100))
	return comp, false, false
}

func (c *calc) balanceComponent(target Night) (Component, bool, bool) {
	comp := Component{Name: NameHRVBalance}
	if hrvValue(target) == nil {
		return comp, true, false
	}
	if !c.hrvOK {
		return comp, false, true
	}
	logs := c.values(0, -c.p.BalanceDays, hrvValue, math.Log)
	if len(logs) < c.p.BalanceMinNights {
		return comp, true, false
	}
	value := mean(logs)
	z := (value - c.hrvCenter) / (0.5 * c.hrvSD)
	nights := len(logs)
	comp.Value = new(value)
	comp.X = new(value)
	comp.Center = new(c.hrvCenter)
	comp.SD = new(c.hrvSD)
	comp.Nights = &nights
	comp.Z = new(z)
	comp.Sub = new(clamp(50+25*z, 0, 100))
	return comp, false, false
}

func (c *calc) baselineComponent(name string, value *float64,
	get func(Night) *float64, prior, floor float64, direction float64) (Component, bool, bool) {
	comp := Component{Name: name}
	v := finitePtr(value)
	if v == nil {
		return comp, true, false
	}
	comp.Value = new(*v)
	comp.X = new(*v)
	center, sd, personal, n, ok := c.baseline(get, identity, prior, floor)
	if !ok {
		comp.N = new(n)
		return comp, false, true
	}
	z := (*v - center) / sd
	comp.setBaseline(center, sd, personal, n, z)
	comp.Sub = new(clamp(50+25*direction*z, 0, 100))
	return comp, false, false
}

func (c *calc) sleepComponent(target Night) (Component, bool) {
	comp := Component{Name: NameSleep}
	v := finitePtr(target.SleepScore)
	if v == nil {
		return comp, true
	}
	comp.Value = new(*v)
	comp.X = new(*v)
	comp.Sub = new(clamp(*v, 0, 100))
	return comp, false
}

func (c *calc) temperatureComponent(target Night) (Component, bool, bool, *float64) {
	comp := Component{Name: NameSkinTemp}
	v := finitePtr(target.SkinTempC)
	if v == nil {
		return comp, true, false, nil
	}
	comp.Value = new(*v)
	comp.X = new(*v)
	center, sd, personal, n, ok := c.baseline(
		func(n Night) *float64 { return finitePtr(n.SkinTempC) }, identity,
		c.p.PriorSkinTemp, c.p.FloorSkinTemp)
	if !ok {
		comp.N = new(n)
		return comp, false, true, nil
	}
	dev := *v - center
	z := dev / sd
	penalty := math.Max(0, math.Abs(z)-1)
	comp.setBaseline(center, sd, personal, n, z)
	comp.Dev = new(dev)
	comp.Sub = new(clamp(50-25*penalty, 0, 50))
	return comp, false, false, comp.Z
}

func (c *calc) loadComponent(target Night) (Component, bool, bool, bool) {
	comp := Component{Name: NameLoad}
	prior, ok := c.at(-1)
	if !ok {
		return comp, true, false, false
	}
	value := finitePtr(prior.TRIMP)
	if value == nil {
		return comp, true, false, false
	}
	comp.Value = new(*value)
	comp.X = new(*value)
	chronic := c.values(-1, -c.p.ChronicDays, trimpValue, identity)
	if len(chronic) < c.p.ChronicMinDays {
		n := len(chronic)
		comp.N = &n
		return comp, false, true, false
	}
	center := mean(chronic)
	ratio := *value / math.Max(center, c.p.LoadFloor)
	n := len(chronic)
	comp.Chronic = new(center)
	comp.Ratio = new(ratio)
	comp.N = &n
	comp.Sub = new(clamp(50-25*(ratio-1), 0, 75))

	acute := c.values(-1, -c.p.AcuteDays, trimpValue, identity)
	spike := false
	if len(acute) == c.p.AcuteDays {
		spike = mean(acute)/math.Max(center, c.p.LoadFloor) >= c.p.LoadSpikeRatio
	}
	return comp, false, false, spike
}

func (c *Component) setBaseline(center, sd, personal float64, n int, z float64) {
	c.Center = new(center)
	c.SD = new(sd)
	c.SDPersonal = new(personal)
	c.N = new(n)
	c.Z = new(z)
}

func hrvValue(n Night) *float64 {
	v := finitePtr(n.HRV)
	if v == nil || *v <= 0 {
		return nil
	}
	return v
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

func identity(v float64) float64 { return v }

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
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
