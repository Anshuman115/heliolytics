package integration

import (
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
)

// recoveryHRBlock builds one 0x46 block: u32 workout track start, u32 bpm count
// and that many bpm bytes.
func recoveryHRBlock(track time.Time, bpms []byte) []byte {
	out := binary.LittleEndian.AppendUint32(nil, uint32(track.Unix()))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(bpms)))
	return append(out, bpms...)
}

func recoveryHRBPM(count int, first byte) []byte {
	out := make([]byte, count)
	for i := range out {
		out[i] = first + byte(i)
	}
	return out
}

func recoveryHRCatalogJSON(cursor string) []byte {
	cursorField := ""
	if cursor != "" {
		cursorField = fmt.Sprintf(`,"cursor":%q`, cursor)
	}
	return fmt.Appendf(nil, `{"chunked":[{"code":"0x46","status":"ok"%s}]}`, cursorField)
}

func effectSignature(t *testing.T, s *stack) string {
	t.Helper()
	return s.queryText(t, `SELECT (to_jsonb(t) - 'session_id' - 'observed_at')::text
		FROM workout_effects t WHERE NOT out_of_range`)
}

func recoverySignature(t *testing.T, s *stack) string {
	t.Helper()
	return s.queryText(t, `SELECT count::text || ':' || encode(bpm, 'hex') || ':' || out_of_range::text
		FROM workout_recovery_hr WHERE NOT out_of_range`)
}

func cursorText(t *testing.T, s *stack, partKey string) string {
	t.Helper()
	return s.queryText(t, `SELECT to_char(next_start AT TIME ZONE 'UTC',
		'YYYY-MM-DD"T"HH24:MI:SS"Z"') FROM transfer_cursors WHERE part_key = $1`, partKey)
}

// seedRecoveryFixture seeds one canonical workout with an HR span so the
// recovery-time and activity-detail values can be served.
func seedRecoveryFixture(t *testing.T, s *stack) (string, time.Time, time.Time) {
	t.Helper()
	seedRecoverySession(t, s)
	start := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	end := start.Add(20 * time.Minute)
	id, track := seedRecoveryWorkout(t, s, start)
	seedRecoverySamples(t, s, track, start,
		recoverySampleSeed{at: start, bpm: 100},
		recoverySampleSeed{at: end.Add(-time.Minute), bpm: 150},
		recoverySampleSeed{at: end.Add(time.Minute), bpm: 120},
	)
	return id, start, end
}

// TestReplayWorkoutEffectSameDayRetry re-sends byte-identical 0x3B bytes in a
// new session, the same-day replay the app performs from IST midnight.
func TestReplayWorkoutEffectSameDayRetry(t *testing.T) {
	s := newStack(t)
	workoutID, start, end := seedRecoveryFixture(t, s)
	// trainingEffect is served from the summary, never from 0x3B.
	if _, err := s.sql.Exec(t.Context(),
		`UPDATE activities SET aerobic_te = 3.4 WHERE started_at = $1`, start); err != nil {
		t.Fatalf("seed aerobic_te: %v", err)
	}

	raw := protoVarint(26, uint64(end.Unix()))
	raw = append(raw, protoVarint(11, 61)...)
	raw = append(raw, protoVarint(4, 152)...)
	raw = append(raw, workoutEffectFixed32(8, math.Float32bits(3.4))...)
	catalog := workoutEffectCatalogJSON("2026-12-18T18:30:01Z", "")

	served := func() (string, string) {
		recovery := s.get(t, dashboardClient, "/api/recovery-time", "date=2026-12-18")
		detail := s.get(t, dashboardClient, "/api/activities/"+workoutID, "")
		if recovery.Code != 200 || detail.Code != 200 {
			t.Fatalf("served status recovery %d detail %d", recovery.Code, detail.Code)
		}
		return recovery.Body.String(), detail.Body.String()
	}

	atA := time.Date(2026, 12, 19, 5, 0, 0, 0, time.UTC)
	sessionA := sessionPart(t, "replay-effect-0500", atA, atA.Add(7*time.Second))
	first := s.uploadOK(t, sessionA, catalog, map[string][]byte{"0x3B": raw})
	part := first.Types["0x3B"]
	if !first.Complete || part.Status != "accepted" || part.Rows != 1 || part.Flagged != 0 || part.DataThrough != nil {
		t.Fatalf("first 0x3B upload = %+v", first)
	}
	if again := s.uploadOK(t, sessionA, catalog, map[string][]byte{"0x3B": raw}); !reflect.DeepEqual(first, again) {
		t.Fatalf("exact retry receipt = %+v, want %+v", again, first)
	}
	if s.countWhere(t, "raw_blobs", "session_id = 'replay-effect-0500'") != 1 {
		t.Fatal("exact retry stored a second raw blob")
	}
	body := decodeRecoveryTime(t, s, "date=2026-12-18")
	if body.WorkoutID == nil || *body.WorkoutID != workoutID ||
		body.WindowHours == nil || *body.WindowHours != 2 ||
		body.ReadyAt == nil || *body.ReadyAt != "2026-12-18T05:21:00Z" {
		t.Fatalf("recovery body = %+v", body)
	}
	if detail, _ := decodeActivityDetail(t, s, workoutID); detail.RecoveryHours == nil ||
		*detail.RecoveryHours != 2 || detail.HrDropBpm == nil || *detail.HrDropBpm != 30 ||
		detail.TrainingEffect == nil || *detail.TrainingEffect != 3.4 {
		t.Fatalf("activity figures = %+v", detail)
	}
	effectBefore := effectSignature(t, s)
	recoveryBefore, detailBefore := served()

	// The same bytes in a later session replace the observation tuple in place.
	atB := time.Date(2026, 12, 19, 6, 2, 22, 0, time.UTC)
	second := s.uploadOK(t, sessionPart(t, "replay-effect-0602", atB, atB.Add(7*time.Second)),
		catalog, map[string][]byte{"0x3B": raw})
	if !reflect.DeepEqual(first.Types["0x3B"], second.Types["0x3B"]) {
		t.Fatalf("second upload result = %+v", second)
	}

	if n := s.count(t, "workout_effects"); n != 1 {
		t.Fatalf("workout_effects rows = %d, want 1", n)
	}
	if keys := s.queryText(t, `SELECT count(*)::text || ':' ||
		count(DISTINCT (effect_time, flag_key))::text FROM workout_effects`); keys != "1:1" {
		t.Fatalf("workout_effects keys = %s, want 1:1", keys)
	}
	owner := s.queryText(t, `SELECT session_id || ':' ||
		to_char(observed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		FROM workout_effects`)
	if want := "replay-effect-0602:2026-12-19T06:02:29Z"; owner != want {
		t.Fatalf("effect owner = %s, want the later observation %s", owner, want)
	}
	if effectSignature(t, s) != effectBefore {
		t.Fatal("replay changed a stored effect value")
	}
	if recoveryAfter, detailAfter := served(); recoveryAfter != recoveryBefore || detailAfter != detailBefore {
		t.Fatal("replay changed a served recovery value")
	}
	if cursor := cursorText(t, s, "0x3B"); cursor != "2026-12-18T18:30:01Z" {
		t.Fatalf("0x3B cursor = %s", cursor)
	}

	// A pre-floor page is flagged; one retry of one session keeps it once and
	// never touches a served day.
	stale := protoVarint(26, uint64(time.Date(2023, 6, 1, 4, 0, 0, 0, time.UTC).Unix()))
	stale = append(stale, protoVarint(11, 45)...)
	atC := time.Date(2026, 12, 19, 7, 0, 0, 0, time.UTC)
	sessionC := sessionPart(t, "replay-effect-stale", atC, atC.Add(7*time.Second))
	staleCatalog := workoutEffectCatalogJSON("", "")
	flagged := s.uploadOK(t, sessionC, staleCatalog, map[string][]byte{"0x3B": stale})
	if flagged.Types["0x3B"].Rows != 0 || flagged.Types["0x3B"].Flagged != 1 || !flagged.Complete {
		t.Fatalf("flagged 0x3B upload = %+v", flagged)
	}
	if again := s.uploadOK(t, sessionC, staleCatalog, map[string][]byte{"0x3B": stale}); !reflect.DeepEqual(flagged, again) {
		t.Fatalf("flagged retry receipt = %+v, want %+v", again, flagged)
	}
	if keys := s.queryText(t, `SELECT count(*)::text || ':' ||
		count(DISTINCT (effect_time, flag_key))::text FROM workout_effects WHERE out_of_range`); keys != "1:1" {
		t.Fatalf("flagged effect keys = %s, want 1:1", keys)
	}
	if recoveryAfter, detailAfter := served(); recoveryAfter != recoveryBefore || detailAfter != detailBefore {
		t.Fatal("a flagged effect changed a served recovery value")
	}
}

// TestReplayRecoveryHRSameDayRetry re-sends byte-identical 0x46 bytes without a
// cursor in a new session, then proves the server stores a cursor when sent.
func TestReplayRecoveryHRSameDayRetry(t *testing.T) {
	s := newStack(t)
	workoutID, start, end := seedRecoveryFixture(t, s)
	sixtyOne := 61
	seedRecoveryEffect(t, s, end, &sixtyOne, false)

	bpm := recoveryHRBPM(60, 90)
	raw := recoveryHRBlock(start, bpm)
	// The real 0x46 entry carries roundStart and no cursor.
	catalog := recoveryHRCatalogJSON("")

	served := func() (string, string) {
		recovery := s.get(t, dashboardClient, "/api/recovery-time", "date=2026-12-18")
		detail := s.get(t, dashboardClient, "/api/activities/"+workoutID, "")
		if recovery.Code != 200 || detail.Code != 200 {
			t.Fatalf("served status recovery %d detail %d", recovery.Code, detail.Code)
		}
		return recovery.Body.String(), detail.Body.String()
	}
	recoveryBefore, detailBefore := served()

	atA := time.Date(2026, 12, 19, 5, 0, 0, 0, time.UTC)
	sessionA := sessionPart(t, "replay-recovery-0500", atA, atA.Add(7*time.Second))
	first := s.uploadOK(t, sessionA, catalog, map[string][]byte{"0x46": raw})
	part := first.Types["0x46"]
	if !first.Complete || part.Status != "accepted" || part.Rows != 1 || part.Flagged != 0 || part.DataThrough != nil {
		t.Fatalf("first 0x46 upload = %+v", first)
	}
	if again := s.uploadOK(t, sessionA, catalog, map[string][]byte{"0x46": raw}); !reflect.DeepEqual(first, again) {
		t.Fatalf("exact retry receipt = %+v, want %+v", again, first)
	}
	if s.countWhere(t, "raw_blobs", "session_id = 'replay-recovery-0500'") != 1 {
		t.Fatal("exact retry stored a second raw blob")
	}
	rowBefore := recoverySignature(t, s)

	atB := time.Date(2026, 12, 19, 6, 2, 22, 0, time.UTC)
	s.uploadOK(t, sessionPart(t, "replay-recovery-0602", atB, atB.Add(7*time.Second)),
		catalog, map[string][]byte{"0x46": raw})

	if n := s.count(t, "workout_recovery_hr"); n != 1 {
		t.Fatalf("workout_recovery_hr rows = %d, want 1", n)
	}
	if keys := s.queryText(t, `SELECT count(*)::text || ':' ||
		count(DISTINCT (track_id, flag_key))::text FROM workout_recovery_hr`); keys != "1:1" {
		t.Fatalf("workout_recovery_hr keys = %s, want 1:1", keys)
	}
	owner := s.queryText(t, `SELECT count::text || ':' || octet_length(bpm)::text || ':' ||
		session_id || ':' ||
		to_char(observed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		FROM workout_recovery_hr`)
	if want := "60:60:replay-recovery-0602:2026-12-19T06:02:29Z"; owner != want {
		t.Fatalf("recovery row owner = %s, want the later observation %s", owner, want)
	}
	if recoverySignature(t, s) != rowBefore {
		t.Fatal("replay changed a stored recovery block")
	}
	if recoveryAfter, detailAfter := served(); recoveryAfter != recoveryBefore || detailAfter != detailBefore {
		t.Fatal("0x46 replay changed a served recovery value")
	}
	if cursor := s.queryText(t, `SELECT count(*)::text FROM transfer_cursors WHERE part_key = '0x46'`); cursor != "0" {
		t.Fatalf("0x46 cursor rows = %s, want none without a sent cursor", cursor)
	}

	// A pre-floor block is flagged per session; a retry never duplicates it.
	stale := recoveryHRBlock(time.Date(2023, 6, 1, 4, 0, 0, 0, time.UTC), []byte{90, 91})
	atC := time.Date(2026, 12, 19, 7, 0, 0, 0, time.UTC)
	sessionC := sessionPart(t, "replay-recovery-stale", atC, atC.Add(7*time.Second))
	flagged := s.uploadOK(t, sessionC, catalog, map[string][]byte{"0x46": stale})
	if flagged.Types["0x46"].Rows != 0 || flagged.Types["0x46"].Flagged != 1 || !flagged.Complete {
		t.Fatalf("flagged 0x46 upload = %+v", flagged)
	}
	if again := s.uploadOK(t, sessionC, catalog, map[string][]byte{"0x46": stale}); !reflect.DeepEqual(flagged, again) {
		t.Fatalf("flagged retry receipt = %+v, want %+v", again, flagged)
	}
	if keys := s.queryText(t, `SELECT count(*)::text || ':' ||
		count(DISTINCT (track_id, flag_key))::text FROM workout_recovery_hr WHERE out_of_range`); keys != "1:1" {
		t.Fatalf("flagged recovery keys = %s, want 1:1", keys)
	}
	if recoveryAfter, detailAfter := served(); recoveryAfter != recoveryBefore || detailAfter != detailBefore {
		t.Fatal("a flagged recovery block changed a served recovery value")
	}

	// A cursor on a complete 0x46 transfer is stored like any cursor-only type.
	nextStart := "2026-12-19T00:00:00Z"
	cursorCatalog := recoveryHRCatalogJSON(nextStart)
	atD := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC)
	sessionD := sessionPart(t, "replay-recovery-cursor", atD, atD.Add(7*time.Second))
	withCursor := s.uploadOK(t, sessionD, cursorCatalog, map[string][]byte{"0x46": raw})
	if !withCursor.Complete || withCursor.Types["0x46"].Rows != 1 {
		t.Fatalf("cursor 0x46 upload = %+v", withCursor)
	}
	if again := s.uploadOK(t, sessionD, cursorCatalog, map[string][]byte{"0x46": raw}); !reflect.DeepEqual(withCursor, again) {
		t.Fatalf("cursor retry receipt = %+v, want %+v", again, withCursor)
	}
	if cursor := cursorText(t, s, "0x46"); cursor != nextStart {
		t.Fatalf("0x46 cursor = %s, want %s", cursor, nextStart)
	}
	if n := s.count(t, "workout_recovery_hr"); n != 2 {
		t.Fatalf("workout_recovery_hr rows = %d, want 2 after a flagged session", n)
	}
	var cov struct {
		Types   map[string]*string `json:"types"`
		Cursors map[string]string  `json:"cursors"`
	}
	decodeRouteBody(t, s.get(t, dashboardClient, "/api/metrics/coverage", ""), &cov)
	if cov.Types["0x46"] != nil || cov.Cursors["0x46"] != nextStart {
		t.Fatalf("coverage 0x46 type %v cursor %q", cov.Types["0x46"], cov.Cursors["0x46"])
	}
}
