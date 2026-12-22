package store

import (
	"context"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestTemperatureWearFollowsActivityOffWristFlag(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 1, 2, 30, 0, 0, time.UTC)
	observedAt := at.Add(time.Hour)
	seedSession(t, st, "wear-proxy", at.Add(-time.Hour), observedAt)

	mustTx(t, st, func(tx *Tx) error {
		_, err := tx.writeTemperature(ctx, []health.TemperatureSample{{At: at, CentiC: 3627}}, "wear-proxy", observedAt)
		return err
	})
	if got := temperatureWear(t, st, at); got != false {
		t.Fatal("wear set without any activity minute")
	}

	written := observedAt
	writeActivity := func(record health.ActivityMinute) {
		t.Helper()
		written = written.Add(time.Second)
		mustTx(t, st, func(tx *Tx) error {
			return writeActivityMinutes(ctx, tx.q, []health.ActivityMinute{record}, "wear-proxy", written)
		})
	}
	writeActivity(health.ActivityMinute{At: at, Raw: [8]byte{1, 90}})
	mut := refreshWearProxy(t, st, at)
	if !mut.Changed {
		t.Fatal("wear flip did not report a change")
	}
	if got := temperatureWear(t, st, at); !got {
		t.Fatal("worn activity minute without heart rate did not set wear")
	}
	if got := storedCenti(t, st, at); got != 3627 {
		t.Fatalf("stored centi-degrees = %d, want 3627", got)
	}

	writeActivity(health.ActivityMinute{At: at, Raw: [8]byte{3, 90}})
	refreshWearProxy(t, st, at)
	if got := temperatureWear(t, st, at); got {
		t.Fatal("off-wrist activity minute kept wear")
	}

	for _, record := range []health.ActivityMinute{
		{At: at, Raw: [8]byte{1, 90}, OutOfRange: true},
		{At: at, Raw: [8]byte{255, 255, 255, 255, 255, 255, 255, 255}, Blank: true},
	} {
		writeActivity(record)
		refreshWearProxy(t, st, at)
		if got := temperatureWear(t, st, at); got {
			t.Fatalf("activity %+v marked the temperature on-wrist", record)
		}
	}
}

func TestTemperatureWearRange(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 1, 5, 0, 0, 0, time.UTC)
	observedAt := at.Add(time.Hour)
	seedSession(t, st, "wear-range", at.Add(-2*time.Hour), observedAt)
	mustTx(t, st, func(tx *Tx) error {
		return writeActivityMinutes(ctx, tx.q, []health.ActivityMinute{{At: at, Raw: [8]byte{1, 90}}}, "wear-range", observedAt)
	})

	cases := []struct {
		name    string
		centi   int
		flag    bool
		onWrist bool
	}{
		{"zero", 0, false, true},
		{"low edge", 2990, false, true},
		{"high edge", 5000, false, true},
		{"above served range", 5001, true, false},
		{"negative", -1, true, false},
		{"out of range", 3300, true, false},
	}
	for i, tc := range cases {
		when := at.Add(time.Duration(i+1) * 2 * time.Minute)
		mustTx(t, st, func(tx *Tx) error {
			if err := writeActivityMinutes(ctx, tx.q, []health.ActivityMinute{{At: when, Raw: [8]byte{1, 90}}}, "wear-range", observedAt); err != nil {
				return err
			}
			_, err := tx.writeTemperature(ctx, []health.TemperatureSample{{At: when, CentiC: tc.centi, OutOfRange: tc.flag}}, "wear-range", observedAt)
			return err
		})
		refreshWearProxy(t, st, when)
		if got := temperatureWear(t, st, when); got != tc.onWrist {
			t.Fatalf("%s: on_wrist = %v, want %v", tc.name, got, tc.onWrist)
		}
	}
}

func refreshWearProxy(t *testing.T, st *Store, at time.Time) Mutation {
	t.Helper()
	var out Mutation
	mustTx(t, st, func(tx *Tx) error {
		var err error
		out, err = tx.RecomputeTemperatureWear(context.Background(), at, at.Add(time.Minute))
		return err
	})
	return out
}

func temperatureWear(t *testing.T, st *Store, at time.Time) bool {
	t.Helper()
	var onWrist bool
	if err := st.pool.QueryRow(context.Background(),
		`SELECT on_wrist FROM temperature_samples WHERE sampled_at = $1`, at).Scan(&onWrist); err != nil {
		t.Fatalf("read on_wrist: %v", err)
	}
	return onWrist
}

func storedCenti(t *testing.T, st *Store, at time.Time) int {
	t.Helper()
	var centi int
	if err := st.pool.QueryRow(context.Background(),
		`SELECT (celsius * 100)::int FROM temperature_samples WHERE sampled_at = $1`, at).Scan(&centi); err != nil {
		t.Fatalf("read celsius: %v", err)
	}
	return centi
}
