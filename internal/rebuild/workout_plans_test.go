package rebuild

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/Anshuman115/heliolytics/internal/testutil/disposable"
	"github.com/jackc/pgx/v5"
)

func TestRebuildCarriesWorkoutPlans(t *testing.T) {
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
	if _, err := conn.Exec(ctx, `INSERT INTO workout_plans
		(id, name, reps, rep_distance_m, rep_sec, rest_sec, sport_id, created_at) VALUES
		('wp_0123456789abcdef', 'Tue intervals', 6, 400, NULL, 90, 'run', '2026-12-06T06:58:00Z'),
		('wp_1111111111111111', 'Tempo blocks', 4, NULL, 300, 60, 'run', '2026-12-07T07:00:00Z')`); err != nil {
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

	plans, err := target.ListWorkoutPlans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(plans) != 2 {
		t.Fatalf("rebuilt plans = %+v, want 2", plans)
	}
	first := plans[0]
	if first.ID != "wp_1111111111111111" || first.Name != "Tempo blocks" || first.Reps != 4 ||
		first.RepDistanceM != nil || first.RepSec == nil || *first.RepSec != 300 ||
		first.RestSec != 60 || first.SportID != "run" ||
		!first.CreatedAt.Equal(time.Date(2026, time.December, 7, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("newest rebuilt plan = %+v", first)
	}
	second := plans[1]
	if second.ID != "wp_0123456789abcdef" || second.Name != "Tue intervals" || second.Reps != 6 ||
		second.RepDistanceM == nil || *second.RepDistanceM != 400 || second.RepSec != nil ||
		second.RestSec != 90 || second.SportID != "run" ||
		!second.CreatedAt.Equal(time.Date(2026, time.December, 6, 6, 58, 0, 0, time.UTC)) {
		t.Fatalf("older rebuilt plan = %+v", second)
	}
}
