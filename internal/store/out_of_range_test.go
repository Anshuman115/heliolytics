package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func scalarBool(t *testing.T, st *Store, sql string, args ...any) bool {
	t.Helper()
	var out bool
	if err := st.pool.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return out
}

func scalarInt(t *testing.T, st *Store, sql string, args ...any) int {
	t.Helper()
	var out int
	if err := st.pool.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
	return out
}

// TestFlaggedSamplesAreStoredAndHiddenFromServedReads writes one value outside
// each table's check range with the flag set. The row must store, keep its raw
// value, and stay out of the readers that feed the API and the rollups.
func TestFlaggedSamplesAreStoredAndHiddenFromServedReads(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	seedSession(t, st, "flagged", at.Add(-time.Hour), at.Add(time.Hour))

	mustTx(t, st, func(tx *Tx) error {
		writes := []func() (Mutation, error){
			func() (Mutation, error) {
				return writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{{
					At: at, Source: health.TypeActivity, BPM: 300, OutOfRange: true,
				}}, "flagged", at)
			},
			func() (Mutation, error) {
				return writeTable(ctx, tx, stepTable, []health.StepSample{{
					At: at, Steps: 401, OutOfRange: true,
				}}, "flagged", at)
			},
			func() (Mutation, error) {
				return writeTable(ctx, tx, temperatureTable, []health.TemperatureSample{{
					At: at, CentiC: 6000, OutOfRange: true,
				}}, "flagged", at)
			},
			func() (Mutation, error) {
				return writeTable(ctx, tx, hrvTable, []health.HRVSample{{
					At: at, RMSSDMS: 0, OutOfRange: true,
				}}, "flagged", at)
			},
			func() (Mutation, error) {
				return writeTable(ctx, tx, stressTable, []health.StressSample{{
					At: at, Source: health.TypeStress, Stress: 150, OutOfRange: true,
				}}, "flagged", at)
			},
			func() (Mutation, error) {
				return writeTable(ctx, tx, respTable, []health.RespSample{{
					At: at, BRMin: 45, OutOfRange: true,
				}}, "flagged", at)
			},
			func() (Mutation, error) {
				return writeTable(ctx, tx, spo2Table, []health.SpO2Sample{{
					At: at, Source: health.TypeSpO2, Mode: health.SpO2ModeAuto, Pct: 60, OutOfRange: true,
				}}, "flagged", at)
			},
			func() (Mutation, error) {
				return writeTable(ctx, tx, workoutHRTable, []health.WorkoutHRSample{{
					TrackID: 1782094816, At: at, BPM: 250, OutOfRange: true,
				}}, "flagged", at)
			},
		}
		for _, write := range writes {
			if _, err := write(); err != nil {
				return err
			}
		}
		return nil
	})

	rows := []struct {
		table string
		value string
		want  int
	}{
		{"heart_rate_samples", "bpm", 300},
		{"step_samples", "steps", 401},
		{"temperature_samples", "(celsius * 100)::int", 6000},
		{"hrv_samples", "rmssd_ms::int", 0},
		{"stress_samples", "stress", 150},
		{"resp_samples", "br_min::int", 45},
		{"spo2_samples", "pct", 60},
		{"workout_hr_samples", "bpm", 250},
	}
	for _, row := range rows {
		if got := scalarInt(t, st, "SELECT "+row.value+" FROM "+row.table); got != row.want {
			t.Errorf("%s.%s = %d, want the raw %d", row.table, row.value, got, row.want)
		}
		if !scalarBool(t, st, "SELECT out_of_range FROM "+row.table) {
			t.Errorf("%s lost its out_of_range flag", row.table)
		}
	}

	from, to := at.Add(-time.Hour), at.Add(time.Hour)
	if got, err := listHeartRate(ctx, st.q, from, to); err != nil || len(got) != 0 {
		t.Errorf("served heart rate rows = %v, err = %v, want none", got, err)
	}
	if got, err := listSteps(ctx, st.q, from, to); err != nil || len(got) != 0 {
		t.Errorf("served step rows = %v, err = %v, want none", got, err)
	}
	if got, err := listTemperature(ctx, st.q, from, to); err != nil || len(got) != 0 {
		t.Errorf("served temperature rows = %v, err = %v, want none", got, err)
	}
	if got, err := listHRV(ctx, st.q, from, to); err != nil || len(got) != 0 {
		t.Errorf("served hrv rows = %v, err = %v, want none", got, err)
	}
	if got, err := listStress(ctx, st.q, from, to); err != nil || len(got) != 0 {
		t.Errorf("served stress rows = %v, err = %v, want none", got, err)
	}
	if got, err := listResp(ctx, st.q, from, to); err != nil || len(got) != 0 {
		t.Errorf("served respiration rows = %v, err = %v, want none", got, err)
	}
	if got, err := listSpO2(ctx, st.q, from, to); err != nil || len(got) != 0 {
		t.Errorf("served spo2 rows = %v, err = %v, want none", got, err)
	}
}

// TestUnflaggedOutOfRangeSamplesAreRejected keeps the value checks as the last
// line of defence for a row that is not flagged.
func TestUnflaggedOutOfRangeSamplesAreRejected(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	seedSession(t, st, "unflagged", at.Add(-time.Hour), at.Add(time.Hour))

	cases := []struct {
		name  string
		write func(*Tx) (Mutation, error)
	}{
		{"heart rate", func(tx *Tx) (Mutation, error) {
			return writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{{
				At: at, Source: health.TypeActivity, BPM: 300,
			}}, "unflagged", at)
		}},
		{"steps", func(tx *Tx) (Mutation, error) {
			return writeTable(ctx, tx, stepTable, []health.StepSample{{
				At: at, Steps: 401,
			}}, "unflagged", at)
		}},
		{"temperature", func(tx *Tx) (Mutation, error) {
			return writeTable(ctx, tx, temperatureTable, []health.TemperatureSample{{
				At: at, CentiC: 6000,
			}}, "unflagged", at)
		}},
		{"hrv", func(tx *Tx) (Mutation, error) {
			return writeTable(ctx, tx, hrvTable, []health.HRVSample{{
				At: at, RMSSDMS: 0,
			}}, "unflagged", at)
		}},
		{"stress", func(tx *Tx) (Mutation, error) {
			return writeTable(ctx, tx, stressTable, []health.StressSample{{
				At: at, Source: health.TypeStress, Stress: 150,
			}}, "unflagged", at)
		}},
		{"respiration", func(tx *Tx) (Mutation, error) {
			return writeTable(ctx, tx, respTable, []health.RespSample{{
				At: at, BRMin: 45,
			}}, "unflagged", at)
		}},
		{"spo2", func(tx *Tx) (Mutation, error) {
			return writeTable(ctx, tx, spo2Table, []health.SpO2Sample{{
				At: at, Source: health.TypeSpO2, Mode: health.SpO2ModeAuto, Pct: 60,
			}}, "unflagged", at)
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := st.WithTx(ctx, func(tx *Tx) error {
				_, err := test.write(tx)
				return err
			})
			var invalid *InvalidRowError
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v, want an invalid row error", err)
			}
		})
	}
	for _, table := range []string{
		"heart_rate_samples", "step_samples", "temperature_samples", "hrv_samples",
		"stress_samples", "resp_samples", "spo2_samples",
	} {
		if n := countRows(t, st, table); n != 0 {
			t.Errorf("%s rows after rejected writes = %d, want 0", table, n)
		}
	}
}

// TestFlaggedSamplesDoNotSupportDays covers the query and the view: a flagged
// row dated away from every other row must not add a canonical day.
func TestFlaggedSamplesDoNotSupportDays(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	far := day.AddDate(0, 0, 2)
	seedSession(t, st, "days", day.Add(-time.Hour), day.Add(time.Hour))

	mustTx(t, st, func(tx *Tx) error {
		if _, err := writeTable(ctx, tx, stepTable, []health.StepSample{{
			At: day.Add(9 * time.Hour), Steps: 100,
		}}, "days", day.Add(time.Hour)); err != nil {
			return err
		}
		_, err := writeTable(ctx, tx, stepTable, []health.StepSample{{
			At: far.Add(9 * time.Hour), Steps: 401, OutOfRange: true,
		}}, "days", day.Add(time.Hour))
		return err
	})

	supported := mustTxSupported(t, st, []time.Time{day, far})
	if len(supported) != 1 || supported[0].Format(health.DateLayout) != day.Format(health.DateLayout) {
		t.Fatalf("supported days = %v, want only %s", supported, day.Format(health.DateLayout))
	}
	if got := scalarInt(t, st, `SELECT count(*) FROM canonical_day_keys WHERE day_key = $1`,
		far.Format(health.DateLayout)); got != 0 {
		t.Errorf("canonical_day_keys has %d rows for the flagged day, want 0", got)
	}
}

func mustTxSupported(t *testing.T, st *Store, days []time.Time) []time.Time {
	t.Helper()
	var out []time.Time
	mustTx(t, st, func(tx *Tx) error {
		var err error
		out, err = tx.ListCanonicalDayKeys(context.Background(), days)
		return err
	})
	return out
}

// TestFlaggedSampleNeverReplacesOrIsReplacedByEligibleSample uploads a flagged
// and an eligible heart rate for one instant in both orders, from a newer and
// an older session. Both observations must stay stored, the served value must
// be the eligible one, and the flagged row must never start a mutation.
func TestFlaggedSampleNeverReplacesOrIsReplacedByEligibleSample(t *testing.T) {
	at := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	flagged := health.HeartRateSample{At: at, Source: health.TypeActivity, BPM: 300, OutOfRange: true}
	good := health.HeartRateSample{At: at, Source: health.TypeActivity, BPM: 70}

	for _, flaggedFirst := range []bool{true, false} {
		name := "eligible first"
		if flaggedFirst {
			name = "flagged first"
		}
		t.Run(name, func(t *testing.T) {
			st := newTestStore(t)
			ctx := context.Background()
			seedSession(t, st, "a", at.Add(-time.Hour), at.Add(time.Hour))
			seedSession(t, st, "b", at.Add(-time.Hour), at.Add(time.Hour))
			// The later observation wins for the eligible row, whichever order
			// the sessions arrive in.
			writeFlagged := func(tx *Tx, session string, obs time.Time) Mutation {
				m, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{flagged}, session, obs)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			writeGood := func(tx *Tx, session string, obs time.Time) Mutation {
				m, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{good}, session, obs)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			mustTx(t, st, func(tx *Tx) error {
				var flaggedMut Mutation
				if flaggedFirst {
					flaggedMut = writeFlagged(tx, "a", at.Add(2*time.Hour))
					writeGood(tx, "b", at.Add(time.Hour))
				} else {
					writeGood(tx, "b", at.Add(time.Hour))
					flaggedMut = writeFlagged(tx, "a", at.Add(2*time.Hour))
				}
				if flaggedMut.Changed || len(flaggedMut.Days) != 0 || len(flaggedMut.Intervals) != 0 {
					t.Errorf("flagged write mutation = %+v, want none", flaggedMut)
				}
				return nil
			})
			// An exact retry and a different flagged value from the same session
			// change nothing; a second session keeps its own flagged row.
			mustTx(t, st, func(tx *Tx) error {
				writeFlagged(tx, "a", at.Add(3*time.Hour))
				other := flagged
				other.BPM = 400
				if _, err := writeTable(ctx, tx, heartRateTable, []health.HeartRateSample{other}, "a", at.Add(4*time.Hour)); err != nil {
					t.Fatal(err)
				}
				writeFlagged(tx, "b", at.Add(5*time.Hour))
				return nil
			})

			if got := countRows(t, st, "heart_rate_samples"); got != 3 {
				t.Errorf("stored rows = %d, want the eligible row plus one flagged row per session", got)
			}
			if got := scalarInt(t, st, `SELECT bpm FROM heart_rate_samples WHERE session_id = 'a'`); got != 300 {
				t.Errorf("flagged bpm = %d, want the first value 300 kept", got)
			}
			if got := scalarInt(t, st, `SELECT bpm FROM heart_rate_samples WHERE NOT out_of_range`); got != 70 {
				t.Errorf("eligible bpm = %d, want 70", got)
			}
			served, err := listHeartRate(ctx, st.q, at.Add(-time.Hour), at.Add(time.Hour))
			if err != nil || len(served) != 1 || served[0].BPM != 70 {
				t.Errorf("served rows = %v, err = %v, want the eligible 70", served, err)
			}
		})
	}
}
