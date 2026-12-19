package parse

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

var fuzzCodes = []string{
	health.TypeActivity, health.TypeWorkout, health.TypeWorkoutDetail, health.TypePAI, health.TypeStress, health.TypeSpO2,
	health.TypeSpO2Sleep, health.TypeTemperature, health.TypeRespiration, health.TypeRecoveryHR, health.TypeSleep, health.TypeHRV,
}

func fuzzWindow() Window {
	return Window{Now: time.Date(2026, 6, 22, 17, 8, 11, 0, time.UTC)}
}

func fuzzBlobCatalog() Catalog {
	return Catalog{Chunked: []catalogEntry{
		{Code: health.TypeActivity, RoundStart: "2026-06-21T11:16:00"},
		{Code: health.TypeStress, RoundStart: "2026-06-21T11:16:00"},
		{Code: health.TypeTemperature, RoundStart: "2026-06-21T11:17:00"},
	}}
}

func FuzzParseBlobs(f *testing.F) {
	spo2Cases := loadSpo2Boundaries(f)
	for index, code := range fuzzCodes {
		if code == health.TypeSpO2 {
			f.Add(uint8(index), spo2Cases.file(f, "normal-two-rounds.bin"))
			continue
		}
		f.Add(uint8(index), fixtureBytes(f, code))
	}
	f.Add(uint8(0), []byte{})
	f.Add(uint8(5), []byte{0x02, 0x01})
	f.Fuzz(func(t *testing.T, selector uint8, payload []byte) {
		code := fuzzCodes[int(selector)%len(fuzzCodes)]
		batch, err := ParseBlobs(fuzzBlobCatalog(), map[string][]byte{code: payload}, fuzzWindow())
		if err != nil {
			if batch.Observations.HeartRate != nil || batch.Observations.Steps != nil || len(batch.Types) != 0 {
				t.Fatalf("a structural error returned a partial batch for %s", code)
			}
			return
		}
		window := fuzzWindow()
		kept := func(at time.Time) bool {
			if code == health.TypeActivity {
				return keepsMinute(at)
			}
			return window.contains(at)
		}
		// Flagged rows are retained on purpose; the domain rules bind eligible rows.
		for _, row := range batch.Observations.HeartRate {
			if row.OutOfRange {
				continue
			}
			if !kept(row.At) {
				t.Fatalf("%s HR row outside the window: %s", code, formatFixtureTime(row.At))
			}
			if row.BPM < health.MinBPM || row.BPM > health.MaxBPM {
				t.Fatalf("%s HR row outside the accepted range: %d", code, row.BPM)
			}
		}
		for _, row := range batch.Observations.Steps {
			if row.OutOfRange {
				continue
			}
			if !kept(row.At) {
				t.Fatalf("%s step row outside the window", code)
			}
			if row.Steps < 0 {
				t.Fatalf("%s negative step count", code)
			}
		}
		for _, row := range batch.Observations.Temperature {
			if row.OutOfRange {
				continue
			}
			if row.CentiC < 0 || row.CentiC > health.MaxCentiC {
				t.Fatalf("%s temperature outside the domain: %d", code, row.CentiC)
			}
		}
		for _, row := range batch.Observations.SpO2 {
			if row.OutOfRange {
				continue
			}
			if row.Pct < health.MinSpO2Pct || row.Pct > health.MaxSpO2Pct {
				t.Fatalf("%s SpO2 outside the domain: %d", code, row.Pct)
			}
			if row.Mode != "auto" && row.Mode != "manual" {
				t.Fatalf("%s SpO2 mode = %q", code, row.Mode)
			}
		}
		for _, row := range batch.Observations.Sleep {
			if !row.EndedAt.After(row.StartedAt) {
				t.Fatalf("%s sleep session is not positive: %+v", code, row)
			}
			for _, stage := range row.Stages {
				if !stage.End.After(stage.Start) {
					t.Fatalf("%s sleep stage is not positive: %+v", code, stage)
				}
				if stage.Start.Before(row.StartedAt) || stage.End.After(row.EndedAt) {
					t.Fatalf("%s sleep stage escapes its session: %+v", code, stage)
				}
			}
		}
		for _, row := range batch.Observations.Workouts {
			if !row.EndedAt.After(row.StartedAt) {
				t.Fatalf("%s workout is not positive: %+v", code, row)
			}
		}
		if _, ok := batch.Types[health.TypeSpO2Sleep]; ok && len(batch.Observations.SpO2) != 0 {
			t.Fatalf("%s produced measured rows from 0x26", code)
		}
	})
}

func FuzzParseWorkouts(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x00, 0x80, 0x0a, 0x03, 0x32, 0x2e})
	f.Add(fixtureBytes(f, health.TypeWorkout))
	f.Fuzz(func(t *testing.T, payload []byte) {
		rows, result, err := parseWorkoutSummaries(payload, fuzzWindow(), nil)
		if err != nil {
			return
		}
		if result.Rows != len(rows) {
			t.Fatalf("rows=%d but the result reports %d", len(rows), result.Rows)
		}
		for _, row := range rows {
			if !row.EndedAt.After(row.StartedAt) {
				t.Fatalf("workout is not positive: %+v", row)
			}
			if row.SportName == "" {
				t.Fatalf("workout has no display name: %+v", row)
			}
		}
	})
}

func FuzzParseWorkoutDetails(f *testing.F) {
	f.Add([]byte{})
	f.Add(detailBaseNode(1782094816280))
	f.Add(fixtureBytes(f, health.TypeWorkoutDetail))
	f.Fuzz(func(t *testing.T, payload []byte) {
		rows, pages, result, err := parseWorkoutDetail(payload, detailCatalogAt([]int{0}, uint32Ptr(1)), fuzzWindow())
		if err != nil {
			return
		}
		if result.Rows+result.Flagged > len(rows) {
			t.Fatalf("result rows=%d flagged=%d exceed %d", result.Rows, result.Flagged, len(rows))
		}
		for _, page := range pages {
			if page.Offset < 0 || page.Offset > len(payload) {
				t.Fatalf("page offset %d is outside the payload", page.Offset)
			}
		}
	})
}
