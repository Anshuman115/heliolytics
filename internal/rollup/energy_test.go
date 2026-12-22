package rollup

import (
	"math"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func energyTestProfile(in *EnergyDayInput) {
	w, h := 70.0, 175.0
	birth := time.Date(1996, time.January, 1, 0, 0, 0, 0, time.UTC)
	in.WeightKg = &w
	in.HeightCm = &h
	in.BirthDate = &birth
	in.Sex = "male"
}

func closeEnergy(got, want float64) bool { return math.Abs(got-want) < 1e-6 }

func TestEnergyBMRWalkingRunningAcceptance(t *testing.T) {
	for _, tc := range []struct {
		name string
		sex  string
		want float64
	}{
		{"male", "male", 1648.75},
		{"female", "female", 1482.75},
		{"unset", "", 1565.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := BMR(70, 175, 30, tc.sex); !closeEnergy(got, tc.want) {
				t.Fatalf("BMR = %.4f, want %.2f", got, tc.want)
			}
		})
	}
	walkingNet := NetKcal(WalkingMET(100, 30, 70, 170), 70)
	if math.Abs(walkingNet-2.779) > 0.001 {
		t.Fatalf("walking net = %.4f, want 2.779", walkingNet)
	}
	runningNet := NetKcal(RunningMET(160, 170), 70)
	if math.Abs(runningNet-8.568) > 0.001 {
		t.Fatalf("running net = %.4f, want 8.568", runningNet)
	}

	in := EnergyDayInput{Day: testDay, Steps: []health.StepSample{
		{At: at(0, 0), Steps: 160},
		{At: at(0, 1), Steps: 150},
	}}
	energyTestProfile(&in)
	w, h := 70.0, 170.0
	in.WeightKg, in.HeightCm = &w, &h
	res := EnergyForDay(in)
	if res == nil || res.MinutesWithData != 2 {
		t.Fatalf("running result = %+v", res)
	}
	b := BMR(70, 170, 30, "male") / 1440
	want := 2*b + NetKcal(RunningMET(160, 170), 70) + NetKcal(RunningMET(150, 170), 70)
	if !closeEnergy(res.rawTotal, want) {
		t.Fatalf("running day raw total = %.6f, want %.6f", res.rawTotal, want)
	}
}

func TestEnergyZeroStepAwakeDayAndMissingInputs(t *testing.T) {
	steps := make([]health.StepSample, 0, 1440)
	for i := range 1440 {
		steps = append(steps, health.StepSample{At: testDay.Add(time.Duration(i) * time.Minute), Steps: 0})
	}
	in := EnergyDayInput{Day: testDay, Steps: steps}
	energyTestProfile(&in)
	res := EnergyForDay(in)
	if res == nil {
		t.Fatal("zero-step day result is nil")
	}
	b := 1648.75 / 1440
	if res.MinutesWithData != 1440 || !closeEnergy(res.rawTotal, 1440*1.15*b) || res.TotalKcal != 1896 {
		t.Fatalf("zero-step day = %+v, want raw %.4f total 1896", res, 1440*1.15*b)
	}

	for _, tc := range []struct {
		name string
		in   EnergyDayInput
	}{
		{"no data", EnergyDayInput{Day: testDay}},
		{"missing weight", EnergyDayInput{Day: testDay, Steps: steps[:1]}},
		{"missing height", EnergyDayInput{Day: testDay, Steps: steps[:1]}},
		{"missing birth date", EnergyDayInput{Day: testDay, Steps: steps[:1]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			energyTestProfile(&tc.in)
			switch tc.name {
			case "missing weight":
				tc.in.WeightKg = nil
			case "missing height":
				tc.in.HeightCm = nil
			case "missing birth date":
				tc.in.BirthDate = nil
			}
			if got := EnergyForDay(tc.in); got != nil {
				t.Fatalf("result = %+v, want nil", got)
			}
		})
	}
}

func TestEnergySleepStepsAndWorkoutMinutes(t *testing.T) {
	b := 1648.75 / 1440
	sleepInput := EnergyDayInput{
		Day:   testDay,
		Steps: []health.StepSample{{At: at(1, 0), Steps: 80}},
		Sleep: []health.SleepRow{{StartedAt: at(1, 0), EndedAt: at(1, 1)}},
	}
	energyTestProfile(&sleepInput)
	res := EnergyForDay(sleepInput)
	if res == nil || res.MinutesWithData != 1 || !closeEnergy(res.rawTotal, 0.95*b) {
		t.Fatalf("sleep minute = %+v, want 0.95*b %.6f", res, 0.95*b)
	}

	cal300, cal10 := 300, 10
	for _, tc := range []struct {
		name     string
		calories *int
		want     float64
	}{
		{"recorded total", &cal300, 300},
		{"floor at b", &cal10, 30 * b},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := EnergyDayInput{Day: testDay, Workouts: []EnergyWorkout{{
				Start: at(10, 0), End: at(10, 30), Calories: tc.calories,
			}}}
			energyTestProfile(&in)
			res := EnergyForDay(in)
			if res == nil || res.MinutesWithData != 30 || !closeEnergy(res.rawTotal, tc.want) {
				t.Fatalf("workout = %+v, want raw %.6f minutes 30", res, tc.want)
			}
		})
	}
}

func TestEnergyHeartRateReserveSustainedRuns(t *testing.T) {
	rest := float64(60)
	b := 1648.75 / 1440
	adjusted := b + NetKcal(5.5, 70)
	for _, count := range []int{4, 5} {
		t.Run(string(rune('0'+count))+" minutes", func(t *testing.T) {
			in := EnergyDayInput{
				Day:            testDay,
				DailyRestingHR: []health.DailyHR{{Day: testDay.AddDate(0, 0, -1), BPM: rest}},
				MaxHR:          new(180),
			}
			for i := range count {
				in.HeartRate = append(in.HeartRate, EnergyHRMinute{Minute: at(1, i), BPM: 120})
			}
			energyTestProfile(&in)
			res := EnergyForDay(in)
			if res == nil {
				t.Fatal("HR day nil")
			}
			want := float64(count) * 1.15 * b
			if count >= 5 {
				want = float64(count) * adjusted
			}
			if !closeEnergy(res.rawTotal, want) || res.MinutesWithData != count {
				t.Fatalf("%d HR minutes = %+v, want raw %.6f", count, res, want)
			}
		})
	}
}

func TestEnergyStepDomainAndNeighborRules(t *testing.T) {
	b := 1648.75 / 1440
	t.Run("out of domain step record is absent", func(t *testing.T) {
		in := EnergyDayInput{Day: testDay, Steps: []health.StepSample{{At: at(0, 0), Steps: 300}}}
		energyTestProfile(&in)
		if res := EnergyForDay(in); res != nil {
			t.Fatalf("300-step minute = %+v, want nil", res)
		}
		in.Steps = []health.StepSample{{At: at(0, 0), Steps: 250}}
		res := EnergyForDay(in)
		if res == nil || res.MinutesWithData != 1 {
			t.Fatalf("250-step minute = %+v", res)
		}
		want := b + NetKcal(WalkingMET(250, 30, 70, 175), 70)
		if !closeEnergy(res.rawTotal, want) {
			t.Fatalf("250-step raw = %.6f, want %.6f", res.rawTotal, want)
		}
	})
	t.Run("stepping neighbor lifts zero-step minute", func(t *testing.T) {
		in := EnergyDayInput{Day: testDay, Steps: []health.StepSample{
			{At: at(0, 0), Steps: 10}, {At: at(0, 1), Steps: 0},
		}}
		energyTestProfile(&in)
		res := EnergyForDay(in)
		if res == nil || !closeEnergy(res.rawTotal, 2*1.3*b) {
			t.Fatalf("stepping neighbor = %+v, want %.6f", res, 2*1.3*b)
		}
	})
	t.Run("gap breaks neighbor and run qualification", func(t *testing.T) {
		in := EnergyDayInput{Day: testDay, Steps: []health.StepSample{
			{At: at(0, 0), Steps: 10}, {At: at(0, 2), Steps: 0},
		}}
		energyTestProfile(&in)
		res := EnergyForDay(in)
		want := 1.3*b + 1.15*b
		if res == nil || !closeEnergy(res.rawTotal, want) {
			t.Fatalf("gapped minutes = %+v raw, want %.6f", res, want)
		}
	})
	t.Run("fast step needs adjacent fast minute to run", func(t *testing.T) {
		in := EnergyDayInput{Day: testDay, Steps: []health.StepSample{{At: at(0, 0), Steps: 160}}}
		energyTestProfile(&in)
		res := EnergyForDay(in)
		want := b + NetKcal(WalkingMET(160, 30, 70, 175), 70)
		if res == nil || !closeEnergy(res.rawTotal, want) {
			t.Fatalf("isolated fast step = %+v, want walking %.6f", res, want)
		}
	})
}

func TestEnergyPhoneWorkoutMinutesUseUncappedHRRule(t *testing.T) {
	rest := float64(60)
	b := 1648.75 / 1440
	met := 1 + 0.75*(35/3.5-1)
	perMinute := b + NetKcal(met, 70)
	steps := make([]health.StepSample, 0, 4)
	phoneHR := make([]EnergyHRMinute, 0, 4)
	for i := range 4 {
		steps = append(steps, health.StepSample{At: at(2, i), Steps: 200})
		phoneHR = append(phoneHR, EnergyHRMinute{Minute: at(2, i), BPM: 150})
	}
	in := EnergyDayInput{
		Day: testDay, Steps: steps,
		PhoneWorkouts: []EnergyPhoneWorkout{{
			Start: at(2, 0), End: at(2, 4), HR: phoneHR,
		}},
		DailyRestingHR: []health.DailyHR{{Day: testDay.AddDate(0, 0, -1), BPM: rest}},
		MaxHR:          new(180),
	}
	energyTestProfile(&in)
	res := EnergyForDay(in)
	if res == nil || res.MinutesWithData != 4 || !closeEnergy(res.rawTotal, 4*perMinute) {
		t.Fatalf("phone workout = %+v, want raw %.6f (%d x %.6f)", res, 4*perMinute, 4, perMinute)
	}

	strapCalories := 40
	in.Workouts = []EnergyWorkout{{Start: at(2, 0), End: at(2, 4), Calories: &strapCalories}}
	res = EnergyForDay(in)
	if res == nil || !closeEnergy(res.rawTotal, 40) {
		t.Fatalf("phone/strap overlap = %+v, want strap 40", res)
	}
}
