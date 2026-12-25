package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"
)

type recoveryTimeBody struct {
	DayKey      string  `json:"dayKey"`
	HoursLeft   *int    `json:"hoursLeft"`
	ReadyAt     *string `json:"readyAt"`
	WorkoutID   *string `json:"workoutId"`
	Recovered   *bool   `json:"recovered"`
	WindowHours *int    `json:"windowHours"`
}

func seedRecoverySession(t *testing.T, s *stack) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO sync_sessions
		(session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('recovery-session', '02:00:00:00:00:01',
			'2026-12-01T00:00:00Z', '2026-12-20T00:00:00Z', '{"chunked":[]}'::jsonb)`); err != nil {
		t.Fatalf("seed recovery session: %v", err)
	}
}

func seedRecoveryWorkout(t *testing.T, s *stack, start time.Time) (string, int64) {
	t.Helper()
	track := start.Unix()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id, track_id)
		VALUES ($1, 'workout', $2, 92, 'Run', true, $1, 'recovery-session', $3)`,
		start, start.Add(time.Hour), track); err != nil {
		t.Fatalf("seed recovery workout: %v", err)
	}
	return "w" + strconv.FormatInt(start.Unix(), 10), track
}

type recoverySampleSeed struct {
	at         time.Time
	bpm        int
	outOfRange bool
}

func seedRecoverySamples(t *testing.T, s *stack, track int64, workoutStart time.Time, samples ...recoverySampleSeed) {
	t.Helper()
	for _, sample := range samples {
		if _, err := s.sql.Exec(t.Context(), `INSERT INTO workout_hr_samples
			(track_id, workout_started_at, sampled_at, bpm, session_id, observed_at, out_of_range)
			VALUES ($1, $2, $3, $4, 'recovery-session', $3, $5)`,
			track, workoutStart, sample.at, sample.bpm, sample.outOfRange); err != nil {
			t.Fatalf("seed recovery sample: %v", err)
		}
	}
}

func seedRecoveryEffect(t *testing.T, s *stack, end time.Time, recoveryMin *int, outOfRange bool) {
	t.Helper()
	var minutes any
	if recoveryMin != nil {
		minutes = *recoveryMin
	}
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO workout_effects
		(effect_time, recovery_min, end_time, session_id, observed_at, out_of_range)
		VALUES ($1, $2, $3, 'recovery-session', $1, $4)`,
		end, minutes, end.Unix(), outOfRange); err != nil {
		t.Fatalf("seed recovery effect: %v", err)
	}
}

func seedRecoveryAllDaySample(t *testing.T, s *stack, at time.Time, source string, bpm int) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO heart_rate_samples
		(sampled_at, source, bpm, session_id, observed_at)
		VALUES ($1, $2, $3, 'recovery-session', $1)`, at, source, bpm); err != nil {
		t.Fatalf("seed all-day heart rate: %v", err)
	}
}

func decodeRecoveryTime(t *testing.T, s *stack, query string) recoveryTimeBody {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/recovery-time", query)
	if recorder.Code != http.StatusOK {
		t.Fatalf("recovery-time status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body recoveryTimeBody
	decodeRouteBody(t, recorder, &body)
	return body
}

func TestRecoveryTimeRoutePopulated(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	startA := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	idA, trackA := seedRecoveryWorkout(t, s, startA)
	seedRecoverySamples(t, s, trackA, startA,
		recoverySampleSeed{at: startA, bpm: 100},
		recoverySampleSeed{at: startA.Add(30 * time.Minute), bpm: 140},
		recoverySampleSeed{at: startA.Add(31 * time.Minute), bpm: 130},
	)
	thirty := 30
	seedRecoveryEffect(t, s, startA.Add(30*time.Minute), &thirty, false)

	startB := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	idB, trackB := seedRecoveryWorkout(t, s, startB)
	endB := startB.Add(30 * time.Minute)
	seedRecoverySamples(t, s, trackB, startB,
		recoverySampleSeed{at: startB, bpm: 100},
		recoverySampleSeed{at: endB, bpm: 140},
	)
	sixtyOne := 61
	seedRecoveryEffect(t, s, endB, &sixtyOne, false)
	seedRecoveryAllDaySample(t, s, startB.Add(59*time.Minute), "0x57", 150)
	seedRecoveryAllDaySample(t, s, startB.Add(61*time.Minute), "0x57", 126)
	body := decodeRecoveryTime(t, s, "date=2026-12-06")
	if body.DayKey != "2026-12-06" || body.WorkoutID == nil || *body.WorkoutID != idB {
		t.Fatalf("populated body = %+v, want workout %s (not %s)", body, idB, idA)
	}
	if body.WindowHours == nil || *body.WindowHours != 2 ||
		body.HoursLeft == nil || *body.HoursLeft != 0 ||
		body.Recovered == nil || !*body.Recovered ||
		body.ReadyAt == nil || *body.ReadyAt != "2026-12-06T06:31:00Z" {
		t.Fatalf("populated body = %+v", body)
	}

	figures := recoveryOf(t, s, startB)
	if figures.RecoveryHours == nil || *figures.RecoveryHours != 2 ||
		figures.HRDropBpm == nil || *figures.HRDropBpm != 24 {
		t.Fatalf("workout recovery figures = %+v, want hours 2 and drop 24", figures)
	}
}

func TestRecoveryTimeRouteEmpty(t *testing.T) {
	s := newStack(t)
	recorder := s.get(t, dashboardClient, "/api/recovery-time", "date=2026-12-06")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var raw map[string]json.RawMessage
	decodeRouteBody(t, recorder, &raw)
	if len(raw) != 6 || string(raw["dayKey"]) != `"2026-12-06"` {
		t.Fatalf("empty body keys = %v", raw)
	}
	for _, key := range []string{"hoursLeft", "readyAt", "workoutId", "recovered", "windowHours"} {
		if value, ok := raw[key]; !ok || string(value) != "null" {
			t.Fatalf("empty body %s = %s, want null", key, value)
		}
	}
}

func TestRecoveryTimeRouteValidationAndAuth(t *testing.T) {
	s := newStack(t)
	for _, query := range []string{"date=2026-13-01", "date=nope", "date=2026-12-06&date=2026-12-07"} {
		rec := s.get(t, dashboardClient, "/api/recovery-time", query)
		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_date" {
			t.Fatalf("bad query %q = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/recovery-time", "", nil, ""))
	if wrong.Code != http.StatusMethodNotAllowed || wrong.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("wrong method = %d allow=%q", wrong.Code, wrong.Header().Get("Allow"))
	}
	anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/recovery-time?date=2026-12-06"))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
}

func TestRecoveryTimeAmbiguousWorkoutIsNull(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	end := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	for _, start := range []time.Time{end.Add(-40 * time.Minute), end.Add(-30 * time.Minute)} {
		_, track := seedRecoveryWorkout(t, s, start)
		seedRecoverySamples(t, s, track, start,
			recoverySampleSeed{at: start, bpm: 100},
			recoverySampleSeed{at: end.Add(10 * time.Minute), bpm: 120},
		)
	}
	sixtyOne := 61
	seedRecoveryEffect(t, s, end, &sixtyOne, false)
	body := decodeRecoveryTime(t, s, "date=2026-12-06")
	if body.DayKey != "2026-12-06" || body.WorkoutID != nil || body.ReadyAt != nil ||
		body.WindowHours != nil || body.HoursLeft != nil || body.Recovered != nil {
		t.Fatalf("ambiguous body = %+v, want only dayKey", body)
	}
	if figures := recoveryOf(t, s, end.Add(-30*time.Minute)); figures.RecoveryHours != nil || figures.HRDropBpm != nil {
		t.Fatalf("ambiguous WorkoutRecovery = %+v", figures)
	}
}

func TestRecoveryTimeEffectEndOneSecondAfterServedEnd(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	start := time.Date(2026, 12, 8, 4, 0, 0, 0, time.UTC)
	id, track := seedRecoveryWorkout(t, s, start)
	end := start.Add(time.Hour)
	seedRecoverySamples(t, s, track, start,
		recoverySampleSeed{at: start, bpm: 100},
		recoverySampleSeed{at: end.Add(-time.Minute), bpm: 150},
		recoverySampleSeed{at: end, bpm: 140},
		recoverySampleSeed{at: end.Add(time.Second), bpm: 126},
	)
	minutes := 1700
	seedRecoveryEffect(t, s, end.Add(time.Second), &minutes, false)

	body := decodeRecoveryTime(t, s, "date=2026-12-08")
	if body.WorkoutID == nil || *body.WorkoutID != id ||
		body.WindowHours == nil || *body.WindowHours != 29 {
		t.Fatalf("recovery-time = %+v, want workout %s windowHours 29", body, id)
	}

	detail, _ := decodeActivityDetail(t, s, id)
	if detail.RecoveryHours == nil || *detail.RecoveryHours != 29 {
		t.Fatalf("activity detail recoveryHours = %v, want 29", detail.RecoveryHours)
	}
}

func TestRecoveryTimeHRDropFromAllDayHeartRate(t *testing.T) {
	target := time.Minute
	cases := []struct {
		name    string
		seed    func(t *testing.T, s *stack, afterTarget time.Time)
		wantBpm *int
	}{
		{
			name: "high resolution sample at target wins over 0x02",
			seed: func(t *testing.T, s *stack, afterTarget time.Time) {
				seedRecoveryAllDaySample(t, s, afterTarget, "0x57", 119)
				seedRecoveryAllDaySample(t, s, afterTarget, "0x02", 140)
			},
			wantBpm: new(37),
		},
		{
			name: "sample outside two seconds",
			seed: func(t *testing.T, s *stack, afterTarget time.Time) {
				seedRecoveryAllDaySample(t, s, afterTarget.Add(3*time.Second), "0x57", 119)
			},
		},
		{
			name: "minute mean only",
			seed: func(t *testing.T, s *stack, afterTarget time.Time) {
				seedRecoveryAllDaySample(t, s, afterTarget, "0x01", 119)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStack(t)
			seedRecoverySession(t, s)
			start := time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC)
			id, track := seedRecoveryWorkout(t, s, start)
			end := start.Add(time.Hour)
			effectEnd := end.Add(time.Second)
			seedRecoverySamples(t, s, track, start,
				recoverySampleSeed{at: start, bpm: 100},
				recoverySampleSeed{at: effectEnd.Add(-time.Minute), bpm: 156},
				recoverySampleSeed{at: end, bpm: 140},
				recoverySampleSeed{at: effectEnd, bpm: 130},
			)
			minutes := 1700
			seedRecoveryEffect(t, s, effectEnd, &minutes, false)
			tc.seed(t, s, effectEnd.Add(target))

			detail, _ := decodeActivityDetail(t, s, id)
			if tc.wantBpm == nil {
				if detail.HrDropBpm != nil {
					t.Fatalf("hrDropBpm = %d, want null", *detail.HrDropBpm)
				}
				return
			}
			if detail.HrDropBpm == nil || *detail.HrDropBpm != *tc.wantBpm {
				t.Fatalf("hrDropBpm = %v, want %d", detail.HrDropBpm, *tc.wantBpm)
			}
		})
	}
}

func seedDropWorkout(t *testing.T, s *stack, start, end time.Time) string {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id, track_id)
		VALUES ($1, 'workout', $2, 92, 'Badminton', true, $1, 'recovery-session', $3)`,
		start, end, start.Unix()); err != nil {
		t.Fatalf("seed workout: %v", err)
	}
	return "w" + strconv.FormatInt(start.Unix(), 10)
}

func putDropPhoneWorkout(t *testing.T, s *stack, start, end time.Time, samples ...any) string {
	t.Helper()
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "drop_phone", "sportId": "badminton", "state": "finished",
		"startedAt": formatUTC(start), "endedAt": end.Format(time.RFC3339Nano),
		"pauses": []any{}, "samples": append([]any{}, samples...),
	}), "drop_phone")
	id, _ := reply["id"].(string)
	return id
}

func wantHRDrop(t *testing.T, s *stack, id string, want *int) {
	t.Helper()
	detail, _ := decodeActivityDetail(t, s, id)
	if optionalIntText(detail.HrDropBpm) != optionalIntText(want) {
		t.Fatalf("hrDropBpm of %s = %s, want %s", id, optionalIntText(detail.HrDropBpm), optionalIntText(want))
	}
}

func TestHRDropUsesTheWorkoutsOwnEnd(t *testing.T) {
	start := time.Date(2026, 12, 6, 16, 0, 0, 0, time.UTC)
	end := start.Add(30 * time.Minute)
	midnight := time.Date(2026, 12, 6, 18, 30, 0, 0, time.UTC)
	allDay := func(t *testing.T, s *stack, end time.Time, before, after int) {
		t.Helper()
		seedRecoveryAllDaySample(t, s, end.Add(-time.Minute), "0x55", before)
		seedRecoveryAllDaySample(t, s, end.Add(time.Minute), "0x55", after)
	}
	linked := func(t *testing.T, s *stack, before int) {
		t.Helper()
		seedRecoverySamples(t, s, start.Unix(), start, recoverySampleSeed{at: start, bpm: 100},
			recoverySampleSeed{at: end.Add(-time.Minute), bpm: before}, recoverySampleSeed{at: end, bpm: 140})
	}
	for name, tc := range map[string]struct {
		seed func(t *testing.T, s *stack) string
		want *int
	}{
		"effect at midnight, workout ended earlier": {func(t *testing.T, s *stack) string {
			seedRecoveryEffect(t, s, midnight, new(600), false)
			allDay(t, s, end, 150, 120)
			return seedDropWorkout(t, s, start, end)
		}, new(30)},
		"no effect": {func(t *testing.T, s *stack) string {
			allDay(t, s, end, 150, 120)
			return seedDropWorkout(t, s, start, end)
		}, new(30)},
		"no effect, before from the strap's workout samples": {func(t *testing.T, s *stack) string {
			linked(t, s, 155)
			seedRecoveryAllDaySample(t, s, end.Add(time.Minute), "0x55", 120)
			return seedDropWorkout(t, s, start, end)
		}, new(35)},
		"all-day before wins over the strap's workout samples": {func(t *testing.T, s *stack) string {
			linked(t, s, 155)
			allDay(t, s, end, 150, 120)
			return seedDropWorkout(t, s, start, end)
		}, new(30)},
		"heart rate rose": {func(t *testing.T, s *stack) string {
			allDay(t, s, end, 120, 136)
			return seedDropWorkout(t, s, start, end)
		}, new(-16)},
		"ends after midnight": {func(t *testing.T, s *stack) string {
			late := midnight.Add(14 * time.Minute)
			allDay(t, s, late, 150, 120)
			return seedDropWorkout(t, s, start, late)
		}, new(30)},
		"no after reading": {func(t *testing.T, s *stack) string {
			linked(t, s, 155)
			seedRecoveryAllDaySample(t, s, end.Add(-time.Minute), "0x55", 150)
			seedRecoveryAllDaySample(t, s, end.Add(63*time.Second), "0x55", 120)
			return seedDropWorkout(t, s, start, end)
		}, nil},
		"no before reading": {func(t *testing.T, s *stack) string {
			seedRecoveryAllDaySample(t, s, end.Add(time.Minute), "0x55", 120)
			return seedDropWorkout(t, s, start, end)
		}, nil},
		"shorter than a minute": {func(t *testing.T, s *stack) string {
			short := start.Add(23 * time.Second)
			allDay(t, s, short, 150, 120)
			return seedDropWorkout(t, s, start, short)
		}, nil},
		"trimmed end": {func(t *testing.T, s *stack) string {
			trimmed := end.Add(-10 * time.Minute)
			allDay(t, s, end, 150, 120)
			allDay(t, s, trimmed, 160, 145)
			id := seedDropWorkout(t, s, start, end)
			trim := fmt.Sprintf(`{"start":%q,"end":%q}`, formatUTC(start), formatUTC(trimmed))
			if rec := patchActivity(t, s, appClient, id, trim); rec.Code != http.StatusNoContent {
				t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
			}
			return id
		}, new(15)},
		"late strap start, all-day readings": {func(t *testing.T, s *stack) string {
			linked(t, s, 155)
			seedRecoveryEffect(t, s, end.Add(26*time.Second), new(600), false)
			allDay(t, s, end, 150, 120)
			return seedDropWorkout(t, s, start, end)
		}, new(30)},
		"late strap start, only its shifted samples before": {func(t *testing.T, s *stack) string {
			linked(t, s, 155)
			seedRecoveryEffect(t, s, end.Add(26*time.Second), new(600), false)
			seedRecoveryAllDaySample(t, s, end.Add(time.Minute), "0x55", 120)
			return seedDropWorkout(t, s, start, end)
		}, nil},
		"late strap copy without an effect": {func(t *testing.T, s *stack) string {
			linked(t, s, 155)
			phoneEnd := end.Add(26 * time.Second)
			seedRecoverySamples(t, s, start.Unix(), start, recoverySampleSeed{at: phoneEnd.Add(-time.Minute), bpm: 156})
			seedRecoveryAllDaySample(t, s, phoneEnd.Add(time.Minute), "0x55", 120)
			seedDropWorkout(t, s, start, end)
			return putDropPhoneWorkout(t, s, start, phoneEnd)
		}, nil},
		"phone workout, no strap copy": {func(t *testing.T, s *stack) string {
			allDay(t, s, end, 150, 120)
			return putDropPhoneWorkout(t, s, start, end.Add(433*time.Millisecond))
		}, new(30)},
		"phone workout, before from the phone": {func(t *testing.T, s *stack) string {
			linked(t, s, 155)
			seedRecoveryAllDaySample(t, s, end.Add(time.Minute), "0x55", 120)
			seedDropWorkout(t, s, start, end)
			return putDropPhoneWorkout(t, s, start, end,
				map[string]any{"ts": formatUTC(end.Add(-time.Minute)), "hr": 152})
		}, new(32)},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			seedRecoverySession(t, s)
			wantHRDrop(t, s, tc.seed(t, s), tc.want)
		})
	}
}

func TestHRDropOfSeveralWorkoutsWithOneEffect(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	first := time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)
	seedRecoveryEffect(t, s, first.Add(2*time.Hour+30*time.Minute), new(600), false)
	for i := range 3 {
		start := first.Add(time.Duration(i) * time.Hour)
		end := start.Add(30 * time.Minute)
		id := seedDropWorkout(t, s, start, end)
		seedRecoverySamples(t, s, start.Unix(), start,
			recoverySampleSeed{at: start, bpm: 100}, recoverySampleSeed{at: end, bpm: 140})
		seedRecoveryAllDaySample(t, s, end.Add(-time.Minute), "0x57", 150)
		seedRecoveryAllDaySample(t, s, end.Add(time.Minute), "0x57", 130-10*i)
		wantHRDrop(t, s, id, new(20+10*i))
		if hours := recoveryOf(t, s, start).RecoveryHours; (hours != nil) != (i == 2) {
			t.Fatalf("workout %d recoveryHours = %s", i, optionalIntText(hours))
		}
	}
}

func TestRecoveryTimeFlaggedRowsExcluded(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	_, track := seedRecoveryWorkout(t, s, start)
	end := start.Add(30 * time.Minute)
	seedRecoverySamples(t, s, track, start,
		recoverySampleSeed{at: start, bpm: 100},
		recoverySampleSeed{at: end, bpm: 140},
		recoverySampleSeed{at: end.Add(5 * time.Minute), bpm: 250, outOfRange: true},
	)
	// Without the flagged sample the span ends at end, still covering it.
	sixtyOne := 61
	seedRecoveryEffect(t, s, end, &sixtyOne, false)
	// A flagged later effect would not change the answer either.
	seedRecoveryEffect(t, s, end.Add(time.Minute), &sixtyOne, true)
	body := decodeRecoveryTime(t, s, "date=2026-12-06")
	if body.WorkoutID == nil || body.WindowHours == nil || *body.WindowHours != 2 ||
		body.ReadyAt == nil || *body.ReadyAt != "2026-12-06T05:31:00Z" {
		t.Fatalf("flagged rows changed recovery-time: %+v", body)
	}
}
