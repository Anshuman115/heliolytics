package rollup

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// outOfRangeDay builds one rolled-up day. Every value is in range. With
// flagged set, one row per sample table carries a value that would change the
// served metric if the readers did not exclude it, plus a flagged step row on
// a day with no other data.
func outOfRangeDay(flagged bool) health.Observations {
	hr := make([]health.HeartRateSample, 0, 180)
	hrv := make([]health.HRVSample, 0, 180)
	resp := make([]health.RespSample, 0, 180)
	temp := make([]health.TemperatureSample, 0, 180)
	for i := range 180 {
		at := at(-2, 0).Add(time.Duration(i) * time.Minute)
		hr = append(hr, health.HeartRateSample{At: at, Source: health.TypeActivity, BPM: 52})
		hrv = append(hrv, health.HRVSample{At: at, RMSSDMS: 40})
		resp = append(resp, health.RespSample{At: at, BRMin: 14})
		temp = append(temp, health.TemperatureSample{At: at, CentiC: 3300})
	}
	activity := make([]health.ActivityMinute, 0, 180)
	for i := range 180 {
		activity = append(activity, health.ActivityMinute{At: at(-2, 0).Add(time.Duration(i) * time.Minute)})
	}
	steps := []health.StepSample{{At: at(9, 0), Steps: 100}}
	stress := []health.StressSample{{At: at(10, 0), Source: health.TypeStress, Stress: 20}}
	spo2 := []health.SpO2Sample{
		{At: at(11, 0), Source: health.TypeSpO2, Mode: health.SpO2ModeAuto, Pct: 97},
		{At: at(11, 1), Source: health.TypeSpO2, Mode: health.SpO2ModeAuto, Pct: 97},
		{At: at(11, 2), Source: health.TypeSpO2, Mode: health.SpO2ModeAuto, Pct: 97},
	}
	if flagged {
		hr[178].BPM, hr[178].OutOfRange = 255, true
		hrv[60].RMSSDMS, hrv[60].OutOfRange = 100, true
		resp[60].BRMin, resp[60].OutOfRange = 45, true
		temp[60].CentiC, temp[60].OutOfRange = 3500, true
		steps = append(steps, health.StepSample{At: at(11, 30), Steps: 401, OutOfRange: true})
		stress = append(stress, health.StressSample{At: at(10, 30), Source: health.TypeStress, Stress: 150, OutOfRange: true})
		spo2 = append(spo2, health.SpO2Sample{
			At: at(11, 3), Source: health.TypeSpO2, Mode: health.SpO2ModeAuto, Pct: 60, OutOfRange: true,
		})
		steps = append(steps, health.StepSample{
			At: testDay.AddDate(0, 0, 3).Add(9 * time.Hour), Steps: 401, OutOfRange: true,
		})
	}
	return health.Observations{
		Sleep: []health.SleepRow{{
			StartedAt: at(-2, 0),
			EndedAt:   at(1, 0),
			DayKey:    health.DayOf(testDay),
			Score:     new(80),
			TotalMins: 170,
			DeepMins:  60,
			RemMins:   50,
			LightMins: 60,
			WakeMins:  10,
		}},
		HeartRate:       hr,
		HRV:             hrv,
		Resp:            resp,
		Temperature:     temp,
		ActivityMinutes: activity,
		Steps:           steps,
		Stress:          stress,
		SpO2:            spo2,
	}
}

func rolledUpDay(t *testing.T, flagged bool) store.DayMetric {
	t.Helper()
	st := openTestStore(t)
	seed(t, st, "flagged-day", testDay.Add(time.Hour), outOfRangeDay(flagged))
	runRollup(t, st, RunInput{
		TouchedDays:       []time.Time{testDay},
		MutationIntervals: []health.InstantInterval{{From: at(-2, 0), To: at(1, 0)}},
	})
	days, err := st.ListDays(context.Background(), "2026-10-20", "2026-10-23")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 || days[0].DayKey != "2026-10-20" {
		t.Fatalf("days = %+v, want only the supported day", days)
	}
	return days[0]
}

func TestRunIgnoresFlaggedSamples(t *testing.T) {
	baseline := rolledUpDay(t, false)
	got := rolledUpDay(t, true)

	if baseline.Steps == nil || baseline.AvgHr == nil || baseline.RestingHr == nil ||
		baseline.HrvRmssd == nil || baseline.RespRate == nil || baseline.Spo2Avg == nil ||
		baseline.StressAvg == nil || baseline.SkinTempNightC == nil {
		t.Fatalf("baseline day is missing a served metric: %+v", baseline)
	}
	fields := []struct {
		name string
		want any
		got  any
	}{
		{"steps", baseline.Steps, got.Steps},
		{"avgHr", baseline.AvgHr, got.AvgHr},
		{"restingHr", baseline.RestingHr, got.RestingHr},
		{"hrvRmssd", baseline.HrvRmssd, got.HrvRmssd},
		{"respRate", baseline.RespRate, got.RespRate},
		{"spo2Avg", baseline.Spo2Avg, got.Spo2Avg},
		{"spo2Min", baseline.Spo2Min, got.Spo2Min},
		{"spo2Samples", baseline.Spo2Samples, got.Spo2Samples},
		{"stressAvg", baseline.StressAvg, got.StressAvg},
		{"skinTempNightC", baseline.SkinTempNightC, got.SkinTempNightC},
	}
	for _, field := range fields {
		if !reflect.DeepEqual(field.want, field.got) {
			t.Errorf("%s = %v, want %v without the flagged row", field.name, field.got, field.want)
		}
	}
}
