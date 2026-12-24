package integration

import (
	"bytes"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store"
)

var pairStart = time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)

func recoveryOf(t *testing.T, s *stack, start time.Time) store.WorkoutRecoveryFigures {
	t.Helper()
	served, err := s.db.GetServedActivity(t.Context(), "w"+strconv.FormatInt(start.Unix(), 10))
	if err != nil {
		t.Fatalf("GetServedActivity: %v", err)
	}
	if served == nil {
		return store.WorkoutRecoveryFigures{}
	}
	figures, err := s.db.WorkoutRecovery(t.Context(), *served)
	if err != nil {
		t.Fatalf("WorkoutRecovery: %v", err)
	}
	return figures
}

func putPhonePair(t *testing.T, s *stack, start time.Time, hr ...int) string {
	t.Helper()
	samples := []any{}
	for i, bpm := range hr {
		samples = append(samples, map[string]any{"ts": formatUTC(start.Add(time.Duration(i) * time.Second)), "hr": bpm})
	}
	clientID := "pair_" + strconv.FormatInt(start.Unix(), 10)
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance", "state": "finished",
		"startedAt": start.Add(700 * time.Millisecond).Format(time.RFC3339Nano),
		"endedAt":   formatUTC(start.Add(time.Hour)), "distanceM": 8000,
		"events": []any{}, "peakHrByRound": []any{}, "laps": []any{}, "pauses": []any{}, "samples": samples,
	}), clientID)
	id, _ := reply["id"].(string)
	if id == "" {
		t.Fatalf("workout reply = %+v", reply)
	}
	return id
}

func uploadStrapCopy(t *testing.T, s *stack, session string, start time.Time) {
	t.Helper()
	s.uploadOK(t, sessionPart(t, session, start.Add(-time.Minute), start.Add(2*time.Hour)), catalogPart(t),
		map[string][]byte{"0x05": workoutRecord(t, start, 3600, 1)})
}

func listedActivities(t *testing.T, s *stack) []activityRowJSON {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/activities", "from=2026-12-06&to=2026-12-06")
	if recorder.Code != http.StatusOK {
		t.Fatalf("activities status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Activities []activityRowJSON `json:"activities"`
	}
	decodeRouteBody(t, recorder, &body)
	return body.Activities
}

func dayTotals(t *testing.T, s *stack) string {
	t.Helper()
	return s.queryText(t, `SELECT concat_ws(' ', m.workout_count, m.workout_calories, m.trimp, e.total_kcal)
		FROM daily_metrics m LEFT JOIN daily_energy e USING (day_key) WHERE m.day_key = '2026-12-06'`)
}

// setRestingHR gives the day the resting heart rate a training load needs.
func setRestingHR(t *testing.T, s *stack) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics (day_key, resting_hr)
		VALUES ('2026-12-06', 60) ON CONFLICT (day_key) DO UPDATE SET resting_hr = 60`); err != nil {
		t.Fatalf("seed resting HR: %v", err)
	}
}

func TestWorkoutCopiesCountOnceInEitherUploadOrder(t *testing.T) {
	var totals []string
	for name, phoneFirst := range map[string]bool{"phone first": true, "strap first": false} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			putProfileOK(t, s, `{"maxHr":190,"weightKg":70,"heightCm":175,"birthDate":"1996-01-01","sex":"male"}`,
				http.StatusNoContent)
			var id string
			if phoneFirst {
				id = putPhonePair(t, s, pairStart, 120, 130)
				uploadStrapCopy(t, s, "pair-strap", pairStart)
			} else {
				uploadStrapCopy(t, s, "pair-strap", pairStart)
				id = putPhonePair(t, s, pairStart, 120, 130)
			}
			totals = append(totals, dayTotals(t, s))
			setRestingHR(t, s)
			rows := listedActivities(t, s)
			if len(rows) != 1 || rows[0].ID != id || rows[0].TrainingLoad == nil {
				t.Fatalf("activities = %+v, want only %s with a load", rows, id)
			}
			if got := s.queryText(t, `SELECT workout_count FROM daily_metrics WHERE day_key = '2026-12-06'`); got != "1" {
				t.Fatalf("workoutCount = %s, want 1", got)
			}
		})
	}
	if len(totals) == 2 && totals[0] != totals[1] {
		t.Fatalf("day totals differ by upload order: %q and %q", totals[0], totals[1])
	}
}

func TestDeletedPhoneWorkoutStaysDeletedAfterSync(t *testing.T) {
	s := newStack(t)
	id := putPhonePair(t, s, pairStart, 120)
	if rec := deleteActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("delete status %d: %s", rec.Code, rec.Body.String())
	}
	for _, session := range []string{"pair-strap", "pair-strap-again"} {
		uploadStrapCopy(t, s, session, pairStart)
		if rows := listedActivities(t, s); len(rows) != 0 {
			t.Fatalf("after %s = %+v, want none", session, rows)
		}
		if got := s.queryText(t, `SELECT workout_count FROM daily_metrics WHERE day_key = '2026-12-06'`); got != "0" {
			t.Fatalf("workoutCount after %s = %s, want 0", session, got)
		}
	}
	if rec := restoreActivity(t, s, appClient, id); rec.Code != http.StatusNoContent {
		t.Fatalf("restore status %d: %s", rec.Code, rec.Body.String())
	}
	if rows := listedActivities(t, s); len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("restored = %+v, want %s", rows, id)
	}
}

func TestWorkoutsAMinuteApartStayTwo(t *testing.T) {
	s := newStack(t)
	putPhonePair(t, s, pairStart)
	uploadStrapCopy(t, s, "pair-strap", pairStart.Add(time.Minute))
	if rows := listedActivities(t, s); len(rows) != 2 {
		t.Fatalf("activities = %+v, want two", rows)
	}
}

func TestStrapWorkoutAloneKeepsItsID(t *testing.T) {
	s := newStack(t)
	uploadStrapCopy(t, s, "pair-strap", pairStart)
	strapID := "w" + strconv.FormatInt(pairStart.Unix(), 10)
	if rows := listedActivities(t, s); len(rows) != 1 || rows[0].ID != strapID {
		t.Fatalf("activities = %+v, want %s", rows, strapID)
	}
	if detail, _ := decodeActivityDetail(t, s, strapID); detail.ID != strapID {
		t.Fatalf("detail id = %s", detail.ID)
	}
}

func TestJoinedWorkoutCalories(t *testing.T) {
	end := pairStart.Add(time.Hour)
	for name, tc := range map[string]struct {
		strap     *int
		trimmed   bool
		estimated bool
		dayTotal  string
	}{
		"strap calories":         {new(300), false, false, "300"},
		"trimmed":                {new(300), true, false, "300"},
		"strap without calories": {nil, false, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			putProfileOK(t, s, `{"maxHr":190,"weightKg":70,"heightCm":175,"birthDate":"1996-01-01","sex":"male"}`,
				http.StatusNoContent)
			seedActivityDetailSession(t, s)
			seedDetailWorkout(t, s, pairStart, end, 1, nil, nil, nil, false)
			if _, err := s.sql.Exec(t.Context(), `UPDATE activities SET calories = $1`, tc.strap); err != nil {
				t.Fatalf("seed strap calories: %v", err)
			}
			id := putPhonePair(t, s, pairStart, 120, 130)
			if tc.trimmed {
				trim := fmt.Sprintf(`{"start":%q,"end":%q}`,
					formatUTC(pairStart.Add(time.Second)), formatUTC(pairStart.Add(30*time.Minute)))
				if rec := patchActivity(t, s, appClient, id, trim); rec.Code != http.StatusNoContent {
					t.Fatalf("trim status %d: %s", rec.Code, rec.Body.String())
				}
			}

			rows := listedActivities(t, s)
			detail, _ := decodeActivityDetail(t, s, id)
			if len(rows) != 1 || optionalIntText(rows[0].Calories) != optionalIntText(tc.strap) {
				t.Fatalf("list = %+v, want calories %s", rows, optionalIntText(tc.strap))
			}
			if detail.CaloriesEstimated != tc.estimated || detail.Calories == nil ||
				(tc.strap != nil && *detail.Calories != *tc.strap) {
				t.Fatalf("detail calories = %s estimated %v", optionalIntText(detail.Calories), detail.CaloriesEstimated)
			}
			got := s.queryText(t, `SELECT coalesce(workout_calories::text, '') FROM daily_metrics
				WHERE day_key = '2026-12-06'`)
			if got != tc.dayTotal {
				t.Fatalf("day workoutCalories = %q, want %q", got, tc.dayTotal)
			}
		})
	}
}

func TestJoinedWorkoutDetailAndRecoveryTime(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200,"birthDate":"1996-01-01","sex":"male"}`, http.StatusNoContent)
	seedRecoverySession(t, s)
	end := pairStart.Add(time.Hour)
	track := pairStart.Unix()
	effect := 3.4
	seedActivityDetailSession(t, s)
	seedDetailWorkout(t, s, pairStart, end, 1, &track, new(128), &effect, true)
	seedRecoverySamples(t, s, track, pairStart,
		recoverySampleSeed{at: pairStart, bpm: 100},
		recoverySampleSeed{at: end.Add(-time.Minute), bpm: 150},
		recoverySampleSeed{at: end, bpm: 140},
		recoverySampleSeed{at: end.Add(time.Minute), bpm: 126},
	)
	seedRecoveryEffect(t, s, end, new(61), false)
	id := putPhonePair(t, s, pairStart)
	strapID := "w" + strconv.FormatInt(track, 10)
	setRestingHR(t, s)

	detail, raw := decodeActivityDetail(t, s, id)
	if detail.ID != id || detail.SportType != 0 || detail.DistanceM == nil || *detail.DistanceM != 8000 ||
		detail.AvgHr == nil || *detail.AvgHr != 128 || detail.TrainingEffect == nil || *detail.TrainingEffect != 3.4 ||
		detail.RecoveryHours == nil || *detail.RecoveryHours != 2 ||
		detail.HrDropBpm == nil || *detail.HrDropBpm != 24 {
		t.Fatalf("joined detail = %+v", detail)
	}
	if string(raw["zones"]) == "[]" || detail.TrainingLoad == nil {
		t.Fatalf("strap samples missing: zones %s, load %s", raw["zones"], raw["trainingLoad"])
	}
	body := decodeRecoveryTime(t, s, "date=2026-12-06")
	if body.WorkoutID == nil || *body.WorkoutID != id {
		t.Fatalf("recovery-time = %+v, want %s", body, id)
	}

	trim := fmt.Sprintf(`{"start":%q,"end":%q}`, formatUTC(pairStart.Add(time.Minute)), formatUTC(end))
	for name, recorder := range map[string]int{
		"detail": s.get(t, dashboardClient, "/api/activities/"+strapID, "").Code,
		"delete": deleteActivity(t, s, appClient, strapID).Code,
		"trim":   patchActivity(t, s, appClient, strapID, trim).Code,
	} {
		if recorder != http.StatusNotFound {
			t.Fatalf("%s of the strap id = %d, want 404", name, recorder)
		}
	}
}

// pausedWorkoutRecord is a 0x05 summary with a wall-clock total and a shorter
// active duration.
func pausedWorkoutRecord(t *testing.T, start time.Time, activeSec, totalSec, sport int) []byte {
	t.Helper()
	var buffer bytes.Buffer
	buffer.Write([]byte{0x0a, 0x03, 0x32, 0x2e, 0x31})
	writeProtoMessage(&buffer, 2, protoVarint(1, uint64(start.Unix())))
	writeProtoMessage(&buffer, 7, append(protoVarint(1, uint64(totalSec)), protoVarint(2, uint64(activeSec))...))
	writeProtoVarint(&buffer, 3, uint64(sport))
	return buffer.Bytes()
}

func TestPausedStrapWorkoutServesRecoveryAndActiveTime(t *testing.T) {
	s := newStack(t)
	start := pairStart
	track := uint32(start.Unix())
	detail := append(detailPayload(start, [2]int{0, 100}),
		detailPayload(start.Add(287*time.Second), [2]int{0, 130})...)
	s.uploadOK(t, sessionPart(t, "paused", start.Add(-time.Minute), start.Add(time.Hour)),
		mapCatalog(t, workoutCatalogEntry(start), detailCatalogEntry(&track)),
		map[string][]byte{"0x05": pausedWorkoutRecord(t, start, 133, 287, 92), "0x06": detail})
	seedRecoverySession(t, s)
	seedRecoveryEffect(t, s, start.Add(289*time.Second), new(1052), false)

	assertServed := func(id string, endedAt time.Time, durationSec int) {
		t.Helper()
		body, _ := recoveryDetail(t, s, id)
		if body.EndedAt != formatUTC(endedAt) || body.DurationSec != durationSec ||
			body.RecoveryHours == nil || *body.RecoveryHours != 18 {
			t.Fatalf("detail %s end %s, duration %d, recovery %v, want %s, %d, 18",
				id, body.EndedAt, body.DurationSec, body.RecoveryHours, formatUTC(endedAt), durationSec)
		}
		rows := listedActivities(t, s)
		if len(rows) != 1 || rows[0].ID != id || rows[0].DurationSec != durationSec {
			t.Fatalf("list = %+v, want %s with %d s", rows, id, durationSec)
		}
	}
	assertServed("w"+strconv.FormatInt(start.Unix(), 10), start.Add(287*time.Second), 133)

	phoneEnd := start.Add(289 * time.Second)
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "paused_pair", "sportId": "run", "sportFamily": "distance", "state": "finished",
		"startedAt": formatUTC(start), "endedAt": formatUTC(phoneEnd), "distanceM": 0,
		"events": []any{}, "peakHrByRound": []any{}, "laps": []any{}, "samples": []any{},
		"pauses": []any{map[string]any{
			"startedAt": formatUTC(start.Add(60 * time.Second)), "endedAt": formatUTC(start.Add(127 * time.Second)),
		}},
	}), "paused_pair")
	id, _ := reply["id"].(string)
	assertServed(id, phoneEnd, 222)
}

// uploadLateStrapWorkout stores a strap workout that really began delaySec after
// the start it keeps, with its first and last heart rate and its 0x3B effect.
func uploadLateStrapWorkout(t *testing.T, s *stack, start time.Time, totalSec, delaySec, recoveryMin int) string {
	t.Helper()
	track := uint32(start.Unix())
	id := "w" + strconv.FormatInt(start.Unix(), 10)
	end := start.Add(time.Duration(delaySec+totalSec) * time.Second)
	detail := append(detailPayload(start.Add(time.Duration(delaySec)*time.Second), [2]int{0, 100}),
		detailPayload(end, [2]int{0, 130})...)
	s.uploadOK(t, sessionPart(t, id, start.Add(-time.Minute), start.Add(time.Hour)),
		mapCatalog(t, workoutCatalogEntry(start), detailCatalogEntry(&track)),
		map[string][]byte{"0x05": pausedWorkoutRecord(t, start, totalSec, totalSec, 92), "0x06": detail})
	seedRecoveryEffect(t, s, end.Add(time.Second), &recoveryMin, false)
	return id
}

func wantRecoveryHours(t *testing.T, s *stack, id string, want int) activityDetailBody {
	t.Helper()
	body, _ := recoveryDetail(t, s, id)
	if body.RecoveryHours == nil || *body.RecoveryHours != want {
		t.Fatalf("detail %s recovery = %v, want %d", id, body.RecoveryHours, want)
	}
	return body
}

func zoneSeconds(body activityDetailBody) (total int) {
	for _, zone := range body.Zones {
		total += zone.Sec
	}
	return total
}

func TestLateStartedStrapWorkoutKeepsItsRecovery(t *testing.T) {
	for name, delaySec := range map[string]int{"three seconds": 3, "the whole start window": 120} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			seedRecoverySession(t, s)
			wantRecoveryHours(t, s, uploadLateStrapWorkout(t, s, pairStart, 287, delaySec, 1052), 18)
		})
	}
}

func TestLateStartedWorkoutJoinedWithThePhoneServesItsWholeHeartRate(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	start := pairStart
	strapID := uploadLateStrapWorkout(t, s, start, 509, 25, 1046)
	wantRecoveryHours(t, s, strapID, 18)

	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "late_pair", "sportId": "run", "sportFamily": "distance", "state": "finished",
		"startedAt": formatUTC(start), "endedAt": formatUTC(start.Add(535 * time.Second)), "distanceM": 0,
		"events": []any{}, "peakHrByRound": []any{}, "laps": []any{}, "samples": []any{},
		"pauses": []any{map[string]any{
			"startedAt": formatUTC(start.Add(60 * time.Second)), "endedAt": formatUTC(start.Add(101 * time.Second)),
		}},
	}), "late_pair")
	id, _ := reply["id"].(string)
	body := wantRecoveryHours(t, s, id, 18)
	// Five seconds for the first reading and one for the last.
	if body.DurationSec != 494 || zoneSeconds(body) != 6 {
		t.Fatalf("joined duration %d, zone seconds %d, want 494 and 6", body.DurationSec, zoneSeconds(body))
	}
}

func TestEffectsOfCloseWorkoutsGoToTheirOwn(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	// The second effect is also within the start window of the first workout.
	first := uploadLateStrapWorkout(t, s, pairStart, 509, 25, 1046)
	second := uploadLateStrapWorkout(t, s, pairStart.Add(545*time.Second), 60, 0, 90)
	wantRecoveryHours(t, s, first, 18)
	wantRecoveryHours(t, s, second, 2)
}

func TestTrimmingTheEndStillDropsTheRecovery(t *testing.T) {
	s := newStack(t)
	seedRecoverySession(t, s)
	id := uploadLateStrapWorkout(t, s, pairStart, 509, 25, 1046)
	if err := s.db.WithTx(t.Context(), func(tx *store.Tx) error {
		_, err := tx.PutActivityEdit(t.Context(), id, pairStart, pairStart.Add(499*time.Second), pairStart.Add(time.Hour))
		return err
	}); err != nil {
		t.Fatalf("PutActivityEdit: %v", err)
	}
	if body, _ := recoveryDetail(t, s, id); body.RecoveryHours != nil {
		t.Fatalf("trimmed recovery = %d, want null", *body.RecoveryHours)
	}
}
