package store

import (
	"context"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func putProfile(t *testing.T, st *Store, p Profile) {
	t.Helper()
	mustTx(t, st, func(tx *Tx) error {
		return tx.PutProfile(context.Background(), p)
	})
}

func TestProfileEmptySingletonReadsAllNull(t *testing.T) {
	st := newTestStore(t)
	got, err := st.GetProfile(context.Background())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != nil || got.BirthDate != nil || got.Sex != nil || got.HeightCm != nil || got.WeightKg != nil ||
		got.Units != nil || got.TimeFormat != nil || got.WeekStart != nil || got.ActivityLevel != nil ||
		got.OnBetaBlockers != nil || got.Pregnant != nil || got.SleepNeedMin != nil || got.MaxHR != nil ||
		got.ZoneStartsPct != nil {
		t.Fatalf("empty profile = %+v, want all null", got)
	}
}

func TestProfileFullReplacementAndClear(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	name := "Test User"
	birth := health.Day(1995, time.April, 12)
	sex := "male"
	height := 178.0
	weight := 74.5
	units := "imperial"
	timeFmt := "12h"
	weekStart := "sunday"
	activity := "mid"
	beta := false
	pregnant := false
	sleepNeed := 480
	maxHR := 185
	zoneStarts := [5]int{40, 55, 65, 78, 92}
	putProfile(t, st, Profile{
		Name:           &name,
		BirthDate:      &birth,
		Sex:            &sex,
		HeightCm:       &height,
		WeightKg:       &weight,
		Units:          &units,
		TimeFormat:     &timeFmt,
		WeekStart:      &weekStart,
		ActivityLevel:  &activity,
		OnBetaBlockers: &beta,
		Pregnant:       &pregnant,
		SleepNeedMin:   &sleepNeed,
		MaxHR:          &maxHR,
		ZoneStartsPct:  &zoneStarts,
	})

	got, err := st.GetProfile(ctx)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name == nil || *got.Name != name {
		t.Fatalf("name = %v", got.Name)
	}
	if got.BirthDate == nil || !got.BirthDate.Equal(birth) {
		t.Fatalf("birth date = %v, want %v", got.BirthDate, birth)
	}
	if got.Sex == nil || *got.Sex != sex {
		t.Fatalf("sex = %v", got.Sex)
	}
	if got.HeightCm == nil || *got.HeightCm != height || got.WeightKg == nil || *got.WeightKg != weight {
		t.Fatalf("body metrics = %v/%v", got.HeightCm, got.WeightKg)
	}
	if got.Units == nil || *got.Units != units || got.TimeFormat == nil || *got.TimeFormat != timeFmt ||
		got.WeekStart == nil || *got.WeekStart != weekStart || got.ActivityLevel == nil || *got.ActivityLevel != activity {
		t.Fatalf("preferences = %+v", got)
	}
	if got.OnBetaBlockers == nil || *got.OnBetaBlockers || got.Pregnant == nil || *got.Pregnant {
		t.Fatalf("booleans = %v/%v, want false/false", got.OnBetaBlockers, got.Pregnant)
	}
	if got.SleepNeedMin == nil || *got.SleepNeedMin != sleepNeed || got.MaxHR == nil || *got.MaxHR != maxHR {
		t.Fatalf("sleepNeed/maxHR = %v/%v", got.SleepNeedMin, got.MaxHR)
	}
	if got.ZoneStartsPct == nil || *got.ZoneStartsPct != zoneStarts {
		t.Fatalf("zoneStarts = %v, want %v", got.ZoneStartsPct, zoneStarts)
	}

	putProfile(t, st, Profile{})
	got, err = st.GetProfile(ctx)
	if err != nil {
		t.Fatalf("get after clear: %v", err)
	}
	if got.Name != nil || got.BirthDate != nil || got.Sex != nil || got.HeightCm != nil || got.WeightKg != nil ||
		got.Units != nil || got.TimeFormat != nil || got.WeekStart != nil || got.ActivityLevel != nil ||
		got.OnBetaBlockers != nil || got.Pregnant != nil || got.SleepNeedMin != nil || got.MaxHR != nil ||
		got.ZoneStartsPct != nil {
		t.Fatalf("cleared profile = %+v, want all null", got)
	}
	if n := countRows(t, st, "profile"); n != 1 {
		t.Fatalf("profile rows = %d, want the singleton row", n)
	}
}

func TestProfileRejectsInvalidValues(t *testing.T) {
	st := newTestStore(t)
	badCases := []Profile{
		{Sex: new("other")},
		{WeightKg: new(400.0)},
		{Units: new("stone")},
		{TimeFormat: new("military")},
		{WeekStart: new("tuesday")},
		{ActivityLevel: new("extreme")},
		{SleepNeedMin: new(299)},
		{SleepNeedMin: new(721)},
		{MaxHR: new(99)},
		{MaxHR: new(251)},
		{ZoneStartsPct: &[5]int{50, 60, 60, 80, 90}},
		{ZoneStartsPct: &[5]int{29, 50, 60, 70, 90}},
		{ZoneStartsPct: &[5]int{40, 55, 65, 78, 100}},
	}
	for _, bad := range badCases {
		if err := st.WithTx(context.Background(), func(tx *Tx) error {
			return tx.PutProfile(context.Background(), bad)
		}); err == nil {
			t.Fatalf("invalid profile %+v accepted", bad)
		}
	}
}

func TestProfileBirthDateStoresCalendarDateOnly(t *testing.T) {
	st := newTestStore(t)
	birth := time.Date(1995, 4, 12, 18, 30, 0, 0, time.UTC)
	putProfile(t, st, Profile{BirthDate: &birth})

	got, err := st.GetProfile(context.Background())
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.BirthDate == nil {
		t.Fatal("birth date missing")
	}
	if got.BirthDate.Format(health.DateLayout) != "1995-04-13" {
		t.Fatalf("IST calendar date of the instant = %s, want 1995-04-13",
			got.BirthDate.Format(health.DateLayout))
	}
}
