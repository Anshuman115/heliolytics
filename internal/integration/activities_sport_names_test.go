package integration

import (
	"encoding/json"
	"net/http"
	"testing"
)

type sportsActivityBody struct {
	Kind      string `json:"kind"`
	SportType int    `json:"sportType"`
	SportName string `json:"sportName"`
}

func TestActivitiesServeSportNamesFromTheStoredId(t *testing.T) {
	s := newStack(t)
	seedSyncSession(t, s, "sport-names")
	execute(t, s, `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id)
		VALUES
		('2026-11-30T06:00:00Z', 'workout', '2026-11-30T07:00:00Z', 1, 'Outdoor Running', false, '2026-11-30T06:00:00Z', 'sport-names'),
		('2026-11-30T09:00:00Z', 'auto', '2026-11-30T09:30:00Z', 0, 'Walk', false, '2026-11-30T09:00:00Z', 'sport-names')`)

	recorder := s.get(t, dashboardClient, "/api/activities", "from=2026-11-30&to=2026-11-30")
	if recorder.Code != http.StatusOK {
		t.Fatalf("activities status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Activities []sportsActivityBody `json:"activities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activities %s: %v", recorder.Body.String(), err)
	}
	if len(body.Activities) != 2 {
		t.Fatalf("activities = %d, want 2", len(body.Activities))
	}
	workout, auto := body.Activities[0], body.Activities[1]
	if workout.Kind != "workout" || workout.SportType != 1 || workout.SportName != "Outdoor run" {
		t.Fatalf("workout = %+v, want sport 1 served as Outdoor run", workout)
	}
	if auto.Kind != "auto" || auto.SportName != "Walk" {
		t.Fatalf("auto = %+v, want the stored Walk label", auto)
	}
}

func TestJuneWorkoutFixtureServesBadminton(t *testing.T) {
	s := newStack(t)
	s.uploadOK(t, realSession(t), realCatalog(t), realBlobs(t))

	recorder := s.get(t, dashboardClient, "/api/activities", "from=2026-06-22&to=2026-06-22")
	if recorder.Code != http.StatusOK {
		t.Fatalf("activities status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Activities []sportsActivityBody `json:"activities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activities %s: %v", recorder.Body.String(), err)
	}
	if len(body.Activities) != 1 {
		t.Fatalf("activities = %d, want the one June workout", len(body.Activities))
	}
	got := body.Activities[0]
	if got.Kind != "workout" || got.SportType != 92 || got.SportName != "Badminton" {
		t.Fatalf("June workout = %+v, want sport 92 served as Badminton", got)
	}
}
