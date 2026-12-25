package readiness_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/readiness"
)

var day = time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)

func ptr(v float64) *float64 { return &v }

func keyed(nights map[time.Time]readiness.Night) map[int]readiness.Night {
	out := make(map[int]readiness.Night, len(nights))
	for k, v := range nights {
		out[readiness.DateKey(k)] = v
	}
	return out
}

func shrink(personal float64, n int, prior, floor float64) float64 {
	variance := (float64(n)*personal*personal + 7*prior*prior) / (float64(n) + 7)
	return math.Max(floor, math.Sqrt(variance))
}

func night(hrv, sleepHR, resp, temp *float64) readiness.Night {
	return readiness.Night{HRV: hrv, SleepingHR: sleepHR, RespRate: resp, SkinTempC: temp, SleepScore: ptr(50), TRIMP: ptr(20)}
}

func filled(count int, hrv, sleepHR, resp, temp float64) map[time.Time]readiness.Night {
	out := map[time.Time]readiness.Night{}
	trimp := 20.0
	for i := 1; i <= count; i++ {
		out[day.AddDate(0, 0, -i)] = readiness.Night{
			HRV: ptr(hrv), SleepingHR: ptr(sleepHR), RespRate: ptr(resp),
			SkinTempC: ptr(temp), SleepScore: ptr(50), TRIMP: &trimp,
		}
	}
	return out
}

func component(t *testing.T, res readiness.Result, name string) readiness.Component {
	t.Helper()
	for _, c := range res.Components {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("component %q missing", name)
	return readiness.Component{}
}

func hasFlag(res readiness.Result, want string) bool {
	for _, f := range res.Flags {
		if f == want {
			return true
		}
	}
	return false
}

func compute(history map[time.Time]readiness.Night) readiness.Result {
	return readiness.Compute(day, keyed(history), readiness.DefaultParams())
}

func TestOrdinaryNightSitsOnItsBaseline(t *testing.T) {
	history := filled(14, 50, 60, 14, 33)
	history[day] = night(ptr(50), ptr(60), ptr(14), ptr(33))
	res := compute(history)
	names := []string{
		readiness.NameHRV, readiness.NameHRVBalance, readiness.NameSleepingHR, readiness.NameSleep,
		readiness.NameSkinTemp, readiness.NameRespRate, readiness.NameLoad,
	}
	if len(res.Components) != len(names) || len(res.Flags) != 0 || res.BaselineNights != 14 {
		t.Fatalf("result = %+v", res)
	}
	for i, c := range res.Components {
		if c.Name != names[i] || c.Value == nil || c.X == nil {
			t.Fatalf("component %d = %+v, want %s with a value", i, c, names[i])
		}
		if c.Z != nil && math.Abs(*c.Z) > 1e-9 {
			t.Fatalf("%s z = %v, want 0", c.Name, *c.Z)
		}
	}
	hrv := component(t, res, readiness.NameHRV)
	if want := shrink(0, 14, 0.10, 0.05); hrv.SD == nil || math.Abs(*hrv.SD-want) > 1e-9 {
		t.Fatalf("hrv sd = %v, want %v", hrv.SD, want)
	}
	if hrv.Center == nil || math.Abs(*hrv.Center-math.Log(50)) > 1e-9 {
		t.Fatalf("center = %v, want ln(50)", hrv.Center)
	}
}

func TestMissingHRVKeepsTheOtherReadings(t *testing.T) {
	history := filled(14, 50, 60, 14, 33)
	history[day] = night(nil, ptr(60), ptr(14), ptr(33))
	res := compute(history)
	if !hasFlag(res, "missing:hrv") || !hasFlag(res, "missing:hrv_balance") || res.BaselineNights != 0 {
		t.Fatalf("result = %+v", res)
	}
	if res.TempDeviationC == nil {
		t.Fatal("temperature deviation must survive a missing HRV night")
	}
	if component(t, res, readiness.NameSkinTemp).Center == nil {
		t.Fatal("skin temperature lost its baseline")
	}
}

func TestBaselineNeedsThreePriorNights(t *testing.T) {
	two := filled(2, 50, 60, 14, 33)
	two[day] = night(ptr(50), ptr(60), ptr(14), ptr(33))
	res := compute(two)
	hrv := component(t, res, readiness.NameHRV)
	if !hasFlag(res, "baseline_stale:hrv") || hrv.Center != nil || hrv.Value == nil || hrv.N == nil || *hrv.N != 2 {
		t.Fatalf("two nights: hrv = %+v flags = %v", hrv, res.Flags)
	}

	three := filled(3, 50, 60, 14, 33)
	three[day] = night(ptr(50), ptr(60), ptr(14), ptr(33))
	res = compute(three)
	if hasFlag(res, "baseline_stale:hrv") || res.BaselineNights != 3 ||
		component(t, res, readiness.NameHRV).Center == nil {
		t.Fatalf("three nights = %+v", res)
	}
}

func TestBaselineExcludesSixtyFirstDay(t *testing.T) {
	res := compute(map[time.Time]readiness.Night{
		day.AddDate(0, 0, -61): {HRV: ptr(50)},
		day.AddDate(0, 0, -60): {HRV: ptr(51)},
		day.AddDate(0, 0, -59): {HRV: ptr(52)},
		day:                    {HRV: ptr(50)},
	})
	if hrv := component(t, res, readiness.NameHRV); hrv.N == nil || *hrv.N != 2 {
		t.Fatalf("baseline n = %v, want 2", hrv.N)
	}
}

func TestBaselineRequiresRecentNights(t *testing.T) {
	history := map[time.Time]readiness.Night{}
	for i := 29; i <= 60; i++ {
		history[day.AddDate(0, 0, -i)] = readiness.Night{HRV: ptr(50)}
	}
	history[day.AddDate(0, 0, -2)] = readiness.Night{HRV: ptr(50)}
	history[day.AddDate(0, 0, -1)] = readiness.Night{HRV: ptr(50)}
	history[day] = readiness.Night{HRV: ptr(50)}
	if res := compute(history); !hasFlag(res, "baseline_stale:hrv") {
		t.Fatalf("two recent nights: flags = %v", res.Flags)
	}
	history[day.AddDate(0, 0, -3)] = readiness.Night{HRV: ptr(50)}
	if res := compute(history); hasFlag(res, "baseline_stale:hrv") || res.BaselineNights != 35 {
		t.Fatalf("three recent nights = %+v, want 35 baseline nights", res)
	}
}

func TestEvenMedianAndMAD(t *testing.T) {
	history := map[time.Time]readiness.Night{day: {SleepingHR: ptr(13)}}
	for i, v := range []float64{10, 12, 14, 16} {
		history[day.AddDate(0, 0, -(i+1))] = readiness.Night{SleepingHR: ptr(v)}
	}
	comp := component(t, compute(history), readiness.NameSleepingHR)
	if comp.Center == nil || math.Abs(*comp.Center-13) > 1e-9 {
		t.Fatalf("even median = %v, want 13", comp.Center)
	}
	if want := shrink(1.4826*2, 4, 2.5, 1.0); comp.SD == nil || math.Abs(*comp.SD-want) > 1e-9 {
		t.Fatalf("spread = %v, want %v", comp.SD, want)
	}
}

func TestBalanceWindowSpansSevenCalendarDays(t *testing.T) {
	history := filled(14, 50, 60, 14, 33)
	history[day.AddDate(0, 0, -7)] = readiness.Night{HRV: ptr(200)}
	history[day] = night(ptr(50), ptr(60), ptr(14), ptr(33))
	balance := component(t, compute(history), readiness.NameHRVBalance)
	if balance.Nights == nil || *balance.Nights != 7 {
		t.Fatalf("balance nights = %v, want 7", balance.Nights)
	}
	if *balance.Value > math.Log(51) {
		t.Fatalf("balance value %v includes a night outside D-6..D", *balance.Value)
	}
}

func TestTemperatureDeviationAndFlags(t *testing.T) {
	params := readiness.DefaultParams()
	sd := shrink(0, 14, params.PriorSkinTemp, params.FloorSkinTemp)
	for _, spreads := range []float64{0, 1, -1, 2.001, -2.001} {
		history := filled(14, 50, 60, 14, 33)
		history[day] = night(ptr(50), ptr(60), ptr(14), ptr(33+spreads*sd))
		res := compute(history)
		comp := component(t, res, readiness.NameSkinTemp)
		if comp.Z == nil || math.Abs(*comp.Z-spreads) > 1e-6 {
			t.Fatalf("%v spreads: z = %v", spreads, comp.Z)
		}
		if res.TempDeviationC == nil || math.Abs(*res.TempDeviationC-spreads*sd) > 1e-9 {
			t.Fatalf("%v spreads: deviation = %v, want %v", spreads, res.TempDeviationC, spreads*sd)
		}
		if hasFlag(res, "temp_high") != (spreads > 2) || hasFlag(res, "temp_low") != (spreads < -2) {
			t.Fatalf("%v spreads: flags = %v", spreads, res.Flags)
		}
	}
}

func TestLoadNeedsFourteenDays(t *testing.T) {
	history := filled(14, 50, 60, 14, 33)
	history[day] = night(ptr(50), ptr(60), ptr(14), ptr(33))
	res := compute(history)
	load := component(t, res, readiness.NameLoad)
	if hasFlag(res, "baseline_stale:load") || load.N == nil || *load.N != 14 || *load.Value != 20 {
		t.Fatalf("fourteen days: load = %+v flags = %v", load, res.Flags)
	}

	first := history[day.AddDate(0, 0, -14)]
	first.TRIMP = nil
	history[day.AddDate(0, 0, -14)] = first
	if res = compute(history); !hasFlag(res, "baseline_stale:load") {
		t.Fatalf("thirteen days: flags = %v", res.Flags)
	}
}

func TestLoadSpikeNeedsSevenAcuteDays(t *testing.T) {
	history := filled(14, 50, 60, 14, 33)
	for i := 1; i <= 7; i++ {
		n := history[day.AddDate(0, 0, -i)]
		n.TRIMP = ptr(80)
		history[day.AddDate(0, 0, -i)] = n
	}
	history[day.AddDate(0, 0, -15)] = readiness.Night{TRIMP: ptr(20)}
	history[day] = night(ptr(50), ptr(60), ptr(14), ptr(33))
	if res := compute(history); !hasFlag(res, "load_spike") {
		t.Fatalf("flags = %v, want load_spike", res.Flags)
	}

	missing := history[day.AddDate(0, 0, -4)]
	missing.TRIMP = nil
	history[day.AddDate(0, 0, -4)] = missing
	if res := compute(history); hasFlag(res, "load_spike") || hasFlag(res, "baseline_stale:load") {
		t.Fatalf("flags = %v, want no spike with a missing acute day", res.Flags)
	}
}

func TestFlagOrderIsStable(t *testing.T) {
	history := filled(14, 50, 60, 14, 33)
	for i := 1; i <= 14; i++ {
		n := history[day.AddDate(0, 0, -i)]
		n.SleepingHR = nil
		history[day.AddDate(0, 0, -i)] = n
	}
	history[day] = readiness.Night{HRV: ptr(50), SleepingHR: ptr(60), TRIMP: ptr(20)}
	want := []string{"missing:sleep", "missing:skin_temp", "missing:resp_rate", "baseline_stale:sleeping_hr"}
	if got := compute(history).Flags; !slices.Equal(got, want) {
		t.Fatalf("flags = %v, want %v", got, want)
	}
}
