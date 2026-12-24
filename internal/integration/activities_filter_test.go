package integration

import (
	"encoding/json"
	"net/http"
	"testing"
)

type filteredActivity struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	SportID   *string `json:"sportId"`
	SportType int     `json:"sportType"`
	Auto      *bool   `json:"auto"`
}

func fetchActivities(t *testing.T, s *stack, query string) (int, []filteredActivity, string) {
	t.Helper()
	target := "from=2026-11-30&to=2026-11-30"
	if query != "" {
		target += "&" + query
	}
	recorder := s.get(t, dashboardClient, "/api/activities", target)
	if recorder.Code != http.StatusOK {
		return recorder.Code, nil, errorCode(t, recorder)
	}
	var body struct {
		Activities []filteredActivity `json:"activities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activities %s: %v", recorder.Body.String(), err)
	}
	return recorder.Code, body.Activities, ""
}

func TestActivitiesSportFiltersAndAutoFlag(t *testing.T) {
	s := newStack(t)
	seedSyncSession(t, s, "activity-filter")
	execute(t, s, `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, has_detail, observed_at, session_id)
		VALUES
		('2026-11-30T06:00:00Z', 'workout', '2026-11-30T07:00:00Z', 1, 'Outdoor Running', false, '2026-11-30T06:00:00Z', 'activity-filter'),
		('2026-11-30T08:00:00Z', 'auto', '2026-11-30T08:30:00Z', 2, 'Walk', false, '2026-11-30T08:00:00Z', 'activity-filter')`)

	for _, workout := range []map[string]any{
		{"clientId": "w_run", "sportId": "run", "sportFamily": "distance", "state": "finished",
			"startedAt": "2026-11-30T04:00:00Z", "endedAt": "2026-11-30T04:30:00Z"},
		{"clientId": "w_ride", "sportId": "ride", "sportFamily": "indoorCardio", "state": "finished",
			"startedAt": "2026-11-30T05:00:00Z", "endedAt": "2026-11-30T05:30:00Z"},
	} {
		clientID, _ := workout["clientId"].(string)
		workoutReply(t, s, workoutBody(t, workout), clientID)
	}

	status, all, code := fetchActivities(t, s, "")
	if status != http.StatusOK {
		t.Fatalf("unfiltered activities status=%d code=%q", status, code)
	}
	if len(all) != 4 {
		t.Fatalf("unfiltered activities = %d, want 4: %+v", len(all), all)
	}
	autos := 0
	for _, row := range all {
		if row.Auto == nil {
			t.Fatalf("row %+v has no auto field", row)
		}
		if row.Kind == "auto" {
			autos++
			if !*row.Auto {
				t.Fatalf("auto row has auto=false: %+v", row)
			}
		} else if *row.Auto {
			t.Fatalf("workout row has auto=true: %+v", row)
		}
	}
	if autos != 1 {
		t.Fatalf("auto rows = %d, want 1", autos)
	}

	cases := []struct {
		name    string
		query   string
		wantIDs func(filteredActivity) bool
		want    int
	}{
		{"sport only run", "sport=run", func(a filteredActivity) bool {
			return a.Kind == "workout" && a.SportID != nil && *a.SportID == "run"
		}, 1},
		{"sport only ride", "sport=ride", func(a filteredActivity) bool {
			return a.Kind == "workout" && a.SportID != nil && *a.SportID == "ride"
		}, 1},
		{"sportType only strap workout", "sportType=1", func(a filteredActivity) bool {
			return a.SportID == nil && a.SportType == 1 && a.Kind == "workout"
		}, 1},
		{"sportType only auto", "sportType=2", func(a filteredActivity) bool {
			return a.SportID == nil && a.SportType == 2 && a.Kind == "auto" && a.Auto != nil && *a.Auto
		}, 1},
		{"both matches either", "sport=run&sportType=1", func(a filteredActivity) bool {
			return (a.SportID != nil && *a.SportID == "run") || (a.SportID == nil && a.SportType == 1)
		}, 2},
		{"both run and auto", "sport=ride&sportType=2", func(a filteredActivity) bool {
			return (a.SportID != nil && *a.SportID == "ride") || (a.SportID == nil && a.SportType == 2)
		}, 2},
		{"sport no match", "sport=nope", func(filteredActivity) bool { return false }, 0},
		{"sportType no match", "sportType=99", func(filteredActivity) bool { return false }, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, rows, code := fetchActivities(t, s, tc.query)
			if status != http.StatusOK {
				t.Fatalf("status=%d code=%q", status, code)
			}
			if len(rows) != tc.want {
				t.Fatalf("rows = %d, want %d: %+v", len(rows), tc.want, rows)
			}
			for _, row := range rows {
				if !tc.wantIDs(row) {
					t.Fatalf("unexpected row: %+v", row)
				}
			}
		})
	}

	for _, query := range []string{"sportType=run", "sportType=1&sportType=2", "sport="} {
		recorder := s.get(t, dashboardClient, "/api/activities", "from=2026-11-30&to=2026-11-30&"+query)
		if recorder.Code != http.StatusBadRequest || errorCode(t, recorder) != "invalid_parameter" {
			t.Fatalf("query %s status=%d code=%q", query, recorder.Code, errorCode(t, recorder))
		}
		var envelope struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil || envelope.Error.Message == "" {
			t.Fatalf("query %s error body %s", query, recorder.Body.String())
		}
	}
}
