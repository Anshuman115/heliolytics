package store

import (
	"context"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestDeviceInfoRoundTrip(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if got, err := st.LatestStrapAuthInfo(ctx); err == nil || got != nil {
		t.Fatalf("empty auth read = %+v, %v, want a not-found error", got, err)
	}

	started := time.Date(2026, 6, 22, 0, 0, 0, 0, time.UTC)
	meta := SessionMeta{
		ID: "device", DeviceMAC: "02:00:00:00:00:01",
		StartedAt: started, EndedAt: started.Add(time.Hour), ReceivedAt: started.Add(2 * time.Hour),
	}
	first := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	second := first.Add(time.Minute)
	auth := []health.StrapAuthInfo{
		{
			EntryIndex: 0, ReceivedAt: first, Status: 1,
			Version: new(1), APILevel: new(2), AllowLocalBinding: new(0), SupportsPrepareBind: new(1),
			BoundAppIDs: []int{0, 7}, SupportsDeviceReady: new(1), Raw: []byte{0x10},
		},
		{
			EntryIndex: 1, ReceivedAt: second, Status: 0, Raw: []byte{0x10},
		},
	}
	sizes := []health.StrapConnectionSize{{EntryIndex: 2, ReceivedAt: second, N: 244, Raw: []byte{0x02}}}
	mustTx(t, st, func(tx *Tx) error {
		if _, err := tx.writeSession(ctx, meta, []byte(`{}`), nil); err != nil {
			return err
		}
		return tx.writeDeviceInfo(ctx, meta, auth, sizes)
	})

	got, err := st.LatestStrapAuthInfo(ctx)
	if err != nil {
		t.Fatalf("latest auth: %v", err)
	}
	if got.EntryIndex != 1 || got.Status != 0 || got.Version != nil || got.BoundAppIDs != nil {
		t.Fatalf("latest auth = %+v, want the later status-0 row", got)
	}

	mustTx(t, st, func(tx *Tx) error {
		return tx.writeDeviceInfo(ctx, meta, auth[:1], sizes)
	})
	got, err = st.LatestStrapAuthInfo(ctx)
	if err != nil {
		t.Fatalf("latest auth after rerun: %v", err)
	}
	if got.EntryIndex != 1 {
		t.Fatalf("entry index = %d, want the conflicting earlier row skipped", got.EntryIndex)
	}
	if got := countRows(t, st, "strap_auth_info"); got != 2 {
		t.Fatalf("auth rows = %d, want 2", got)
	}

	size, err := st.LatestStrapConnectionSize(ctx)
	if err != nil {
		t.Fatalf("latest connection size: %v", err)
	}
	if size.N != 244 || size.EntryIndex != 2 {
		t.Fatalf("connection size = %+v", size)
	}
}

func TestDeviceInfoRejectsOrphanSession(t *testing.T) {
	st := newTestStore(t)
	meta := SessionMeta{
		ID: "missing", DeviceMAC: "02:00:00:00:00:01",
		StartedAt: time.Now(), EndedAt: time.Now(),
	}
	err := st.WithTx(context.Background(), func(tx *Tx) error {
		return tx.writeDeviceInfo(context.Background(), meta,
			[]health.StrapAuthInfo{{EntryIndex: 0, ReceivedAt: time.Now(), Status: 1, Raw: []byte{0x10}}},
			[]health.StrapConnectionSize{{EntryIndex: 1, ReceivedAt: time.Now(), N: 1, Raw: []byte{0x02}}})
	})
	if err == nil {
		t.Fatal("orphan device rows were written")
	}
}
