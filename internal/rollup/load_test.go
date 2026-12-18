package rollup

import (
	"math"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
)

func hrSeries(n, bpm int) []health.HeartRateSample {
	out := make([]health.HeartRateSample, 0, n)
	for i := range n {
		out = append(out, health.HeartRateSample{At: at(0, i), Source: "0x01", BPM: bpm})
	}
	return out
}

func TestTRIMPArithmeticMatchesCoefficients(t *testing.T) {
	birth := time.Date(1990, 1, 1, 0, 0, 0, 0, health.IST)
	hr := hrSeries(720, 100)
	hrRest := 60.0
	age := 36
	reserve := 208 - 0.7*float64(age) - hrRest
	r := (100 - hrRest) / reserve

	male := TRIMP(testDay, hr, &hrRest, &birth, "male")
	if male == nil {
		t.Fatal("male load must be available")
	}
	wantMale := 720 * 0.64 * r * math.Exp(1.92*r)
	if math.Abs(*male-wantMale) > 1e-9 {
		t.Fatalf("male trimp = %v, want %v", *male, wantMale)
	}

	female := TRIMP(testDay, hr, &hrRest, &birth, "female")
	if female == nil {
		t.Fatal("female load must be available")
	}
	wantFemale := 720 * 0.86 * r * math.Exp(1.67*r)
	if math.Abs(*female-wantFemale) > 1e-9 {
		t.Fatalf("female trimp = %v, want %v", *female, wantFemale)
	}
	if *male == *female {
		t.Fatal("the sex-specific coefficients must differ")
	}
}

func TestTRIMPReserveClamps(t *testing.T) {
	birth := time.Date(1990, 1, 1, 0, 0, 0, 0, health.IST)
	hrRest := 60.0

	low := TRIMP(testDay, hrSeries(720, 50), &hrRest, &birth, "male")
	if low == nil || *low != 0 {
		t.Fatalf("below-rest minutes = %v, want an exact zero", low)
	}

	high := TRIMP(testDay, hrSeries(720, 250), &hrRest, &birth, "male")
	if high == nil {
		t.Fatal("above-max minutes must stay finite and counted")
	}
	want := 720 * 0.64 * 1 * math.Exp(1.92)
	if math.Abs(*high-want) > 1e-9 {
		t.Fatalf("clamped reserve trimp = %v, want %v", *high, want)
	}
}

func TestTRIMPRequiresSevenHundredTwentyMinutes(t *testing.T) {
	birth := time.Date(1990, 1, 1, 0, 0, 0, 0, health.IST)
	hrRest := 60.0
	if TRIMP(testDay, hrSeries(719, 100), &hrRest, &birth, "male") != nil {
		t.Fatal("719 minutes must stay NULL")
	}
	got := TRIMP(testDay, hrSeries(720, 100), &hrRest, &birth, "male")
	if got == nil || *got <= 0 {
		t.Fatalf("720 minutes = %v, want a positive load", got)
	}
}

func TestTRIMPIntensityThreshold(t *testing.T) {
	birth := time.Date(1986, 1, 1, 0, 0, 0, 0, health.IST)
	hrRest := 80.0
	below := TRIMP(testDay, hrSeries(720, 109), &hrRest, &birth, "male")
	if below == nil || *below != 0 {
		t.Fatalf("reserve 0.29 = %v, want an exact zero", below)
	}
	at30 := TRIMP(testDay, hrSeries(720, 110), &hrRest, &birth, "male")
	want := 720 * 0.64 * 0.30 * math.Exp(1.92*0.30)
	if at30 == nil || math.Abs(*at30-want) > 1e-9 {
		t.Fatalf("reserve 0.30 = %v, want %v", at30, want)
	}
}

func TestTRIMPUnavailableInputs(t *testing.T) {
	birth := time.Date(1990, 1, 1, 0, 0, 0, 0, health.IST)
	hrRest := 60.0
	hr := hrSeries(720, 120)
	if TRIMP(testDay, hr, nil, &birth, "male") != nil {
		t.Fatal("missing resting HR must stay NULL")
	}
	if TRIMP(testDay, hr, &hrRest, nil, "male") != nil {
		t.Fatal("missing birth date must stay NULL")
	}
	if TRIMP(testDay, hr, &hrRest, &birth, "") != nil {
		t.Fatal("missing sex must stay NULL")
	}
	tooHigh := 200.0
	if TRIMP(testDay, hr, &tooHigh, &birth, "male") != nil {
		t.Fatal("a non-positive reserve must stay NULL")
	}
}

func TestMaxHeartRate(t *testing.T) {
	if got := maxHeartRate(36); math.Abs(got-182.8) > 1e-9 {
		t.Fatalf("HRmax(36) = %v, want 182.8", got)
	}
}

func TestRestingHRBaselineMedianAndFallback(t *testing.T) {
	history := map[int]float64{
		readiness.DateKey(testDay.AddDate(0, 0, -1)): 50,
		readiness.DateKey(testDay.AddDate(0, 0, -2)): 60,
		readiness.DateKey(testDay.AddDate(0, 0, -3)): 70,
	}
	got := restingHRBaseline(history, testDay, new(58.0), readiness.DefaultParams())
	if got == nil || *got != 60 {
		t.Fatalf("baseline = %v, want the median 60", got)
	}

	thin := map[int]float64{
		readiness.DateKey(testDay.AddDate(0, 0, -1)): 50,
		readiness.DateKey(testDay.AddDate(0, 0, -2)): 60,
	}
	got = restingHRBaseline(thin, testDay, new(58.0), readiness.DefaultParams())
	if got == nil || *got != 58 {
		t.Fatalf("thin baseline = %v, want the day's own 58", got)
	}
	if restingHRBaseline(thin, testDay, nil, readiness.DefaultParams()) != nil {
		t.Fatal("no baseline and no daily value must stay NULL")
	}
}
