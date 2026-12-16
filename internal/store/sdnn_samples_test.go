package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestSdnnSamplesRoundTripAndFlaggedRows(t *testing.T) {
	st := newTestStore(t)
	day := health.Day(2026, time.October, 1)
	seedSession(t, st, "sdnn-round-trip", day.Add(-time.Hour), day.Add(23*time.Hour))
	observedAt := day.Add(12 * time.Hour)

	rows := []health.SDNNSample{
		{At: day.Add(time.Hour), TZQuarterHours: 22, SDNNCentiMS: 3000},
		{At: day.Add(2 * time.Hour), TZQuarterHours: -20, SDNNCentiMS: 5000},
		{At: day.Add(3 * time.Hour), TZQuarterHours: 22, SDNNCentiMS: 99, OutOfRange: true},
		{At: day.Add(4 * time.Hour), TZQuarterHours: 22, SDNNCentiMS: 40001, OutOfRange: true},
	}
	mut, err := func() (Mutation, error) {
		var out Mutation
		err := st.WithTx(context.Background(), func(tx *Tx) error {
			var err error
			out, err = writeTable(context.Background(), tx, sdnnTable, rows, "sdnn-round-trip", observedAt)
			return err
		})
		return out, err
	}()
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if !mut.Changed {
		t.Fatal("new eligible SDNN sample did not report a change")
	}
	wantEligible := fmt.Sprintf("%d:22:3000:false,%d:-20:5000:false",
		day.Add(time.Hour).Unix(), day.Add(2*time.Hour).Unix())
	if got := scalarString(t, st, `SELECT string_agg(extract(epoch FROM sampled_at)::bigint || ':' || tz_quarter_hours || ':' || sdnn_centi_ms || ':' || out_of_range, ',' ORDER BY sampled_at) FROM sdnn_samples WHERE NOT out_of_range`); got != wantEligible {
		t.Fatalf("eligible rows = %s, want %s", got, wantEligible)
	}
	if got := scalarInt(t, st, `SELECT count(*) FROM sdnn_samples WHERE out_of_range`); got != 2 {
		t.Fatalf("flagged rows = %d, want 2", got)
	}
	if got := scalarInt(t, st, `SELECT sdnn_centi_ms::int FROM sdnn_samples WHERE sampled_at = $1`, day.Add(4*time.Hour)); got != 40001 {
		t.Fatalf("flagged raw value = %d, want 40001", got)
	}
	if got := scalarInt(t, st, `SELECT tz_quarter_hours FROM sdnn_samples WHERE sampled_at = $1`, day.Add(2*time.Hour)); got != -20 {
		t.Fatalf("signed timezone = %d, want -20", got)
	}

	days, err := st.ListSdnnDays(context.Background(), "2026-10-01", "2026-10-01")
	if err != nil {
		t.Fatalf("list days: %v", err)
	}
	if len(days) != 1 || days[0].DayKey != "2026-10-01" || days[0].MeanMs != 40 || days[0].LastMs != 50 {
		t.Fatalf("days = %+v, want mean 40 and last 50", days)
	}
}

func TestSdnnSamplesRejectUnflaggedOutOfRange(t *testing.T) {
	st := newTestStore(t)
	day := health.Day(2026, time.October, 1)
	seedSession(t, st, "sdnn-range", day.Add(-time.Hour), day.Add(time.Hour))

	for _, value := range []int64{-1, 0, 99, 40001, 4294967296} {
		err := st.WithTx(context.Background(), func(tx *Tx) error {
			_, err := writeTable(context.Background(), tx, sdnnTable,
				[]health.SDNNSample{{At: day.Add(time.Hour), SDNNCentiMS: value}}, "sdnn-range", day.Add(time.Hour))
			return err
		})
		var invalid *InvalidRowError
		if !errors.As(err, &invalid) {
			t.Fatalf("centi=%d err = %v, want an invalid row error", value, err)
		}
	}
	if n := countRows(t, st, "sdnn_samples"); n != 0 {
		t.Fatalf("rows after rejected writes = %d, want 0", n)
	}
}
