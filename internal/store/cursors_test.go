package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func writeCursorUpload(t *testing.T, st *Store, id, mac string, cursors map[string]time.Time) {
	t.Helper()
	at := time.Date(2026, 6, 1, 1, 0, 0, 0, time.UTC)
	err := st.WithTx(context.Background(), func(tx *Tx) error {
		_, err := tx.WriteUpload(context.Background(), Upload{
			Meta:      SessionMeta{ID: id, DeviceMAC: mac, StartedAt: at, EndedAt: at},
			Catalog:   []byte(`{"chunked":[]}`),
			Blobs:     []RawBlob{{TypeCode: "0x57", Payload: []byte{1}}},
			TypeCodes: []string{"0x57"},
			Cursors:   cursors,
		})
		return err
	})
	if err != nil {
		t.Fatalf("WriteUpload %s: %v", id, err)
	}
}

func TestCursorsAdvanceOnlyForwardAndStaySeparateFromMeasuredTimes(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	march := time.Date(2026, 6, 1, 0, 5, 0, 0, time.UTC)
	later := march.Add(time.Hour)

	writeCursorUpload(t, st, "s1", "02:00:00:00:00:01", map[string]time.Time{"0x57": later})
	writeCursorUpload(t, st, "s2", "02:00:00:00:00:02", map[string]time.Time{"0x57": march})
	writeCursorUpload(t, st, "s3", "02:00:00:00:00:03", nil)

	cov, err := st.GetCoverage(ctx)
	if err != nil {
		t.Fatalf("GetCoverage: %v", err)
	}
	if got := cov.Cursors["0x57"]; !got.Equal(later) || len(cov.Cursors) != 1 {
		t.Fatalf("cursors = %v, want only 0x57 at %s", cov.Cursors, later)
	}
	if len(cov.Types) != len(health.MeasuredTypes) || cov.HasData || cov.DataThrough != nil {
		t.Fatalf("measured coverage changed by cursors: %+v", cov)
	}
	if n := countRows(t, st, "coverage"); n != 0 {
		t.Fatalf("coverage rows = %d, want 0", n)
	}
}

func TestCursorsRejectInvalidKeys(t *testing.T) {
	st := newTestStore(t)
	at := time.Date(2026, 6, 1, 1, 0, 0, 0, time.UTC)
	err := st.WithTx(context.Background(), func(tx *Tx) error {
		return tx.advanceCursors(context.Background(), map[string]time.Time{"bad key": at})
	})
	var row *InvalidRowError
	if !errors.As(err, &row) {
		t.Fatalf("err = %v, want an invalid row error", err)
	}
	if n := countRows(t, st, "transfer_cursors"); n != 0 {
		t.Fatalf("transfer_cursors rows = %d, want 0", n)
	}
}
