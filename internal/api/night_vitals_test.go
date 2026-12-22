package api

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func TestBuildNightVitalsAsleepOnlyAndSeries(t *testing.T) {
	start := time.Date(2026, 12, 5, 23, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return start.Add(time.Duration(min) * time.Minute) }
	row := health.SleepRow{
		StartedAt: start,
		EndedAt:   end,
		Stages: []health.SleepStagePoint{
			{Start: at(0), End: at(10), Type: 7},
			{Start: at(10), End: at(60), Type: 4},
			{Start: at(60), End: at(65), Type: 7},
			{Start: at(65), End: at(120), Type: 8},
		},
	}
	minutes := []store.HeartRateMinuteMean{
		{MinuteAt: at(5), Source: "0x01", BPM: 40},
		{MinuteAt: at(10), Source: "0x01", BPM: 60},
		{MinuteAt: at(11), Source: "0x01", BPM: 62},
		{MinuteAt: at(12), Source: "0x57", BPM: 30},
		{MinuteAt: at(15), Source: "0x01", BPM: 54},
		{MinuteAt: at(16), Source: "0x01", BPM: 52},
		{MinuteAt: at(17), Source: "0x01", BPM: 52},
		{MinuteAt: at(65), Source: "0x01", BPM: 50},
		{MinuteAt: at(67), Source: "0x01", BPM: 70},
	}
	hrv := []metricSample{
		{at: at(20), value: 50},
		{at: at(70), value: 52},
		{at: at(80), value: 54},
	}
	resp := []metricSample{
		{at: at(5), value: 20},
		{at: at(10), value: 14.2},
		{at: at(11), value: 14.4},
		{at: at(66), value: 15},
	}
	got := buildNightVitals("2026-12-06", row, minutes, hrv, resp)
	if got.DayKey != "2026-12-06" || got.SleepStart == nil || *got.SleepStart != "2026-12-05T23:00:00Z" ||
		got.SleepEnd == nil || *got.SleepEnd != "2026-12-06T01:00:00Z" {
		t.Fatalf("bounds = %+v", got)
	}
	if got.HrMin == nil || *got.HrMin != 50 || got.HrMinAt == nil || *got.HrMinAt != "2026-12-06T00:05:00Z" {
		t.Fatalf("hrMin = %v at %v", got.HrMin, got.HrMinAt)
	}
	if got.HrAvgAsleep == nil || *got.HrAvgAsleep != 57 {
		t.Fatalf("hrAvgAsleep = %v, want 56", got.HrAvgAsleep)
	}
	if got.Hrv == nil || *got.Hrv != 52 {
		t.Fatalf("hrv = %v, want 52", got.Hrv)
	}
	wantHR := []nightVitalsPoint{
		{Ts: "2026-12-05T23:10:00Z", Value: 61},
		{Ts: "2026-12-05T23:15:00Z", Value: 52.7},
		{Ts: "2026-12-06T00:05:00Z", Value: 60},
	}
	if len(got.HrSeries) != len(wantHR) {
		t.Fatalf("hrSeries = %+v, want %+v", got.HrSeries, wantHR)
	}
	for i := range wantHR {
		if got.HrSeries[i] != wantHR[i] {
			t.Fatalf("hrSeries[%d] = %+v, want %+v", i, got.HrSeries[i], wantHR[i])
		}
	}
	wantBreath := []nightVitalsPoint{
		{Ts: "2026-12-05T23:10:00Z", Value: 14.3},
		{Ts: "2026-12-06T00:05:00Z", Value: 15},
	}
	if len(got.BreathSeries) != len(wantBreath) {
		t.Fatalf("breathSeries = %+v, want %+v", got.BreathSeries, wantBreath)
	}
	for i := range wantBreath {
		if got.BreathSeries[i] != wantBreath[i] {
			t.Fatalf("breathSeries[%d] = %+v, want %+v", i, got.BreathSeries[i], wantBreath[i])
		}
	}
}

func TestBuildNightVitalsNoAsleepHRKeepsSeriesEmpty(t *testing.T) {
	start := time.Date(2026, 12, 5, 23, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return start.Add(time.Duration(min) * time.Minute) }
	row := health.SleepRow{
		StartedAt: start,
		EndedAt:   end,
		Stages: []health.SleepStagePoint{
			{Start: at(0), End: at(30), Type: 7},
			{Start: at(30), End: at(120), Type: 4},
		},
	}
	minutes := []store.HeartRateMinuteMean{
		{MinuteAt: at(5), Source: "0x01", BPM: 40},
		{MinuteAt: at(40), Source: "0x57", BPM: 45},
	}
	resp := []metricSample{{at: at(40), value: 15}}
	got := buildNightVitals("2026-12-06", row, minutes, nil, resp)
	if got.HrMin != nil || got.HrMinAt != nil || got.HrAvgAsleep != nil || got.Hrv != nil {
		t.Fatalf("fields = %+v, want nulls", got)
	}
	if got.HrSeries == nil || len(got.HrSeries) != 0 || got.BreathSeries == nil || len(got.BreathSeries) != 0 {
		t.Fatalf("series = %v / %v, want empty arrays", got.HrSeries, got.BreathSeries)
	}
}
