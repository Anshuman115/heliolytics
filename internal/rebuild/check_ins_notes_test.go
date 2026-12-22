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

func TestRebuildCarriesCheckInsAndNotes(t *testing.T) {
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
	if _, err := conn.Exec(ctx, `INSERT INTO check_ins (day_key, score, answered_at)
		VALUES ('2026-12-06', 4, '2026-12-06T06:58:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO notes (day_key, slot, text) VALUES
		('2026-11-30', 'today.today', 'you today'),
		('2026-11-30', 'health-metrics.steps', 'a short walk helps')`); err != nil {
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

	day := time.Date(2026, time.December, 6, 0, 0, 0, 0, time.UTC)
	checkIn, err := target.GetCheckIn(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	wantAnsweredAt := time.Date(2026, time.December, 6, 6, 58, 0, 0, time.UTC)
	if checkIn == nil || checkIn.Score != 4 || !checkIn.AnsweredAt.Equal(wantAnsweredAt) {
		t.Fatalf("rebuilt check-in = %+v, want score 4 at %v", checkIn, wantAnsweredAt)
	}

	notesDay := time.Date(2026, time.November, 30, 0, 0, 0, 0, time.UTC)
	notes, err := target.GetNotes(ctx, notesDay)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 || notes["today.today"] != "you today" ||
		notes["health-metrics.steps"] != "a short walk helps" {
		t.Fatalf("rebuilt notes = %v", notes)
	}
}
