package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"
)

type activityDetailZoneBody struct {
	Zone int `json:"zone"`
	Sec  int `json:"sec"`
}

type activityDetailSplitBody struct {
	Km   int  `json:"km"`
	Sec  int  `json:"sec"`
	Zone *int `json:"zone"`
}

type activityDetailSetBody struct {
	N        *int     `json:"n"`
	Reps     *int     `json:"reps"`
	Kg       *float64 `json:"kg"`
	At       *string  `json:"at"`
	Exercise *string  `json:"exercise"`
	Done     *bool    `json:"done"`
	RestSec  *int     `json:"restSec"`
}

type activityDetailRoundBody struct {
	Round       int  `json:"round"`
	Bpm         int  `json:"bpm"`
	RestDropBpm *int `json:"restDropBpm"`
}

type activityDetailCompareBody struct {
	ID            string  `json:"id"`
	DistanceM     *int    `json:"distanceM"`
	PaceDeltaSec  *int    `json:"paceDeltaSec"`
	Label         *string `json:"label"`
	DayKey        string  `json:"dayKey"`
	AvgHrDelta    *int    `json:"avgHrDelta"`
	LiftedKgDelta *int    `json:"liftedKgDelta"`
}

type activityDetailBody struct {
	ID                string                     `json:"id"`
	Kind              string                     `json:"kind"`
	DayKey            string                     `json:"dayKey"`
	StartedAt         string                     `json:"startedAt"`
	EndedAt           string                     `json:"endedAt"`
	DurationSec       int                        `json:"durationSec"`
	SportType         int                        `json:"sportType"`
	SportName         string                     `json:"sportName"`
	DistanceM         *int                       `json:"distanceM"`
	Calories          *int                       `json:"calories"`
	AvgHr             *int                       `json:"avgHr"`
	MaxHr             *int                       `json:"maxHr"`
	MinHr             *int                       `json:"minHr"`
	Steps             *int                       `json:"steps"`
	HasDetail         bool                       `json:"hasDetail"`
	Source            string                     `json:"source"`
	CaloriesEstimated bool                       `json:"caloriesEstimated"`
	Zones             []activityDetailZoneBody   `json:"zones"`
	Splits            []activityDetailSplitBody  `json:"splits"`
	Sets              []activityDetailSetBody    `json:"sets"`
	Rounds            []activityDetailRoundBody  `json:"rounds"`
	TrainingLoad      *float64                   `json:"trainingLoad"`
	TrainingEffect    *float64                   `json:"trainingEffect"`
	RecoveryHours     *int                       `json:"recoveryHours"`
	HrDropBpm         *int                       `json:"hrDropBpm"`
	LoadUsual         *float64                   `json:"loadUsual"`
	CompareToLast     *activityDetailCompareBody `json:"compareToLast"`
	WeekSessions      int                        `json:"weekSessions"`
	TrainingEffectLbl *string                    `json:"trainingEffectLabel"`
	IntensityLabel    *string                    `json:"intensityLabel"`
	LoadLabel         *string                    `json:"loadLabel"`
	HrDropLabel       *string                    `json:"hrDropLabel"`
	AvgRestLabel      *string                    `json:"avgRestLabel"`
	Vo2Max            *float64                   `json:"vo2Max"`
	ElevationGainM    *int                       `json:"elevationGainM"`
	WorkSec           *int                       `json:"workSec"`
	RestSec           *int                       `json:"restSec"`
	BreathRpm         *float64                   `json:"breathRpm"`
	MindfulWeek       json.RawMessage            `json:"mindfulWeek"`
	AvgRestSec        *int                       `json:"avgRestSec"`
	AvgRestDropBpm    *int                       `json:"avgRestDropBpm"`
}

func decodeActivityDetail(t *testing.T, s *stack, id string) (activityDetailBody, map[string]json.RawMessage) {
	t.Helper()
	recorder := s.get(t, dashboardClient, "/api/activities/"+id, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("activity detail %s status %d: %s", id, recorder.Code, recorder.Body.String())
	}
	var body activityDetailBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode activity detail: %v (%s)", err, recorder.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode activity detail raw: %v", err)
	}
	return body, raw
}

func seedActivityDetailSession(t *testing.T, s *stack) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO sync_sessions
		(session_id, device_mac, started_at, ended_at, catalog)
		VALUES ('detail-session', '02:00:00:00:00:01',
			'2026-12-01T00:00:00Z', '2026-12-20T00:00:00Z', '{"chunked":[]}'::jsonb)
		ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("seed detail session: %v", err)
	}
}

func seedDetailWorkout(t *testing.T, s *stack, start, end time.Time, sportType int,
	trackID *int64, avgHR *int, aerobicTE *float64, hasDetail bool) {
	t.Helper()
	var trackArg, avgArg, aerobicArg any
	if trackID != nil {
		trackArg = *trackID
	}
	if avgHR != nil {
		avgArg = *avgHR
	}
	if aerobicTE != nil {
		aerobicArg = *aerobicTE
	}
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, avg_hr, has_detail,
		 observed_at, session_id, track_id, aerobic_te)
		VALUES ($1, 'workout', $2, $3, '', $4, $5, $1, 'detail-session', $6, $7)`,
		start, end, sportType, avgArg, hasDetail, trackArg, aerobicArg); err != nil {
		t.Fatalf("seed detail workout: %v", err)
	}
}

type detailSampleSeed struct {
	at         time.Time
	bpm        int
	outOfRange bool
}

func seedDetailSamples(t *testing.T, s *stack, track int64, workoutStart time.Time, samples ...detailSampleSeed) {
	t.Helper()
	for _, sample := range samples {
		if _, err := s.sql.Exec(t.Context(), `INSERT INTO workout_hr_samples
			(track_id, workout_started_at, sampled_at, bpm, session_id, observed_at, out_of_range)
			VALUES ($1, $2, $3, $4, 'detail-session', $3, $5)`,
			track, workoutStart, sample.at, sample.bpm, sample.outOfRange); err != nil {
			t.Fatalf("seed detail sample: %v", err)
		}
	}
}

func seedDetailEffect(t *testing.T, s *stack, at time.Time, recoveryMin int, endTime time.Time) {
	t.Helper()
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO workout_effects
		(effect_time, recovery_min, end_time, fields, session_id, observed_at)
		VALUES ($1, $2, $3, '{}'::jsonb, 'detail-session', $1)`,
		at, recoveryMin, endTime.Unix()); err != nil {
		t.Fatalf("seed detail effect: %v", err)
	}
}

func TestActivityDetailStrapWorkoutZonesAndRecovery(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200}`, http.StatusNoContent)
	seedActivityDetailSession(t, s)

	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	track := start.Unix()
	avgHR := 150
	aerobic := 3.4
	seedDetailWorkout(t, s, start, end, 92, &track, &avgHR, &aerobic, true)
	seedDetailSamples(t, s, track, start,
		detailSampleSeed{at: start, bpm: 90},
		detailSampleSeed{at: end.Add(-time.Minute), bpm: 150},
		detailSampleSeed{at: end, bpm: 140},
		detailSampleSeed{at: end.Add(time.Minute), bpm: 126},
	)
	seedDetailEffect(t, s, end, 61, end)

	id := "w" + strconv.FormatInt(start.Unix(), 10)
	body, raw := decodeActivityDetail(t, s, id)

	if body.ID != id || body.Kind != "workout" || body.DayKey != "2026-12-06" ||
		body.StartedAt != "2026-12-06T04:00:00Z" || body.EndedAt != "2026-12-06T05:00:00Z" ||
		body.DurationSec != 3600 || body.SportType != 92 || body.SportName != "Badminton" ||
		body.Source != "recorded" || body.CaloriesEstimated || !body.HasDetail {
		t.Fatalf("strap detail = %+v", body)
	}
	if body.AvgHr == nil || *body.AvgHr != 150 || body.TrainingEffect == nil || *body.TrainingEffect != 3.4 {
		t.Fatalf("strap hr/effect = %+v", body)
	}
	wantZones := []activityDetailZoneBody{
		{Zone: 0, Sec: 5}, {Zone: 1, Sec: 0}, {Zone: 2, Sec: 0},
		{Zone: 3, Sec: 6}, {Zone: 4, Sec: 0}, {Zone: 5, Sec: 0},
	}
	if fmt.Sprint(body.Zones) != fmt.Sprint(wantZones) {
		t.Fatalf("zones = %+v, want %+v", body.Zones, wantZones)
	}
	total := 0
	for _, zone := range body.Zones {
		total += zone.Sec
	}
	if total != 11 {
		t.Fatalf("zone seconds = %d, want 11", total)
	}
	if body.RecoveryHours == nil || *body.RecoveryHours != 2 || body.HrDropBpm == nil || *body.HrDropBpm != 24 {
		t.Fatalf("recovery = %+v, want hours 2 and drop 24", body)
	}
	if body.TrainingLoad != nil || body.LoadUsual != nil || body.CompareToLast != nil || body.WeekSessions != 1 {
		t.Fatalf("strap load/compare/week = %+v", body)
	}
	if string(raw["splits"]) != "null" || string(raw["sets"]) != "null" || string(raw["rounds"]) != "null" {
		t.Fatalf("strap collections = splits:%s sets:%s rounds:%s", raw["splits"], raw["sets"], raw["rounds"])
	}
}

func TestActivityDetailPhoneRunSplitsAndCaloriesEstimated(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200}`, http.StatusNoContent)

	const clientID = "w_detail_run_1"
	reply := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": clientID, "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": "2026-12-06T04:00:00Z", "endedAt": "2026-12-06T04:20:00Z",
		"distanceM": 2500, "steps": 300,
		"events": []any{}, "peakHrByRound": []any{}, "laps": []any{},
		"pauses": []any{map[string]any{"startedAt": "2026-12-06T04:06:30Z", "endedAt": "2026-12-06T04:07:30Z"}},
		"samples": []any{
			map[string]any{"ts": "2026-12-06T04:00:00Z", "lat": 12.97, "lng": 77.59, "hr": 130, "distanceM": 0},
			map[string]any{"ts": "2026-12-06T04:02:00Z", "lat": 12.971, "lng": 77.591, "hr": 140, "distanceM": 500},
			map[string]any{"ts": "2026-12-06T04:04:00Z", "lat": 12.972, "lng": 77.592, "hr": 150, "distanceM": 1000},
			map[string]any{"ts": "2026-12-06T04:06:00Z", "hr": 190},
			map[string]any{"ts": "2026-12-06T04:10:00Z", "lat": 12.973, "lng": 77.593, "hr": 160, "distanceM": 1500},
			map[string]any{"ts": "2026-12-06T04:13:00Z", "lat": 12.974, "lng": 77.594, "hr": 170, "distanceM": 2005},
		},
	}), clientID)
	id, _ := reply["id"].(string)
	if id == "" {
		t.Fatalf("workout reply id missing: %+v", reply)
	}

	body, raw := decodeActivityDetail(t, s, id)
	if body.Kind != "workout" || body.SportType != 0 || body.SportName != "" ||
		body.DayKey != "2026-12-06" || body.DurationSec != 1200 ||
		body.DistanceM == nil || *body.DistanceM != 2500 || body.Steps == nil || *body.Steps != 300 ||
		!body.HasDetail || body.Source != "recorded" || !body.CaloriesEstimated {
		t.Fatalf("phone detail = %+v", body)
	}
	if body.Calories != nil || body.AvgHr == nil || *body.AvgHr != 157 ||
		body.MaxHr == nil || *body.MaxHr != 190 || body.MinHr == nil || *body.MinHr != 130 {
		t.Fatalf("phone summary = %+v, want null calories and HR 157/190/130 from samples", body)
	}
	if string(raw["sportId"]) != `"run"` {
		t.Fatalf("phone detail sportId = %s, want \"run\"", raw["sportId"])
	}
	if string(raw["originalStart"]) != `"2026-12-06T04:00:00Z"` || string(raw["originalEnd"]) != `"2026-12-06T04:20:00Z"` {
		t.Fatalf("untrimmed original bounds = %s %s, want startedAt/endedAt", raw["originalStart"], raw["originalEnd"])
	}
	list := s.get(t, appClient, "/api/activities", "from=2026-12-06&to=2026-12-06")
	var listed struct {
		Activities []struct {
			ID        string `json:"id"`
			AvgHr     *int   `json:"avgHr"`
			MaxHr     *int   `json:"maxHr"`
			MinHr     *int   `json:"minHr"`
			HasDetail bool   `json:"hasDetail"`
		} `json:"activities"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || len(listed.Activities) != 1 ||
		listed.Activities[0].ID != id || !listed.Activities[0].HasDetail ||
		listed.Activities[0].AvgHr == nil || *listed.Activities[0].AvgHr != 157 ||
		listed.Activities[0].MaxHr == nil || *listed.Activities[0].MaxHr != 190 ||
		listed.Activities[0].MinHr == nil || *listed.Activities[0].MinHr != 130 {
		t.Fatalf("phone list row = %d %s", list.Code, list.Body.String())
	}
	zone3, zone4 := 3, 4
	wantSplits := []activityDetailSplitBody{
		{Km: 1, Sec: 240, Zone: &zone3},
		{Km: 2, Sec: 480, Zone: &zone4},
	}
	if len(body.Splits) != len(wantSplits) {
		t.Fatalf("splits = %+v, want %+v", body.Splits, wantSplits)
	}
	for i := range wantSplits {
		got, want := body.Splits[i], wantSplits[i]
		if got.Km != want.Km || got.Sec != want.Sec ||
			(got.Zone == nil) != (want.Zone == nil) ||
			(got.Zone != nil && *got.Zone != *want.Zone) {
			t.Fatalf("split %d = km %d sec %d zone %v, want %+v", i, got.Km, got.Sec, got.Zone, want)
		}
	}
	wantZones := []activityDetailZoneBody{
		{Zone: 0, Sec: 0}, {Zone: 1, Sec: 0}, {Zone: 2, Sec: 5},
		{Zone: 3, Sec: 10}, {Zone: 4, Sec: 6}, {Zone: 5, Sec: 5},
	}
	if fmt.Sprint(body.Zones) != fmt.Sprint(wantZones) {
		t.Fatalf("phone zones = %+v, want %+v", body.Zones, wantZones)
	}
	if body.TrainingLoad != nil || body.LoadUsual != nil || body.CompareToLast != nil ||
		body.WeekSessions != 1 || body.CaloriesEstimated == false {
		t.Fatalf("phone load/compare/week = %+v", body)
	}
	if string(raw["sets"]) != "null" || string(raw["rounds"]) != "null" {
		t.Fatalf("phone collections = sets:%s rounds:%s", raw["sets"], raw["rounds"])
	}
}

func TestActivityDetailNoHRAndFirstWorkoutOfSport(t *testing.T) {
	s := newStack(t)
	seedActivityDetailSession(t, s)
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	seedDetailWorkout(t, s, start, start.Add(time.Hour), 92, nil, nil, nil, false)

	id := "w" + strconv.FormatInt(start.Unix(), 10)
	body, raw := decodeActivityDetail(t, s, id)

	if string(raw["zones"]) != "[]" {
		t.Fatalf("no-HR zones = %s, want []", raw["zones"])
	}
	if body.TrainingLoad != nil || body.LoadUsual != nil || body.CompareToLast != nil ||
		body.TrainingEffect != nil || body.RecoveryHours != nil || body.HrDropBpm != nil {
		t.Fatalf("no-HR detail = %+v, want null load/compare/effect/recovery", body)
	}
	if body.Zones == nil || len(body.Zones) != 0 {
		t.Fatalf("decoded zones = %#v, want empty", body.Zones)
	}
	if body.Source != "recorded" || body.CaloriesEstimated || body.WeekSessions != 1 {
		t.Fatalf("no-HR basics = %+v", body)
	}
	if string(raw["splits"]) != "null" || string(raw["sets"]) != "null" || string(raw["rounds"]) != "null" {
		t.Fatalf("no-HR collections = %s/%s/%s", raw["splits"], raw["sets"], raw["rounds"])
	}
}

func TestActivityDetailUnknownMalformedAndWrongMethod(t *testing.T) {
	s := newStack(t)
	for _, id := range []string{
		"act_0000000000000000", "w123", "u123", "nope", "act_bad",
		"act_ABCDEF0123456789", "act_000000000000000", "w", "w01",
	} {
		recorder := s.get(t, dashboardClient, "/api/activities/"+id, "")
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("id %q status = %d, want 404", id, recorder.Code)
		}
		if code := errorCode(t, recorder); code != "not_found" {
			t.Fatalf("id %q code = %q, want not_found", id, code)
		}
	}

	recording := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_unfinished", "sportId": "run", "state": "recording",
		"startedAt": "2026-12-06T04:00:00Z",
		"samples":   []any{map[string]any{"ts": "2026-12-06T04:00:05Z", "hr": 140}},
	}), "w_unfinished")
	unfinishedID, _ := recording["id"].(string)
	if unfinishedID == "" {
		t.Fatalf("recording reply = %+v", recording)
	}
	recorder := s.get(t, dashboardClient, "/api/activities/"+unfinishedID, "")
	if recorder.Code != http.StatusNotFound || errorCode(t, recorder) != "not_found" {
		t.Fatalf("unfinished phone detail = %d %s", recorder.Code, recorder.Body.String())
	}

	wrong := s.serve(s.newRequest(t, appClient, http.MethodPost, "/api/activities/w123", "", nil, ""))
	if wrong.Code != http.StatusMethodNotAllowed || wrong.Header().Get("Allow") != "DELETE, GET, PATCH" {
		t.Fatalf("wrong method = %d allow=%q", wrong.Code, wrong.Header().Get("Allow"))
	}
	anonymous := s.serve(mustNewRequest(t, http.MethodGet, "/api/activities/w123"))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d", anonymous.Code)
	}
}

func TestActivityDetailPhoneSetsRoundsAndCompareToLast(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"maxHr":200}`, http.StatusNoContent)

	prior := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_prior_strength", "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": "2026-11-27T04:00:00Z", "endedAt": "2026-11-27T04:25:00Z",
		"distanceM": 4000,
		"events": []any{
			map[string]any{"type": "set", "n": 1, "reps": 10, "kg": 40, "at": "2026-11-27T04:05:00Z"},
		},
		"peakHrByRound": []any{},
	}), "w_prior_strength")
	priorID, _ := prior["id"].(string)

	current := workoutReply(t, s, workoutBody(t, map[string]any{
		"clientId": "w_current_strength", "sportId": "run", "sportFamily": "distance",
		"state": "finished", "startedAt": "2026-12-06T04:00:00Z", "endedAt": "2026-12-06T04:30:00Z",
		"distanceM": 5000,
		"plan":      map[string]any{"exercise": "Squat"},
		"events": []any{
			map[string]any{"type": "set", "n": 1, "reps": 10, "kg": 50, "at": "2026-12-06T04:05:00Z"},
			map[string]any{"type": "set", "n": 2, "reps": 5, "kg": 60, "at": "2026-12-06T04:10:00Z"},
			map[string]any{"type": "round", "n": 3, "at": "2026-12-06T04:12:00Z"},
		},
		"peakHrByRound": []any{map[string]any{"round": 1, "bpm": 160}},
	}), "w_current_strength")
	currentID, _ := current["id"].(string)

	body, raw := decodeActivityDetail(t, s, currentID)
	if len(body.Sets) != 2 {
		t.Fatalf("sets = %+v, want 2", body.Sets)
	}
	if body.Sets[0].N == nil || *body.Sets[0].N != 1 || body.Sets[0].Reps == nil || *body.Sets[0].Reps != 10 ||
		body.Sets[0].Kg == nil || *body.Sets[0].Kg != 50 || body.Sets[0].At == nil ||
		*body.Sets[0].At != "2026-12-06T04:05:00Z" || body.Sets[0].Exercise == nil ||
		*body.Sets[0].Exercise != "Squat" || body.Sets[0].Done != nil || body.Sets[0].RestSec != nil {
		t.Fatalf("first set = %+v", body.Sets[0])
	}
	var rawSets []map[string]json.RawMessage
	if err := json.Unmarshal(raw["sets"], &rawSets); err != nil || len(rawSets) != 2 {
		t.Fatalf("raw sets = %s (%v)", raw["sets"], err)
	}
	if string(rawSets[0]["done"]) != "null" || string(rawSets[0]["restSec"]) != "null" {
		t.Fatalf("raw set nulls = done:%s restSec:%s", rawSets[0]["done"], rawSets[0]["restSec"])
	}
	if len(body.Rounds) != 1 || body.Rounds[0].Round != 1 || body.Rounds[0].Bpm != 160 ||
		body.Rounds[0].RestDropBpm != nil {
		t.Fatalf("rounds = %+v", body.Rounds)
	}
	if body.CompareToLast == nil {
		t.Fatal("compareToLast is nil, want the prior run")
	}
	compare := body.CompareToLast
	if compare.ID != priorID || compare.DayKey != "2026-11-27" ||
		compare.DistanceM == nil || *compare.DistanceM != 4000 ||
		compare.PaceDeltaSec == nil || *compare.PaceDeltaSec != -15 ||
		compare.AvgHrDelta != nil || compare.Label != nil ||
		compare.LiftedKgDelta == nil || *compare.LiftedKgDelta != 400 {
		t.Fatalf("compare = %+v, want prior %s, pace -15, lifted 400", compare, priorID)
	}
	if body.WeekSessions != 1 || body.TrainingLoad != nil || body.LoadUsual != nil {
		t.Fatalf("weekly/load = %+v", body)
	}
}

func TestActivityDetailTrainingLoadAndLoadUsual(t *testing.T) {
	s := newStack(t)
	putProfileOK(t, s, `{"birthDate":"1990-01-01","sex":"male","maxHr":200}`, http.StatusNoContent)
	seedActivityDetailSession(t, s)

	if _, err := s.sql.Exec(t.Context(), `INSERT INTO daily_metrics (day_key, resting_hr)
		VALUES ('2026-12-05', 60), ('2026-12-06', 60)`); err != nil {
		t.Fatalf("seed daily metrics: %v", err)
	}
	priorStart := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	priorTrack := priorStart.Unix()
	seedDetailWorkout(t, s, priorStart, priorStart.Add(12*time.Hour), 92, &priorTrack, nil, nil, true)
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO workout_hr_samples
		(track_id, workout_started_at, sampled_at, bpm, session_id, observed_at)
		SELECT $1::bigint, $2::timestamptz, $2::timestamptz + g * interval '1 minute', 120, 'detail-session', $2::timestamptz
		FROM generate_series(0, 719) g`, priorTrack, priorStart); err != nil {
		t.Fatalf("seed prior hr samples: %v", err)
	}
	currentStart := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	currentTrack := currentStart.Unix()
	seedDetailWorkout(t, s, currentStart, currentStart.Add(12*time.Hour), 92, &currentTrack, nil, nil, true)
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO workout_hr_samples
		(track_id, workout_started_at, sampled_at, bpm, session_id, observed_at)
		SELECT $1::bigint, $2::timestamptz, $2::timestamptz + g * interval '1 minute', 120, 'detail-session', $2::timestamptz
		FROM generate_series(0, 719) g`, currentTrack, currentStart); err != nil {
		t.Fatalf("seed current hr samples: %v", err)
	}

	id := "w" + strconv.FormatInt(currentStart.Unix(), 10)
	body, _ := decodeActivityDetail(t, s, id)
	if body.TrainingLoad == nil || *body.TrainingLoad <= 0 {
		t.Fatalf("trainingLoad = %v, want a positive load", body.TrainingLoad)
	}
	if body.LoadUsual == nil || *body.LoadUsual != *body.TrainingLoad {
		t.Fatalf("loadUsual = %v, want the single prior workout load %v", body.LoadUsual, *body.TrainingLoad)
	}
}

func TestActivityDetailAutoActivity(t *testing.T) {
	s := newStack(t)
	seedActivityDetailSession(t, s)
	start := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	end := start.Add(20 * time.Minute)
	if _, err := s.sql.Exec(t.Context(), `INSERT INTO activities
		(started_at, kind, ended_at, sport_type, sport_name, calories, has_detail, observed_at, session_id)
		VALUES ($1, 'auto', $2, 92, 'Stored Auto Name', 120, false, $1, 'detail-session')`,
		start, end); err != nil {
		t.Fatalf("seed auto activity: %v", err)
	}

	id := "u" + strconv.FormatInt(start.Unix(), 10)
	body, raw := decodeActivityDetail(t, s, id)
	if body.Kind != "auto" || body.Source != "auto" || body.SportName != "Stored Auto Name" ||
		body.CaloriesEstimated || body.Calories == nil || *body.Calories != 120 ||
		body.DurationSec != 1200 {
		t.Fatalf("auto detail = %+v", body)
	}
	if string(raw["zones"]) != "[]" || body.TrainingLoad != nil || body.LoadUsual != nil ||
		body.CompareToLast != nil || body.RecoveryHours != nil || body.HrDropBpm != nil {
		t.Fatalf("auto derived fields = zones:%s %+v", raw["zones"], body)
	}
	if string(raw["splits"]) != "null" || string(raw["sets"]) != "null" || string(raw["rounds"]) != "null" {
		t.Fatalf("auto collections = %s/%s/%s", raw["splits"], raw["sets"], raw["rounds"])
	}
}
