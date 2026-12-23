package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"
)

func TestTruncatedWorkoutSummaryRejectsOnlyWorkout(t *testing.T) {
	s := newStack(t)
	start := time.Date(2026, 10, 16, 9, 4, 0, 0, time.UTC)
	session := sessionPart(t, "truncated-workout", start, start.Add(time.Hour))
	catalog := catalogPart(t,
		catalogEntry{Code: "0x01", RoundStart: istWallClock(start)},
		catalogEntry{Code: "0x05", RoundStart: istWallClock(start)},
	)
	var buffer bytes.Buffer
	buffer.Write([]byte{0x0a, 0x03, 0x32, 0x2e, 0x31})
	writeProtoMessage(&buffer, 2, protoVarint(1, uint64(start.Unix())))
	buffer.Write(appendUvarint(nil, uint64(7)<<3|2))
	buffer.Write(appendUvarint(nil, 2))
	buffer.Write([]byte{0x08, 0x80})
	truncated := buffer.Bytes()
	blobs := map[string][]byte{
		"0x01": activityMinute(70, 5),
		"0x05": truncated,
	}

	result := s.uploadOK(t, session, catalog, blobs)
	if result.Complete {
		t.Fatalf("complete = true with a rejected workout: %+v", result.Types)
	}
	bad := result.Types["0x05"]
	if bad.Status != "partial" || bad.Rows != 0 || bad.Dropped != 0 || bad.DataThrough != nil {
		t.Fatalf("0x05 = %+v, want partial with no rows", bad)
	}
	const warning = "type_rejected key=0x05 reason=malformed_protobuf offset=0"
	if len(bad.Warnings) != 1 || bad.Warnings[0] != warning {
		t.Fatalf("0x05 warnings = %v, want %q", bad.Warnings, warning)
	}
	good := result.Types["0x01"]
	if good.Status != "accepted" || good.Rows == 0 || good.DataThrough == nil {
		t.Fatalf("0x01 = %+v, want the sibling accepted", good)
	}
	raw := s.rawHex(t, "truncated-workout")
	if raw["0x05"] != fmt.Sprintf("%x", truncated) {
		t.Fatal("truncated 0x05 bytes were not kept raw")
	}
	if activities := s.count(t, "activities"); activities != 0 {
		t.Fatalf("activities = %d, want 0 for a rejected summary", activities)
	}
	if observations := s.count(t, "workout_observations"); observations != 0 {
		t.Fatalf("workout_observations = %d, want 0 for a rejected summary", observations)
	}
	if steps := s.count(t, "step_samples"); steps != 1 {
		t.Fatalf("step_samples = %d, want the sibling decoded", steps)
	}
}

func TestWorkoutSummaryDurationSourcesThroughIngest(t *testing.T) {
	start := time.Date(2026, 10, 16, 9, 4, 0, 0, time.UTC)

	t.Run("total duration without exercise sets the end", func(t *testing.T) {
		s := newStack(t)
		session := sessionPart(t, "total-duration", start, start.Add(time.Hour))
		catalog := catalogPart(t, catalogEntry{Code: "0x05", RoundStart: istWallClock(start)})
		record := workoutRecord(t, start, 900, 223)
		s.uploadOK(t, session, catalog, map[string][]byte{"0x05": record})

		if got := s.queryText(t, `SELECT
  to_char(started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') || '|' ||
  to_char(ended_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') || '|' ||
  coalesce(exercise_duration_s::text, 'null') || '|' ||
  coalesce(total_duration_s::text, 'null') || '|' ||
  coalesce(steps::text, 'null') || '|' ||
  track_id::text
FROM activities WHERE kind = 'workout'`); got != "2026-10-16T09:04:00Z|2026-10-16T09:19:00Z|null|900|null|1792141440" {
			t.Fatalf("stored workout = %s", got)
		}
	})

	t.Run("no duration keeps the summary raw and returns 200", func(t *testing.T) {
		s := newStack(t)
		session := sessionPart(t, "no-duration", start, start.Add(time.Hour))
		catalog := catalogPart(t, catalogEntry{Code: "0x05", RoundStart: istWallClock(start)})
		var buffer bytes.Buffer
		buffer.Write([]byte{0x0a, 0x03, 0x32, 0x2e, 0x31})
		writeProtoMessage(&buffer, 2, protoVarint(1, uint64(start.Unix())))
		writeProtoVarint(&buffer, 3, 223)
		record := buffer.Bytes()

		result := s.uploadOK(t, session, catalog, map[string][]byte{"0x05": record})
		summary := result.Types["0x05"]
		if summary.Status != "accepted" || summary.Rows != 0 || summary.Dropped != 1 || summary.DataThrough != nil {
			t.Fatalf("0x05 = %+v, want no canonical workout", summary)
		}
		if raw := s.rawHex(t, "no-duration"); raw["0x05"] != fmt.Sprintf("%x", record) {
			t.Fatal("summary without a duration was not kept raw")
		}
		if activities := s.count(t, "activities"); activities != 0 {
			t.Fatalf("activities = %d, want 0", activities)
		}
	})
}

func TestRealFixtureWorkoutSummaryColumnsServeSameWorkout(t *testing.T) {
	s := newStack(t)
	s.uploadOK(t, realSession(t), realCatalog(t), realBlobs(t))

	if got := s.queryText(t, `SELECT
  track_id::text || '|' || sport_subtype::text || '|' ||
  exercise_duration_s::text || '|' || total_duration_s::text || '|' ||
  training_load::text || '|' || coalesce(vo2max_raw::text, 'null') || '|' ||
  coalesce(steps::text, 'null')
FROM workout_observations`); got != "1782094816|6|5383|5383|63|null|null" {
		t.Fatalf("workout_observations summary = %s", got)
	}
	if got := s.queryText(t, `SELECT
  track_id::text || '|' || sport_subtype::text || '|' ||
  exercise_duration_s::text || '|' || total_duration_s::text || '|' ||
  training_load::text || '|' ||
  (aerobic_te = 3.4::real)::text || '|' ||
  (anaerobic_te = 1.5::real)::text || '|' ||
  (vo2max_raw IS NULL)::text || '|' || (steps IS NULL)::text
FROM activities WHERE kind = 'workout'`); got != "1782094816|6|5383|5383|63|true|true|true|true" {
		t.Fatalf("activities summary = %s", got)
	}

	recorder := s.get(t, appClient, "/api/activities", "from=2026-06-22&to=2026-06-22")
	if recorder.Code != 200 {
		t.Fatalf("activities status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Activities []map[string]json.RawMessage `json:"activities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activities: %v", err)
	}
	if len(body.Activities) != 1 {
		t.Fatalf("activities = %d, want one fixture workout", len(body.Activities))
	}
	allowed := map[string]bool{
		"id": true, "auto": true, "trainingLoad": true, "loadVsUsual": true, "kind": true, "dayKey": true, "startedAt": true, "endedAt": true,
		"durationSec": true, "sportType": true, "sportName": true,
		"calories": true, "avgHr": true, "maxHr": true, "minHr": true,
		"steps": true, "hasDetail": true,
	}
	for key := range body.Activities[0] {
		if !allowed[key] {
			t.Fatalf("unexpected activity key %q", key)
		}
	}
	if len(body.Activities[0]) != len(allowed) {
		t.Fatalf("activity keys = %d, want %d", len(body.Activities[0]), len(allowed))
	}
	var decoded struct {
		Activities []struct {
			Kind      string `json:"kind"`
			SportType int    `json:"sportType"`
			SportName string `json:"sportName"`
			StartedAt string `json:"startedAt"`
			EndedAt   string `json:"endedAt"`
			Steps     *int   `json:"steps"`
			HasDetail bool   `json:"hasDetail"`
		} `json:"activities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &decoded); err != nil || len(decoded.Activities) != 1 {
		t.Fatalf("decode activities: %v, entries=%d", err, len(decoded.Activities))
	}
	activity := decoded.Activities[0]
	if activity.Kind != "workout" || activity.SportType != 92 || activity.SportName != "Badminton" ||
		activity.StartedAt != "2026-06-22T02:20:16Z" || activity.EndedAt != "2026-06-22T03:49:59Z" ||
		!activity.HasDetail {
		t.Fatalf("activity = %+v, want the June fixture workout", activity)
	}
	// The strap sends no step total for badminton, so the minutes inside the
	// workout are served.
	counted := s.queryText(t, `SELECT sum(steps)::text FROM step_samples
WHERE NOT out_of_range AND sampled_at >= '2026-06-22T02:20:16Z' AND sampled_at < '2026-06-22T03:49:59Z'`)
	if activity.Steps == nil || strconv.Itoa(*activity.Steps) != counted {
		t.Fatalf("steps = %v, want %s from the stored minutes", activity.Steps, counted)
	}
}
