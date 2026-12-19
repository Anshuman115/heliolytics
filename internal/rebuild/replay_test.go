package rebuild

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/store"
	"github.com/Anshuman115/heliolytics/internal/testutil"
	"github.com/jackc/pgx/v5"
)

const fixtureDir = "../parse/testdata/real-dumpp-2026-06"

type workoutFixture struct {
	meta  store.SessionMeta
	blobs map[string][]byte
}

func loadFixture(t *testing.T) workoutFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtureDir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var session struct {
		SessionID string    `json:"sessionId"`
		StartedAt time.Time `json:"startedAt"`
		EndedAt   time.Time `json:"endedAt"`
		DeviceMAC string    `json:"deviceMac"`
	}
	if err := json.Unmarshal(raw, &session); err != nil {
		t.Fatal(err)
	}
	out := workoutFixture{
		meta: store.SessionMeta{ID: session.SessionID, DeviceMAC: session.DeviceMAC,
			StartedAt: session.StartedAt, EndedAt: session.EndedAt},
		blobs: map[string][]byte{},
	}
	for _, code := range []string{"0x05", "0x06"} {
		if out.blobs[code], err = os.ReadFile(filepath.Join(fixtureDir, code+"_raw.bin")); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.New(context.Background(), testutil.NewDB(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

func replayInto(t *testing.T, source, target *store.Store) {
	t.Helper()
	ctx := context.Background()
	if err := source.WithReadOnlyTx(ctx, func(src *store.Tx) error {
		return target.WithTx(ctx, func(dst *store.Tx) error {
			return replay(ctx, src, dst, nil, nil)
		})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRunSummaryReuploadKeepsTrackLinkedDetailCoverage(t *testing.T) {
	ctx := context.Background()
	source := openStore(t)
	fixture := loadFixture(t)
	detailed := fixture.meta
	detailed.ID = "detailed-workout"
	catalog := []byte(`{"chunked":[{"code":"0x05","status":"ok"},{"code":"0x06","status":"ok","roundSegments":[{"byteOffset":0,"workoutTrackId":1782094816}]}]}`)
	blobs := map[string][]byte{"0x05": fixture.blobs["0x05"], "0x06": fixture.blobs["0x06"]}
	if _, err := ingest.Run(ctx, source, detailed, catalog, blobs); err != nil {
		t.Fatal(err)
	}
	before, err := source.GetCoverage(ctx)
	if err != nil || before.Types["0x06"] == nil {
		t.Fatalf("detailed coverage = %+v, err=%v", before, err)
	}
	summary := detailed
	summary.ID = "summary-workout"
	summary.EndedAt = summary.EndedAt.Add(time.Hour)
	result, err := ingest.Run(ctx, source, summary,
		[]byte(`{"chunked":[{"code":"0x05","status":"ok"}]}`),
		map[string][]byte{"0x05": fixture.blobs["0x05"]})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Types) != 1 || result.Types["0x05"].DataThrough == nil {
		t.Fatalf("summary response types = %+v, want only surviving 0x05", result.Types)
	}
	assertCoverage := func(t *testing.T, st *store.Store) {
		t.Helper()
		coverage, err := st.GetCoverage(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if coverage.Types["0x06"] == nil || !coverage.Types["0x06"].Equal(*before.Types["0x06"]) {
			t.Errorf("detail coverage = %v, want %v kept through its track id", coverage.Types["0x06"], before.Types["0x06"])
		}
		if coverage.Types["0x05"] == nil || !coverage.Types["0x05"].Equal(*before.Types["0x05"]) {
			t.Errorf("summary coverage = %v, want %v", coverage.Types["0x05"], before.Types["0x05"])
		}
	}
	t.Run("live", func(t *testing.T) { assertCoverage(t, source) })
	t.Run("replay", func(t *testing.T) {
		target := openStore(t)
		replayInto(t, source, target)
		assertCoverage(t, target)
	})
}

func TestRunNanosecondEnvelopeRetryAndReplay(t *testing.T) {
	ctx := context.Background()
	source := openStore(t)
	fixture := loadFixture(t)
	meta := fixture.meta
	meta.StartedAt = meta.StartedAt.Add(123456789 * time.Nanosecond)
	meta.EndedAt = meta.EndedAt.Add(123456789 * time.Nanosecond)
	catalog := []byte(`{"chunked":[{"code":"0x05","status":"ok"}]}`)
	blobs := map[string][]byte{"0x05": fixture.blobs["0x05"]}
	if _, err := ingest.Run(ctx, source, meta, catalog, blobs); err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.Run(ctx, source, meta, catalog, blobs); err != nil {
		t.Fatalf("identical nanosecond envelope retry: %v", err)
	}
	changed := meta
	changed.EndedAt = changed.EndedAt.Add(time.Microsecond)
	if _, err := ingest.Run(ctx, source, changed, catalog, blobs); !errors.Is(err, store.ErrSessionConflict) {
		t.Fatalf("changed envelope error = %v, want session conflict", err)
	}
	target := openStore(t)
	replayInto(t, source, target)
	if _, err := ingest.Run(ctx, target, meta, catalog, blobs); err != nil {
		t.Fatalf("original envelope retry after replay: %v", err)
	}
}

func TestReplayRejectsCorruptedSourceBlob(t *testing.T) {
	ctx := context.Background()
	fixture := loadFixture(t)
	sourceDSN := testutil.NewDB(t)
	source, err := store.New(ctx, sourceDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(source.Close)
	if _, err := ingest.Run(ctx, source, fixture.meta, []byte(`{"chunked":[{"code":"0x05","status":"ok"},{"code":"0x06","status":"ok"}]}`), fixture.blobs); err != nil {
		t.Fatalf("seed: %v", err)
	}
	conn, err := pgx.Connect(ctx, sourceDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, `UPDATE raw_blobs SET payload = payload || '\x00'::bytea WHERE type_code = '0x05'`); err != nil {
		t.Fatalf("corrupt: %v", err)
	}

	target := openStore(t)
	err = source.WithReadOnlyTx(ctx, func(src *store.Tx) error {
		return target.WithTx(ctx, func(dst *store.Tx) error {
			return replay(ctx, src, dst, nil, nil)
		})
	})
	var invalid *store.InvalidRowError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v, want a raw blob hash mismatch", err)
	}
	coverage, err := target.GetCoverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if coverage.LastIngestAt != nil {
		t.Fatalf("target coverage = %+v, want no replayed session", coverage)
	}
}
