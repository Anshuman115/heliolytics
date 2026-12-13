package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestHRFlatSourceValidationAndTimezone(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC)
	seedSession(t, st, "flat-check", at.Add(-time.Hour), at.Add(time.Hour))

	// 0x02 uses the 25..250 activity range; 0x4C and 0x55 use 30..220.
	for _, tc := range []struct {
		source string
		bpm    int
	}{
		{health.TypeHRManual, 24},
		{health.TypeHRManual, 251},
		{health.TypeHRFlatOlder, 29},
		{health.TypeHRFlatOlder, 221},
		{health.TypeHRFlat, 29},
		{health.TypeHRFlat, 221},
	} {
		err := st.WithTx(ctx, func(tx *Tx) error {
			_, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{{
				At: at, Source: tc.source, BPM: tc.bpm,
			}}, "flat-check", at)
			return err
		})
		var invalid *InvalidRowError
		if !errors.As(err, &invalid) {
			t.Fatalf("normalize unflagged %s bpm=%d err=%v, want InvalidRowError", tc.source, tc.bpm, err)
		}
	}

	// The same values are valid for 0x02 at the edges of its own range.
	mustTx(t, st, func(tx *Tx) error {
		_, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{
			{At: at, Source: health.TypeHRManual, BPM: 25, TZQuarterHours: 22},
			{At: at.Add(time.Second), Source: health.TypeHRManual, BPM: 250, TZQuarterHours: -20},
			{At: at, Source: health.TypeHRFlatOlder, BPM: 30},
			{At: at, Source: health.TypeHRFlat, BPM: 220},
		}, "flat-check", at)
		return err
	})
	rows, err := st.ListHighResolutionHeartRate(ctx, at, at.Add(2*time.Second))
	if err != nil {
		t.Fatalf("ListHighResolutionHeartRate: %v", err)
	}
	want := []health.HeartRateSample{
		{At: at, Source: health.TypeHRManual, BPM: 25, TZQuarterHours: 22},
		{At: at, Source: health.TypeHRFlatOlder, BPM: 30},
		{At: at, Source: health.TypeHRFlat, BPM: 220},
		{At: at.Add(time.Second), Source: health.TypeHRManual, BPM: 250, TZQuarterHours: -20},
	}
	if len(rows) != len(want) {
		t.Fatalf("high resolution rows = %+v, want %+v", rows, want)
	}
	for i := range want {
		if !rows[i].At.Equal(want[i].At) || rows[i].Source != want[i].Source ||
			rows[i].BPM != want[i].BPM || rows[i].TZQuarterHours != want[i].TZQuarterHours {
			t.Fatalf("row[%d] = %+v, want %+v", i, rows[i], want[i])
		}
	}
}

func TestIntensityHeartRatePicksOneSourcePerMinute(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	min1 := time.Date(2026, 10, 5, 10, 0, 0, 0, time.UTC)
	seedSession(t, st, "intensity-s", min1.Add(-time.Hour), min1.Add(time.Hour))

	// Every minute carries 0x01, 0x55, 0x4C and 0x57 except where noted; a
	// higher-priority source that is flagged or missing yields to the next.
	mustTx(t, st, func(tx *Tx) error {
		var rows []health.HeartRateSample
		add := func(minute time.Time, source string, bpm int, flagged bool) {
			rows = append(rows, health.HeartRateSample{
				At: minute.Add(5 * time.Second), Source: source, BPM: bpm, OutOfRange: flagged,
			})
		}
		// Minute 1: all four eligible, 0x57 wins.
		for _, s := range []struct {
			source string
			bpm    int
		}{{health.TypeActivity, 60}, {health.TypeHRFlat, 70}, {health.TypeHRFlatOlder, 80}, {health.TypeHRBlocks, 90}} {
			add(min1, s.source, s.bpm, false)
		}
		// Minute 2: no 0x57, 0x4C wins over 0x55 and 0x01.
		add(min1.Add(time.Minute), health.TypeActivity, 61, false)
		add(min1.Add(time.Minute), health.TypeHRFlat, 71, false)
		add(min1.Add(time.Minute), health.TypeHRFlatOlder, 81, false)
		// Minute 3: 0x57 and 0x4C flagged, 0x55 wins.
		add(min1.Add(2*time.Minute), health.TypeActivity, 62, false)
		add(min1.Add(2*time.Minute), health.TypeHRFlat, 72, false)
		add(min1.Add(2*time.Minute), health.TypeHRFlatOlder, 82, true)
		add(min1.Add(2*time.Minute), health.TypeHRBlocks, 92, true)
		// Minute 4: only 0x01.
		add(min1.Add(3*time.Minute), health.TypeActivity, 63, false)
		// Minute 5: only a manual spot reading, which never feeds intensity.
		add(min1.Add(4*time.Minute), health.TypeHRManual, 99, false)
		_, err := writeTable(ctx, tx, heartRateTable, rows, "intensity-s", min1.Add(10*time.Minute))
		return err
	})

	got, err := st.ListIntensityHeartRate(ctx, min1, min1.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("ListIntensityHeartRate: %v", err)
	}
	want := []HeartRateMinuteMean{
		{MinuteAt: min1, Source: health.TypeHRBlocks, BPM: 90},
		{MinuteAt: min1.Add(time.Minute), Source: health.TypeHRFlatOlder, BPM: 81},
		{MinuteAt: min1.Add(2 * time.Minute), Source: health.TypeHRFlat, BPM: 72},
		{MinuteAt: min1.Add(3 * time.Minute), Source: health.TypeActivity, BPM: 63},
	}
	if len(got) != len(want) {
		t.Fatalf("intensity minutes = %+v, want %+v", got, want)
	}
	for i := range want {
		if !got[i].MinuteAt.Equal(want[i].MinuteAt) || got[i].Source != want[i].Source || got[i].BPM != want[i].BPM {
			t.Fatalf("minute[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}
