package ingest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

var profileDay = health.Day(2026, 10, 19)

func seedLoadDay(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	sleep := health.SleepRow{
		StartedAt: profileDay,
		EndedAt:   profileDay.Add(3 * time.Hour),
		DayKey:    profileDay,
		Score:     new(70),
		TotalMins: 160,
		DeepMins:  60,
		RemMins:   50,
		LightMins: 50,
		WakeMins:  20,
	}
	hr := make([]health.HeartRateSample, 0, 720)
	for i := range 720 {
		hr = append(hr, health.HeartRateSample{
			At:     profileDay.Add(time.Duration(i) * time.Minute),
			Source: health.TypeActivity,
			BPM:    100,
		})
	}
	err := st.WithTx(ctx, func(tx *store.Tx) error {
		_, err := tx.WriteUpload(ctx, store.Upload{
			Meta: store.SessionMeta{
				ID:        "profile-session",
				DeviceMAC: testMAC,
				StartedAt: profileDay,
				EndedAt:   profileDay.Add(time.Hour),
			},
			Catalog:      []byte(`{"chunked":[]}`),
			Blobs:        []store.RawBlob{{TypeCode: "0x01", Payload: []byte{0x02}}},
			Observations: health.Observations{Sleep: []health.SleepRow{sleep}, HeartRate: hr},
		})
		return err
	})
	if err != nil {
		t.Fatalf("seed load day: %v", err)
	}
}

func TestUpdateProfileNameOnlyCreatesNoDailyRows(t *testing.T) {
	st := openStore(t)
	patch := store.ProfilePatch{Name: store.Optional[string]{Set: true, Value: new("Local Test")}}
	if err := UpdateProfile(context.Background(), st, patch); err != nil {
		t.Fatalf("update profile: %v", err)
	}

	saved, err := st.GetProfile(context.Background())
	if err != nil {
		t.Fatalf("get profile: %v", err)
	}
	if saved.Name == nil || *saved.Name != "Local Test" {
		t.Fatalf("name = %v, want Local Test", saved.Name)
	}
	days, err := st.ListDays(context.Background(), "2026-10-01", "2026-10-20")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 0 {
		t.Fatalf("daily rows = %d, want none from a profile alone", len(days))
	}
}

func TestUpdateProfileDOBAndSexRecomputeLoad(t *testing.T) {
	st := openStore(t)
	seedLoadDay(t, st)
	ctx := context.Background()

	birth := health.Day(1990, 1, 1)
	patch := store.ProfilePatch{
		BirthDate: store.Optional[time.Time]{Set: true, Value: &birth},
		Sex:       store.Optional[string]{Set: true, Value: new("male")},
	}
	if err := UpdateProfile(ctx, st, patch); err != nil {
		t.Fatalf("update profile: %v", err)
	}
	days, err := st.ListDays(ctx, "2026-10-19", "2026-10-19")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 {
		t.Fatalf("daily rows = %d, want 1", len(days))
	}
	if days[0].TrainingLoad == nil {
		t.Fatalf("load = nil, want a computed TRIMP; components = %s", days[0].ReadinessComponents)
	}

	cleared := store.ProfilePatch{
		BirthDate: store.Optional[time.Time]{Set: true},
		Sex:       store.Optional[string]{Set: true},
	}
	if err := UpdateProfile(ctx, st, cleared); err != nil {
		t.Fatalf("clear profile: %v", err)
	}
	days, err = st.ListDays(ctx, "2026-10-19", "2026-10-19")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 {
		t.Fatalf("daily rows = %d, want 1", len(days))
	}
	if days[0].TrainingLoad != nil {
		t.Fatalf("load = %v, want NULL after clearing sex and birth date", *days[0].TrainingLoad)
	}
}

func TestUpdateProfilePreferencesPreserveCoreAndKeepLoad(t *testing.T) {
	st := openStore(t)
	seedLoadDay(t, st)
	ctx := context.Background()

	birth := health.Day(1990, 1, 1)
	if err := UpdateProfile(ctx, st, store.ProfilePatch{
		BirthDate: store.Optional[time.Time]{Set: true, Value: &birth},
		Sex:       store.Optional[string]{Set: true, Value: new("male")},
		WeightKg:  store.Optional[float64]{Set: true, Value: new(72.0)},
	}); err != nil {
		t.Fatalf("seed profile: %v", err)
	}
	before, err := st.ListDays(ctx, "2026-10-19", "2026-10-19")
	if err != nil || len(before) != 1 || before[0].TrainingLoad == nil {
		t.Fatalf("before days = %+v, err=%v", before, err)
	}

	if err := UpdateProfile(ctx, st, store.ProfilePatch{
		Units:          store.Optional[string]{Set: true, Value: new("imperial")},
		ActivityLevel:  store.Optional[string]{Set: true, Value: new("mid")},
		OnBetaBlockers: store.Optional[bool]{Set: true, Value: new(false)},
		SleepNeedMin:   store.Optional[int]{Set: true, Value: new(450)},
		MaxHR:          store.Optional[int]{Set: true, Value: new(185)},
	}); err != nil {
		t.Fatalf("update prefs: %v", err)
	}
	saved, err := st.GetProfile(ctx)
	if err != nil {
		t.Fatalf("get profile: %v", err)
	}
	if saved.BirthDate == nil || !saved.BirthDate.Equal(birth) ||
		saved.Sex == nil || *saved.Sex != "male" ||
		saved.WeightKg == nil || *saved.WeightKg != 72.0 ||
		saved.Units == nil || *saved.Units != "imperial" ||
		saved.ActivityLevel == nil || *saved.ActivityLevel != "mid" ||
		saved.OnBetaBlockers == nil || *saved.OnBetaBlockers ||
		saved.SleepNeedMin == nil || *saved.SleepNeedMin != 450 ||
		saved.MaxHR == nil || *saved.MaxHR != 185 {
		t.Fatalf("merged profile = %+v", saved)
	}
	after, err := st.ListDays(ctx, "2026-10-19", "2026-10-19")
	if err != nil || len(after) != 1 {
		t.Fatalf("after days = %+v, err=%v", after, err)
	}
	if !after[0].UpdatedAt.Equal(before[0].UpdatedAt) || *after[0].TrainingLoad != *before[0].TrainingLoad {
		t.Fatalf("preferences/maxHr unexpectedly recomputed daily_metrics: before=%+v after=%+v", before[0], after[0])
	}

	if err := UpdateProfile(ctx, st, store.ProfilePatch{
		ActivityLevel: store.Optional[string]{Set: true},
		SleepNeedMin:  store.Optional[int]{Set: true},
		MaxHR:         store.Optional[int]{Set: true},
	}); err != nil {
		t.Fatalf("clear extras: %v", err)
	}
	saved, err = st.GetProfile(ctx)
	if err != nil {
		t.Fatalf("get after clear: %v", err)
	}
	if saved.ActivityLevel != nil || saved.SleepNeedMin != nil || saved.MaxHR != nil {
		t.Fatalf("cleared fields still set: %+v", saved)
	}
	if saved.WeightKg == nil || *saved.WeightKg != 72.0 || saved.Units == nil || *saved.Units != "imperial" {
		t.Fatalf("unrelated fields changed after clear: %+v", saved)
	}
}

func TestUpdateProfileRejectsInvalidSex(t *testing.T) {
	st := openStore(t)
	patch := store.ProfilePatch{Sex: store.Optional[string]{Set: true, Value: new("other")}}
	err := UpdateProfile(context.Background(), st, patch)
	var invalid *store.InvalidRowError
	if !errors.As(err, &invalid) {
		t.Fatalf("error = %v, want an invalid profile row", err)
	}
	saved, err := st.GetProfile(context.Background())
	if err != nil {
		t.Fatalf("get profile: %v", err)
	}
	if saved.Sex != nil {
		t.Fatalf("stored sex = %v, want the rejected write rolled back", *saved.Sex)
	}
}
