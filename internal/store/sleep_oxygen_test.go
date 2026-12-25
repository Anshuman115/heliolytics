package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestSleepOxygenRoundTripAndPrecedence(t *testing.T) {
	st := newTestStore(t)
	day := health.Day(2026, time.June, 22)
	belong := day
	seedSession(t, st, "oxygen-a", day.Add(-time.Hour), day.Add(12*time.Hour))
	seedSession(t, st, "oxygen-b", day.Add(-time.Hour), day.Add(13*time.Hour))

	night := health.SleepOxygenNight{BelongTime: belong, EventCount: 4}
	write := func(session string, observedAt time.Time, n health.SleepOxygenNight) Mutation {
		t.Helper()
		var out Mutation
		mustTx(t, st, func(tx *Tx) error {
			var err error
			out, err = writeTable(context.Background(), tx, sleepOxygenNightTable, []health.SleepOxygenNight{n}, session, observedAt)
			return err
		})
		return out
	}
	if mut := write("oxygen-a", day.Add(time.Hour), night); mut.Changed {
		t.Fatal("0x4A must not report a mutation")
	}
	want := fmt.Sprintf("%d:4:false:2026-06-22", belong.Unix())
	if got := scalarString(t, st, `SELECT extract(epoch FROM belong_time)::bigint || ':' ||
		event_count || ':' || out_of_range || ':' || day_key::text FROM sleep_oxygen_nights`); got != want {
		t.Fatalf("night = %s, want %s", got, want)
	}
	listed, err := st.ListBreathingNights(context.Background(), "2026-06-22", "2026-06-22")
	if err != nil || len(listed) != 1 || listed[0].DayKey != "2026-06-22" || listed[0].EventCount != 4 {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}

	newerNight := night
	newerNight.EventCount = 7
	write("oxygen-b", day.Add(2*time.Hour), newerNight)
	write("oxygen-a", day.Add(30*time.Minute), night)
	if got := scalarString(t, st, `SELECT event_count || ':' || session_id FROM sleep_oxygen_nights`); got != "7:oxygen-b" {
		t.Fatalf("precedence = %s, want newer oxygen-b", got)
	}
}

func TestSleepOxygenFlaggedRowsStayOutOfServedReads(t *testing.T) {
	st := newTestStore(t)
	day := health.Day(2026, time.June, 22)
	seedSession(t, st, "oxygen-flagged", day.Add(-time.Hour), day.Add(time.Hour))
	flagged := health.SleepOxygenNight{
		BelongTime: day, EventCount: 6, OutOfRange: true,
	}
	mustTx(t, st, func(tx *Tx) error {
		_, err := writeTable(context.Background(), tx, sleepOxygenNightTable,
			[]health.SleepOxygenNight{flagged}, "oxygen-flagged", day.Add(time.Hour))
		return err
	})
	if n := countRows(t, st, "sleep_oxygen_nights"); n != 1 {
		t.Fatalf("flagged rows = %d, want 1", n)
	}
	listed, err := st.ListBreathingNights(context.Background(), "2026-06-22", "2026-06-22")
	if err != nil || len(listed) != 0 {
		t.Fatalf("served nights = %+v, err = %v, want none", listed, err)
	}
}
