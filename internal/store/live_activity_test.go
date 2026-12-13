package store

import (
	"context"
	"testing"
)

func TestLiveActivityLatestAndRangeOrder(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	seedDaily(t, st, `
		INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog) VALUES
			('live-a', '02:00:00:00:00:01', '2026-06-21T00:00:00Z', '2026-06-21T00:00:00Z', '{}'),
			('live-b', '02:00:00:00:00:01', '2026-06-21T00:00:00Z', '2026-06-21T00:00:00Z', '{}');
		INSERT INTO live_activity_snapshots (
			session_id, entry_index, received_at, source, status, flags, steps, distance_m, calories_kcal, raw, observed_at
		) VALUES
			('live-a', 0, '2026-06-20T18:40:00Z', 'push', NULL, 12, 100, 10, 1, '\x07', '2026-06-21T00:00:00Z'),
			('live-a', 1, '2026-06-21T05:00:00Z', 'reply', 1, 12, 200, 20, 2, '\x04', '2026-06-21T00:00:00Z'),
			('live-b', 0, '2026-06-21T05:00:00Z', 'push', NULL, 12, 300, 30, 3, '\x07', '2026-06-21T00:00:00Z'),
			('live-b', 1, '2026-06-21T05:00:00Z', 'push', NULL, 12, 400, 40, 4, '\x07', '2026-06-21T00:00:00Z')`)

	// 2026-06-20T18:40:00Z is 2026-06-21 00:10 IST, so the day holds all four.
	latest, err := st.LatestLiveActivity(ctx, "2026-06-21")
	if err != nil || latest == nil || latest.Steps != 400 || latest.SessionID != "live-b" || latest.EntryIndex != 1 {
		t.Fatalf("latest = %+v err=%v, want live-b entry 1", latest, err)
	}
	rows, err := st.ListLiveActivity(ctx, "2026-06-21", "2026-06-21")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var steps []int64
	for _, row := range rows {
		steps = append(steps, row.Steps)
	}
	want := []int64{100, 200, 300, 400}
	if len(steps) != len(want) {
		t.Fatalf("range steps = %v, want %v", steps, want)
	}
	for i := range want {
		if steps[i] != want[i] {
			t.Fatalf("range steps = %v, want %v (ties by session then entry)", steps, want)
		}
	}

	// The IST boundary: 2026-06-20 18:29:59Z is still 2026-06-20 23:59:59 IST.
	seedDaily(t, st, `INSERT INTO live_activity_snapshots (
			session_id, entry_index, received_at, source, flags, steps, raw, observed_at
		) VALUES ('live-a', 2, '2026-06-20T18:29:59Z', 'push', 0, 7, '\x07', '2026-06-21T00:00:00Z')`)
	if previous, err := st.LatestLiveActivity(ctx, "2026-06-20"); err != nil || previous == nil || previous.Steps != 7 {
		t.Fatalf("previous day latest = %+v err=%v, want steps 7", previous, err)
	}
	if none, err := st.LatestLiveActivity(ctx, "2026-06-19"); err != nil || none != nil {
		t.Fatalf("empty day = %+v err=%v, want nil", none, err)
	}
	if _, err := st.LatestLiveActivity(ctx, "2026-13-01"); err == nil {
		t.Fatal("invalid day accepted")
	}
}

func TestLiveActivityConstraints(t *testing.T) {
	st := newTestStore(t)
	seedDaily(t, st, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('live-c', '02:00:00:00:00:01', now(), now(), '{}')`)
	for name, statement := range map[string]string{
		"push with status": `INSERT INTO live_activity_snapshots (session_id, entry_index, received_at, source, status, flags, steps, raw, observed_at)
			VALUES ('live-c', 0, now(), 'push', 1, 0, 1, '\x07', now())`,
		"reply without status": `INSERT INTO live_activity_snapshots (session_id, entry_index, received_at, source, flags, steps, raw, observed_at)
			VALUES ('live-c', 0, now(), 'reply', 0, 1, '\x04', now())`,
		"gait without its flag": `INSERT INTO live_activity_snapshots (session_id, entry_index, received_at, source, flags, steps, gait_raw, raw, observed_at)
			VALUES ('live-c', 0, now(), 'push', 0, 1, '\xaa', '\x07', now())`,
	} {
		t.Run(name, func(t *testing.T) {
			conn := st.pool
			if _, err := conn.Exec(context.Background(), statement); err == nil {
				t.Fatalf("constraint did not reject: %s", name)
			}
		})
	}
}
