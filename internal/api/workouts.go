package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const maxWorkoutBody int64 = 4 << 20

var workoutStates = map[string]bool{"recording": true, "paused": true, "finished": true}
var workoutFamilies = map[string]bool{
	"distance": true, "indoorCardio": true, "strength": true, "mindBody": true, "games": true, "other": true,
}
var workoutEventTypes = map[string]bool{"set": true, "rep": true, "round": true, "period": true}

type workoutsHandler struct {
	st  *store.Store
	now func() time.Time
}

type workoutTrackPointResponse struct {
	TS        string  `json:"ts"`
	Lat       float64 `json:"lat"`
	LNG       float64 `json:"lng"`
	AccM      *int    `json:"accM,omitempty"`
	HR        *int    `json:"hr,omitempty"`
	DistanceM *int    `json:"distanceM,omitempty"`
}

type workoutHRSampleResponse struct {
	TS string `json:"ts"`
	HR int    `json:"hr"`
}

type workoutResponse struct {
	ID            string                      `json:"id"`
	SportID       string                      `json:"sportId"`
	SportFamily   *string                     `json:"sportFamily,omitempty"`
	State         string                      `json:"state"`
	StartedAt     string                      `json:"startedAt"`
	EndedAt       *string                     `json:"endedAt,omitempty"`
	DistanceM     *int                        `json:"distanceM,omitempty"`
	PaceSecPerKm  *int                        `json:"paceSecPerKm,omitempty"`
	ElapsedSec    *int                        `json:"elapsedSec,omitempty"`
	Steps         *int                        `json:"steps,omitempty"`
	Plan          json.RawMessage             `json:"plan,omitempty"`
	Events        json.RawMessage             `json:"events"`
	PeakHRByRound json.RawMessage             `json:"peakHrByRound"`
	Effort        *int                        `json:"effort,omitempty"`
	Laps          json.RawMessage             `json:"laps"`
	Pauses        json.RawMessage             `json:"pauses"`
	GPS           []workoutTrackPointResponse `json:"gps"`
	HRSamples     []workoutHRSampleResponse   `json:"hrSamples"`
}

var workoutFields = map[string]bool{
	"clientId": true, "sportId": true, "sportFamily": true, "state": true,
	"startedAt": true, "endedAt": true, "distanceM": true, "paceSecPerKm": true,
	"elapsedSec": true, "steps": true, "effort": true, "plan": true,
	"events": true, "peakHrByRound": true, "laps": true, "pauses": true, "samples": true,
}

func prepareWorkout(r *http.Request, body []byte) (any, error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	for key := range fields {
		if !workoutFields[key] {
			return nil, invalid
		}
	}
	rawClient, present := fields["clientId"]
	if !present {
		return nil, invalid
	}
	clientID, ok := decodeNonNullString(rawClient)
	if !ok || clientID == "" || clientID != pathParam(r, "clientId") {
		return nil, invalid
	}
	rawSport, present := fields["sportId"]
	if !present {
		return nil, invalid
	}
	sportID, ok := decodeNonNullString(rawSport)
	if !ok || sportID == "" {
		return nil, invalid
	}
	rawState, present := fields["state"]
	if !present {
		return nil, invalid
	}
	state, ok := decodeNonNullString(rawState)
	if !ok || !workoutStates[state] {
		return nil, invalid
	}
	rawStart, present := fields["startedAt"]
	if !present {
		return nil, invalid
	}
	startedAt, ok := decodeWorkoutInstant(rawStart)
	if !ok {
		return nil, invalid
	}
	write := store.PhoneWorkoutWrite{
		ClientID:  clientID,
		SportID:   sportID,
		State:     state,
		StartedAt: startedAt,
		Samples:   []store.PhoneWorkoutSample{},
	}
	if raw, present := fields["sportFamily"]; present {
		if trimmed := bytes.TrimSpace(raw); string(trimmed) != "null" {
			family, ok := decodeString(trimmed)
			if !ok || !workoutFamilies[family] {
				return nil, invalid
			}
			write.SportFamily = new(family)
		}
	}
	if raw, present := fields["endedAt"]; present {
		value, ok := decodeWorkoutOptionalInstant(raw)
		if !ok {
			return nil, invalid
		}
		write.EndedAt = value
	}
	if write.EndedAt != nil && !write.EndedAt.After(write.StartedAt) {
		return nil, invalid
	}
	if state == "finished" && write.EndedAt == nil {
		return nil, invalid
	}
	intFields := []struct {
		name   string
		target **int
	}{
		{"distanceM", &write.DistanceM},
		{"paceSecPerKm", &write.PaceSecPerKm},
		{"elapsedSec", &write.ElapsedSec},
		{"steps", &write.Steps},
		{"effort", &write.Effort},
	}
	for _, field := range intFields {
		raw, present := fields[field.name]
		if !present {
			continue
		}
		value, ok := decodeWorkoutOptionalInt(raw)
		if !ok {
			return nil, invalid
		}
		*field.target = value
	}
	if raw, present := fields["plan"]; present {
		plan, ok := validateWorkoutPlan(raw)
		if !ok {
			return nil, invalid
		}
		write.Plan = plan
	}
	events, ok := optionalWorkoutArray(fields, "events", validateWorkoutEvent)
	if !ok {
		return nil, invalid
	}
	write.Events = events
	peaks, ok := optionalWorkoutArray(fields, "peakHrByRound", validateWorkoutPeak)
	if !ok {
		return nil, invalid
	}
	write.PeakHRByRound = peaks
	laps, ok := optionalWorkoutArray(fields, "laps", validateWorkoutLap)
	if !ok {
		return nil, invalid
	}
	write.Laps = laps
	pauses, ok := optionalWorkoutArray(fields, "pauses", validateWorkoutPause)
	if !ok {
		return nil, invalid
	}
	write.Pauses = pauses
	if raw, present := fields["samples"]; present {
		items, ok := decodeWorkoutArray(raw)
		if !ok {
			return nil, invalid
		}
		for index, item := range items {
			sample, ok := validateWorkoutSample(item)
			if !ok {
				return nil, invalid
			}
			sample.Seq = index
			write.Samples = append(write.Samples, sample)
		}
	}
	write.RequestHash = sha256.Sum256(body)
	return &write, nil
}

func optionalWorkoutArray(fields map[string]json.RawMessage, name string,
	validate func(json.RawMessage) bool) ([]byte, bool) {
	raw, present := fields[name]
	if !present {
		return []byte("[]"), true
	}
	items, ok := decodeWorkoutArray(raw)
	if !ok {
		return nil, false
	}
	for _, item := range items {
		if !validate(item) {
			return nil, false
		}
	}
	return append([]byte(nil), bytes.TrimSpace(raw)...), true
}

func decodeWorkoutArray(raw json.RawMessage) ([]json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, false
	}
	return items, true
}

func workoutObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	fields, failure := strictObject(raw)
	if failure != nil {
		return nil, false
	}
	return fields, true
}

func allowedWorkoutKeys(fields map[string]json.RawMessage, allowed ...string) bool {
	for key := range fields {
		matched := false
		for _, name := range allowed {
			if key == name {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func validateWorkoutPlan(raw json.RawMessage) ([]byte, bool) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return nil, true
	}
	fields, ok := workoutObject(trimmed)
	if !ok || !allowedWorkoutKeys(fields, "sets", "reps", "restSec", "exercise") {
		return nil, false
	}
	for _, name := range []string{"sets", "reps", "restSec"} {
		if value, present := fields[name]; present {
			if _, ok := decodeWorkoutOptionalInt(value); !ok {
				return nil, false
			}
		}
	}
	if value, present := fields["exercise"]; present {
		if _, ok := decodeNullableString(value); !ok {
			return nil, false
		}
	}
	return append([]byte(nil), trimmed...), true
}

func validateWorkoutEvent(raw json.RawMessage) bool {
	fields, ok := workoutObject(raw)
	if !ok || !allowedWorkoutKeys(fields, "type", "n", "at", "reps", "kg", "durationSec") {
		return false
	}
	eventType, ok := requiredWorkoutString(fields, "type")
	if !ok || !workoutEventTypes[eventType] {
		return false
	}
	if _, ok := requiredWorkoutInt(fields, "n"); !ok {
		return false
	}
	at, present := fields["at"]
	if !present {
		return false
	}
	if _, ok := decodeWorkoutInstant(at); !ok {
		return false
	}
	for _, name := range []string{"reps", "kg", "durationSec"} {
		if value, present := fields[name]; present {
			if _, ok := decodeWorkoutOptionalInt(value); !ok {
				return false
			}
		}
	}
	return true
}

func validateWorkoutPeak(raw json.RawMessage) bool {
	fields, ok := workoutObject(raw)
	if !ok || !allowedWorkoutKeys(fields, "round", "bpm") {
		return false
	}
	if _, ok := requiredWorkoutInt(fields, "round"); !ok {
		return false
	}
	_, ok = requiredWorkoutInt(fields, "bpm")
	return ok
}

func validateWorkoutLap(raw json.RawMessage) bool {
	fields, ok := workoutObject(raw)
	if !ok || !allowedWorkoutKeys(fields, "n", "at", "distanceM") {
		return false
	}
	if _, ok := requiredWorkoutInt(fields, "n"); !ok {
		return false
	}
	at, present := fields["at"]
	if !present {
		return false
	}
	if _, ok := decodeWorkoutInstant(at); !ok {
		return false
	}
	if value, present := fields["distanceM"]; present {
		if _, ok := decodeWorkoutOptionalInt(value); !ok {
			return false
		}
	}
	return true
}

func validateWorkoutPause(raw json.RawMessage) bool {
	fields, ok := workoutObject(raw)
	if !ok || !allowedWorkoutKeys(fields, "startedAt", "endedAt") {
		return false
	}
	start, present := fields["startedAt"]
	if !present {
		return false
	}
	if _, ok := decodeWorkoutInstant(start); !ok {
		return false
	}
	if end, present := fields["endedAt"]; present {
		if _, ok := decodeWorkoutOptionalInstant(end); !ok {
			return false
		}
	}
	return true
}

func validateWorkoutSample(raw json.RawMessage) (store.PhoneWorkoutSample, bool) {
	fields, ok := workoutObject(raw)
	if !ok || !allowedWorkoutKeys(fields, "ts", "lat", "lng", "accM", "hr", "distanceM") {
		return store.PhoneWorkoutSample{}, false
	}
	tsRaw, present := fields["ts"]
	if !present {
		return store.PhoneWorkoutSample{}, false
	}
	ts, ok := decodeWorkoutInstant(tsRaw)
	if !ok {
		return store.PhoneWorkoutSample{}, false
	}
	sample := store.PhoneWorkoutSample{TS: ts}
	var haveLat, haveLNG bool
	if raw, present := fields["lat"]; present {
		sample.Lat, haveLat = decodeWorkoutOptionalFloat(raw)
		if !haveLat {
			return store.PhoneWorkoutSample{}, false
		}
	}
	if raw, present := fields["lng"]; present {
		sample.LNG, haveLNG = decodeWorkoutOptionalFloat(raw)
		if !haveLNG {
			return store.PhoneWorkoutSample{}, false
		}
	}
	if haveLat != haveLNG || (haveLat && sample.Lat != nil) != (haveLNG && sample.LNG != nil) {
		return store.PhoneWorkoutSample{}, false
	}
	if raw, present := fields["accM"]; present {
		value, ok := decodeWorkoutOptionalInt(raw)
		if !ok {
			return store.PhoneWorkoutSample{}, false
		}
		sample.AccM = value
	}
	if raw, present := fields["hr"]; present {
		value, ok := decodeWorkoutOptionalInt(raw)
		if !ok {
			return store.PhoneWorkoutSample{}, false
		}
		sample.HR = value
	}
	if raw, present := fields["distanceM"]; present {
		value, ok := decodeWorkoutOptionalInt(raw)
		if !ok {
			return store.PhoneWorkoutSample{}, false
		}
		sample.DistanceM = value
	}
	if sample.Lat == nil && sample.HR == nil {
		return store.PhoneWorkoutSample{}, false
	}
	return sample, true
}

func requiredWorkoutString(fields map[string]json.RawMessage, name string) (string, bool) {
	raw, present := fields[name]
	if !present {
		return "", false
	}
	return decodeNonNullString(raw)
}

func requiredWorkoutInt(fields map[string]json.RawMessage, name string) (int, bool) {
	raw, present := fields[name]
	if !present {
		return 0, false
	}
	value, ok := decodeWorkoutOptionalInt(raw)
	if !ok || value == nil {
		return 0, false
	}
	return *value, true
}

func decodeWorkoutOptionalInt(raw json.RawMessage) (*int, bool) {
	number, ok := decodeNullableNumber(raw)
	if !ok {
		return nil, false
	}
	if number == nil {
		return nil, true
	}
	value, err := strconv.ParseInt(number.String(), 10, 64)
	if err != nil || value < math.MinInt32 || value > math.MaxInt32 {
		return nil, false
	}
	return new(int(value)), true
}

func decodeWorkoutOptionalFloat(raw json.RawMessage) (*float64, bool) {
	number, ok := decodeNullableNumber(raw)
	if !ok {
		return nil, false
	}
	if number == nil {
		return nil, true
	}
	value, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, false
	}
	return &value, true
}

func decodeWorkoutInstant(raw json.RawMessage) (time.Time, bool) {
	text, ok := decodeNonNullString(raw)
	if !ok {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, false
	}
	return at.UTC().Truncate(time.Microsecond), true
}

func decodeWorkoutOptionalInstant(raw json.RawMessage) (*time.Time, bool) {
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil, true
	}
	at, ok := decodeWorkoutInstant(raw)
	if !ok {
		return nil, false
	}
	return &at, true
}

func (h *workoutsHandler) put(w http.ResponseWriter, r *http.Request) {
	payload, ok := middleware.Payload(r).(*store.PhoneWorkoutWrite)
	if !ok {
		middleware.WriteCode(w, http.StatusInternalServerError, middleware.CodeInternal)
		return
	}
	saved, err := ingest.SavePhoneWorkout(r.Context(), h.st, *payload, h.now().UTC())
	if err != nil {
		writeStoreFailure(w, "/api/workouts", err, "")
		return
	}
	writeJSON(w, http.StatusOK, workoutResponseOf(saved))
}

func workoutResponseOf(workout store.PhoneWorkout) workoutResponse {
	out := workoutResponse{
		ID:            workout.ID,
		SportID:       workout.SportID,
		SportFamily:   workout.SportFamily,
		State:         workout.State,
		StartedAt:     formatInstant(workout.StartedAt),
		EndedAt:       formatOptional(workout.EndedAt),
		DistanceM:     workout.DistanceM,
		PaceSecPerKm:  workout.PaceSecPerKm,
		ElapsedSec:    workout.ElapsedSec,
		Steps:         workout.Steps,
		Plan:          responseJSON(workout.Plan),
		Events:        json.RawMessage(responseJSON(workout.Events)),
		PeakHRByRound: json.RawMessage(responseJSON(workout.PeakHRByRound)),
		Effort:        workout.Effort,
		Laps:          json.RawMessage(responseJSON(workout.Laps)),
		Pauses:        json.RawMessage(responseJSON(workout.Pauses)),
		GPS:           []workoutTrackPointResponse{},
		HRSamples:     []workoutHRSampleResponse{},
	}
	for _, sample := range workout.Samples {
		if sample.Lat != nil && sample.LNG != nil {
			out.GPS = append(out.GPS, workoutTrackPointResponse{
				TS:        formatInstant(sample.TS),
				Lat:       *sample.Lat,
				LNG:       *sample.LNG,
				AccM:      sample.AccM,
				HR:        sample.HR,
				DistanceM: sample.DistanceM,
			})
		} else if sample.HR != nil {
			out.HRSamples = append(out.HRSamples, workoutHRSampleResponse{
				TS: formatInstant(sample.TS),
				HR: *sample.HR,
			})
		}
	}
	return out
}

func responseJSON(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return json.RawMessage(raw)
}
