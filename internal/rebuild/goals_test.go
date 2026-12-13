package rebuild

import (
	"context"
	"os"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/Anshuman115/heliolytics/internal/testutil/disposable"
)

func TestRebuildCarriesSavedGoals(t *testing.T) {
	ctx := context.Background()
	container := os.Getenv("HELIOLYTICS_TEST_DB_CONTAINER_ID")
	image := os.Getenv("HELIOLYTICS_TEST_DB_IMAGE")

	sourceURL := testutil.NewDB(t)
	source, err := store.New(ctx, sourceURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(source.Close)
	goals := health.Goals[int32]{Steps: 8000, SleepMin: 480, ActiveHours: 8, WorkoutsPerWeek: 4, ActiveKcal: 500}
	if err := source.WithTx(ctx, func(tx *store.Tx) error {
		return tx.PutGoals(ctx, goals)
	}); err != nil {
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

	got, err := target.GetGoals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || *got != goals {
		t.Fatalf("rebuilt goals = %+v, want %+v", got, goals)
	}
}
