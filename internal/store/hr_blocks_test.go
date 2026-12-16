package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestHRBlocksSourceValidationAndDatabaseConstraints(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	seedSession(t, st, "hr-check", at.Add(-time.Hour), at.Add(time.Hour))

	// Normalization rejects unflagged 0x57 values of 29 and 221.
	for _, bpm := range []int{29, 221} {
		err := st.WithTx(ctx, func(tx *Tx) error {
			_, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{{
				At: at, Source: health.TypeHRBlocks, BPM: bpm,
			}}, "hr-check", at)
			return err
		})
		var invalid *InvalidRowError
		if !errors.As(err, &invalid) {
			t.Fatalf("normalize unflagged 0x57 bpm=%d err=%v, want InvalidRowError", bpm, err)
		}
	}

	// Database constraints independently reject unflagged 0x57 values of 29 and 221,
	// while accepting unflagged 0x01 values of 29 and 221 and valid/flagged 0x57 rows.
	for _, bpm := range []int{29, 221} {
		if _, err := st.pool.Exec(ctx, `
			INSERT INTO heart_rate_samples (sampled_at, source, bpm, session_id, observed_at, out_of_range)
			VALUES ($1, '0x57', $2, 'hr-check', $1, false)`, at, bpm); err == nil {
			t.Fatalf("DB CHECK accepted unflagged 0x57 bpm=%d", bpm)
		}
	}

	// Unflagged 0x01 remains valid at 29 and 221; 0x57 accepts 30 and 220 and flagged 29/221/255.
	mustTx(t, st, func(tx *Tx) error {
		mut01, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			{At: at, Source: health.TypeActivity, BPM: 29},
			{At: at.Add(time.Minute), Source: health.TypeActivity, BPM: 221},
		}, "hr-check", at)
		if err != nil {
			return err
		}
		if !mut01.Changed || len(mut01.Days) != 1 || len(mut01.Intervals) != 2 {
			t.Fatalf("0x01 mutation = %+v", mut01)
		}
		mut57, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			{At: at, Source: health.TypeHRBlocks, BPM: 30},
			{At: at.Add(time.Second), Source: health.TypeHRBlocks, BPM: 220},
			{At: at.Add(2 * time.Second), Source: health.TypeHRBlocks, BPM: 29, OutOfRange: true},
			{At: at.Add(3 * time.Second), Source: health.TypeHRBlocks, BPM: 221, OutOfRange: true},
			{At: at.Add(4 * time.Second), Source: health.TypeHRBlocks, BPM: 255, OutOfRange: true},
		}, "hr-check", at)
		if err != nil {
			return err
		}
		if mut57.Changed || len(mut57.Days) != 0 || len(mut57.Intervals) != 0 {
			t.Fatalf("0x57 write touched rollup mutation: %+v", mut57)
		}
		return nil
	})
	if got := countRows(t, st, "heart_rate_samples"); got != 7 {
		t.Fatalf("heart_rate_samples count = %d, want 7", got)
	}
}

func TestHeartRateMinuteMeanViewAndQuery(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	min1 := time.Date(2026, 10, 2, 10, 0, 0, 0, time.UTC)
	min2 := min1.Add(time.Minute)
	seedSession(t, st, "mean-s", min1.Add(-time.Hour), min1.Add(time.Hour))

	mustTx(t, st, func(tx *Tx) error {
		_, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			// Minute 1: 80, 81, 82 -> mean 81; plus flagged 221 excluded; plus 0x01 sample kept separate.
			{At: min1.Add(5 * time.Second), Source: health.TypeHRBlocks, BPM: 80},
			{At: min1.Add(15 * time.Second), Source: health.TypeHRBlocks, BPM: 81},
			{At: min1.Add(25 * time.Second), Source: health.TypeHRBlocks, BPM: 82},
			{At: min1.Add(35 * time.Second), Source: health.TypeHRBlocks, BPM: 221, OutOfRange: true},
			{At: min1, Source: health.TypeActivity, BPM: 64},
			// Minute 2: 80, 81 -> truncated integer mean 80 (not rounded 81); plus flagged 29 excluded.
			{At: min2.Add(5 * time.Second), Source: health.TypeHRBlocks, BPM: 80},
			{At: min2.Add(20 * time.Second), Source: health.TypeHRBlocks, BPM: 81},
			{At: min2.Add(40 * time.Second), Source: health.TypeHRBlocks, BPM: 29, OutOfRange: true},
		}, "mean-s", min1.Add(10*time.Minute))
		return err
	})

	// Query the SQL view directly.
	rows, err := st.pool.Query(ctx, `
		SELECT minute_at AT TIME ZONE 'UTC', source, bpm
		FROM heart_rate_minute_mean
		ORDER BY minute_at ASC, source COLLATE "C" ASC`)
	if err != nil {
		t.Fatalf("query heart_rate_minute_mean view: %v", err)
	}
	defer rows.Close()

	type row struct {
		at     time.Time
		source string
		bpm    int16
	}
	var viewRows []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.at, &r.source, &r.bpm); err != nil {
			t.Fatal(err)
		}
		viewRows = append(viewRows, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []HeartRateMinuteMean{
		{MinuteAt: min1, Source: health.TypeActivity, BPM: 64},
		{MinuteAt: min1, Source: health.TypeHRBlocks, BPM: 81},
		{MinuteAt: min2, Source: health.TypeHRBlocks, BPM: 80},
	}
	if len(viewRows) != len(want) {
		t.Fatalf("view rows = %+v, want %+v", viewRows, want)
	}
	for i, w := range want {
		if !viewRows[i].at.Equal(w.MinuteAt) || viewRows[i].source != w.Source || int(viewRows[i].bpm) != w.BPM {
			t.Fatalf("view row[%d] = %+v, want %+v", i, viewRows[i], w)
		}
	}

	// Store.ListHeartRateMinuteMean across full range and sub-minute bounds.
	got, err := st.ListHeartRateMinuteMean(ctx, min1, min2.Add(time.Minute))
	if err != nil {
		t.Fatalf("ListHeartRateMinuteMean: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("ListHeartRateMinuteMean = %+v, want %+v", got, want)
	}
	for i, w := range want {
		if !got[i].MinuteAt.Equal(w.MinuteAt) || got[i].Source != w.Source || got[i].BPM != w.BPM {
			t.Fatalf("got[%d] = %+v, want %+v", i, got[i], w)
		}
	}

	// Sub-minute bounds [min1+30s, min2+30s): min1 has minute_at < min1+30s so only min2 matches cleanly.
	sub, err := st.ListHeartRateMinuteMean(ctx, min1.Add(30*time.Second), min2.Add(30*time.Second))
	if err != nil {
		t.Fatalf("sub-minute ListHeartRateMinuteMean: %v", err)
	}
	if len(sub) != 1 || !sub[0].MinuteAt.Equal(min2) || sub[0].BPM != 80 {
		t.Fatalf("sub-minute = %+v, want only min2=80", sub)
	}

	// A transaction's minute means see in-transaction writes and are empty on zero/negative width.
	mustTx(t, st, func(tx *Tx) error {
		inTx, err := listHeartRateMinuteMean(ctx, tx.q, min1, min2)
		if err != nil {
			return err
		}
		if len(inTx) != 2 || inTx[1].BPM != 81 {
			t.Fatalf("tx ListHeartRateMinuteMean = %+v, want 2 rows", inTx)
		}
		empty, err := listHeartRateMinuteMean(ctx, tx.q, min1, min1)
		if err != nil {
			return err
		}
		if len(empty) != 0 {
			t.Fatalf("zero-width range returned %+v", empty)
		}
		return nil
	})
}

func TestHRBlocksAcrossUploadPrecedence(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 3, 12, 0, 5, 0, time.UTC)
	seedSession(t, st, "s-old", at.Add(-2*time.Hour), at.Add(time.Hour))
	seedSession(t, st, "s-mid", at.Add(-2*time.Hour), at.Add(2*time.Hour))
	seedSession(t, st, "s-late", at.Add(-2*time.Hour), at.Add(3*time.Hour))

	// Eligible old (70) -> newer flagged (255) -> newer eligible (92).
	mustTx(t, st, func(tx *Tx) error {
		if _, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			{At: at, Source: health.TypeHRBlocks, BPM: 70},
		}, "s-old", at.Add(time.Hour)); err != nil {
			return err
		}
		if _, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			{At: at, Source: health.TypeHRBlocks, BPM: 255, OutOfRange: true},
		}, "s-mid", at.Add(2*time.Hour)); err != nil {
			return err
		}
		return nil
	})
	if bpm := scalarInt(t, st, `SELECT bpm FROM heart_rate_samples WHERE source = '0x57' AND NOT out_of_range`); bpm != 70 {
		t.Fatalf("eligible bpm displaced by later flagged = %d, want 70", bpm)
	}

	// Earlier observation cannot replace later eligible, and later eligible replaces earlier eligible.
	mustTx(t, st, func(tx *Tx) error {
		if _, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			{At: at, Source: health.TypeHRBlocks, BPM: 92},
		}, "s-late", at.Add(3*time.Hour)); err != nil {
			return err
		}
		if _, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			{At: at, Source: health.TypeHRBlocks, BPM: 60},
		}, "s-old", at.Add(time.Hour)); err != nil {
			return err
		}
		return nil
	})
	if bpm := scalarInt(t, st, `SELECT bpm FROM heart_rate_samples WHERE source = '0x57' AND NOT out_of_range`); bpm != 92 {
		t.Fatalf("eligible bpm = %d, want 92", bpm)
	}
	if n := countRows(t, st, "heart_rate_samples"); n != 2 {
		t.Fatalf("heart_rate_samples count = %d, want 2 (1 eligible + 1 flagged)", n)
	}
}
