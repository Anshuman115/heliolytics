package rebuild

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/Anshuman115/heliolytics/internal/testutil/disposable"
	"github.com/jackc/pgx/v5"
)

func TestRebuildCarriesSleepPlan(t *testing.T) {
	ctx := context.Background()
	container := os.Getenv("HELIOLYTICS_TEST_DB_CONTAINER_ID")
	image := os.Getenv("HELIOLYTICS_TEST_DB_IMAGE")

	sourceURL := testutil.NewDB(t)
	source, err := store.New(ctx, sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(source.Close)
	conn, err := pgx.Connect(ctx, sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if _, err := conn.Exec(ctx, `INSERT INTO sleep_plan
		(wake_weekday, wake_weekend, days_mask, wind_down_lead_min, updated_at)
		VALUES ('06:30', '07:30', '1111100', 45, '2026-12-05T21:10:00Z')`); err != nil {
		t.Fatal(err)
	}

	targetURL := testutil.NewDB(t)
	target, err := store.New(ctx, targetURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(target.Close)

	sourceScope, err := disposable.Inspect(ctx, container, sourceURL, image)
	if err != nil {
		t.Fatal(err)
	}
	targetScope, err := disposable.Inspect(ctx, container, targetURL, image)
	if err != nil {
		t.Fatal(err)
	}
	sourceIdentity, err := source.Identity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	targetIdentity, err := target.Identity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{
		Source: Database{Database: sourceScope, Identity: sourceIdentity},
		Target: Database{Database: targetScope, Identity: targetIdentity},
	}
	if err := All(ctx, source, target, scope, nil); err != nil {
		t.Fatalf("rebuild: %v", err)
	}

	want, err := source.GetSleepPlan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := target.GetSleepPlan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || want == nil {
		t.Fatalf("rebuilt sleep plan = %+v, want %+v", got, want)
	}
	if got.WakeWeekday != "06:30" || got.WakeWeekend != "07:30" || got.DaysMask != "1111100" ||
		got.WindDownLeadMin == nil || *got.WindDownLeadMin != 45 ||
		!got.UpdatedAt.Equal(time.Date(2026, 12, 5, 21, 10, 0, 0, time.UTC)) ||
		!reflect.DeepEqual(got, want) {
		t.Fatalf("rebuilt sleep plan = %+v, want %+v", got, want)
	}
}
