package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/maxhr"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type activitySetResponse struct {
	N        *int     `json:"n"`
	Reps     *int     `json:"reps"`
	Kg       *float64 `json:"kg"`
	At       *string  `json:"at"`
	Exercise *string  `json:"exercise"`
	Done     *bool    `json:"done"`
	RestSec  *int     `json:"restSec"`
}

type activityRoundResponse struct {
	Round       int  `json:"round"`
	Bpm         int  `json:"bpm"`
	RestDropBpm *int `json:"restDropBpm"`
}

type activityDetailResponse struct {
	ID                  string                  `json:"id"`
	Kind                string                  `json:"kind"`
	DayKey              string                  `json:"dayKey"`
	StartedAt           string                  `json:"startedAt"`
	EndedAt             string                  `json:"endedAt"`
	DurationSec         int                     `json:"durationSec"`
	SportType           int                     `json:"sportType"`
	SportName           string                  `json:"sportName"`
	DistanceM           *int                    `json:"distanceM"`
	Calories            *int                    `json:"calories"`
	AvgHr               *int                    `json:"avgHr"`
	MaxHr               *int                    `json:"maxHr"`
	MinHr               *int                    `json:"minHr"`
	Steps               *int                    `json:"steps"`
	HasDetail           bool                    `json:"hasDetail"`
	Source              string                  `json:"source"`
	CaloriesEstimated   bool                    `json:"caloriesEstimated"`
	Zones               []activitydetail.Zone   `json:"zones"`
	Splits              []activitydetail.Split  `json:"splits"`
	Sets                []activitySetResponse   `json:"sets"`
	Rounds              []activityRoundResponse `json:"rounds"`
	TrainingLoad        *float64                `json:"trainingLoad"`
	TrainingEffect      *float64                `json:"trainingEffect"`
	RecoveryHours       *int                    `json:"recoveryHours"`
	HrDropBpm           *int                    `json:"hrDropBpm"`
	LoadUsual           *float64                `json:"loadUsual"`
	CompareToLast       *activitydetail.Compare `json:"compareToLast"`
	WeekSessions        int                     `json:"weekSessions"`
	Vo2Max              *float64                `json:"vo2Max"`
	ElevationGainM      *int                    `json:"elevationGainM"`
	IntensityLabel      *string                 `json:"intensityLabel"`
	LoadLabel           *string                 `json:"loadLabel"`
	TrainingEffectLabel *string                 `json:"trainingEffectLabel"`
	HrDropLabel         *string                 `json:"hrDropLabel"`
	AvgRestLabel        *string                 `json:"avgRestLabel"`
	WorkSec             *int                    `json:"workSec"`
	RestSec             *int                    `json:"restSec"`
	BreathRpm           *float64                `json:"breathRpm"`
	MindfulWeek         *activityMindfulWeek    `json:"mindfulWeek"`
	AvgRestSec          *int                    `json:"avgRestSec"`
	AvgRestDropBpm      *int                    `json:"avgRestDropBpm"`
}

type activityMindfulWeek struct {
	Done  *int `json:"done"`
	Total *int `json:"total"`
}

type phonePlanPayload struct {
	Exercise *string `json:"exercise"`
}

type phoneEventPayload struct {
	Type string     `json:"type"`
	N    *int       `json:"n"`
	Reps *int       `json:"reps"`
	Kg   *float64   `json:"kg"`
	At   *time.Time `json:"at"`
}

type phonePeakPayload struct {
	Round int `json:"round"`
	Bpm   int `json:"bpm"`
}

type phoneDetailParts struct {
	exercise *string
	events   []phoneEventPayload
	sets     []activitySetResponse
	lifts    []activitydetail.LiftSet
	rounds   []activityRoundResponse
	pauses   []activitydetail.Pause
}

func (h *metricsHandler) activityDetail(w http.ResponseWriter, r *http.Request) {
	id := pathParam(r, "id")
	phone, kind, startedAt, ok := parseActivityID(id)
	if !ok {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	ctx := r.Context()
	if phone {
		workout, err := h.st.GetFinishedPhoneWorkoutByID(ctx, id)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
		if workout == nil {
			middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
			return
		}
		h.servePhoneDetail(w, r, id, workout)
		return
	}
	row, err := h.st.GetStrapActivity(ctx, startedAt, kind)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if row == nil {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	h.serveStrapDetail(w, r, id, *row)
}

func (h *metricsHandler) servePhoneDetail(w http.ResponseWriter, r *http.Request, id string, workout *store.PhoneWorkout) {
	ctx := r.Context()
	if workout.EndedAt == nil {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	startedAt := workout.StartedAt.UTC()
	endedAt := workout.EndedAt.UTC()
	parts, err := parsePhoneDetail(workout)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	samples := append([]store.PhoneWorkoutSample(nil), workout.Samples...)
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].TS.Before(samples[j].TS) })
	var zoneSamples []activitydetail.Sample
	var loadSamples []health.HeartRateSample
	splitSamples := make([]activitydetail.TrackSample, 0, len(samples))
	for _, sample := range samples {
		if sample.HR != nil {
			zoneSamples = append(zoneSamples, activitydetail.Sample{At: sample.TS, BPM: *sample.HR})
			loadSamples = append(loadSamples, health.HeartRateSample{At: sample.TS, BPM: *sample.HR})
		}
		splitSamples = append(splitSamples, activitydetail.TrackSample{
			At: sample.TS, HR: sample.HR, DistanceM: sample.DistanceM,
		})
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	maxHrBpm, _, err := resolveMaxHR(ctx, h.st, profile, h.now())
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	trainingLoad, loadUsual, err := h.activityLoadFigures(ctx, startedAt, loadSamples, profile)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	sportID := workout.SportID
	weekSessions, err := h.activityWeekSessions(ctx, startedAt, &sportID, 0)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration := int(endedAt.Sub(startedAt).Seconds())
	var compare *activitydetail.Compare
	previous, err := h.st.LatestFinishedPhoneWorkoutBefore(ctx, workout.SportID, startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if previous != nil {
		previousLifts, err := parseEventLifts(previous.Events)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
		compare = activitydetail.CompareWorkouts(
			activitydetail.WorkoutCompare{
				ID: id, DayKey: dayKey, DurationSec: duration,
				DistanceM: workout.DistanceM, Sets: parts.lifts,
			},
			activitydetail.WorkoutCompare{
				ID: previous.ID, DayKey: health.DayOf(previous.StartedAt).Format(health.DateLayout),
				DurationSec: int(previous.EndedAt.Sub(previous.StartedAt).Seconds()),
				DistanceM:   previous.DistanceM, AvgHR: previous.AvgHR, Sets: previousLifts,
			})
	}
	splits := activitydetail.Splits(splitSamples, parts.pauses, startedAt, endedAt, maxHrBpm, maxhr.ZoneStartsPct)
	response := activityDetailResponse{
		ID: id, Kind: health.KindWorkout, DayKey: dayKey,
		StartedAt: formatInstant(startedAt), EndedAt: formatInstant(endedAt),
		DurationSec: duration, SportType: 0, SportName: "",
		DistanceM: workout.DistanceM, Steps: workout.Steps, HasDetail: false,
		Source: "recorded", CaloriesEstimated: true,
		Zones:         activitydetail.Zones(zoneSamples, maxHrBpm, maxhr.ZoneStartsPct),
		Splits:        splits,
		Sets:          parts.sets,
		Rounds:        parts.rounds,
		TrainingLoad:  trainingLoad,
		LoadUsual:     loadUsual,
		CompareToLast: compare,
		WeekSessions:  weekSessions,
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *metricsHandler) serveStrapDetail(w http.ResponseWriter, r *http.Request, id string, row health.ActivityRow) {
	ctx := r.Context()
	startedAt := row.StartedAt.UTC()
	endedAt := row.EndedAt.UTC()
	hrSamples, err := h.st.WorkoutHRSamples(ctx, startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if row.Kind != health.KindWorkout {
		hrSamples = nil
	}
	zoneSamples := make([]activitydetail.Sample, 0, len(hrSamples))
	for _, sample := range hrSamples {
		zoneSamples = append(zoneSamples, activitydetail.Sample{At: sample.At, BPM: sample.BPM})
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	maxHrBpm, _, err := resolveMaxHR(ctx, h.st, profile, h.now())
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	trainingLoad, loadUsual, err := h.activityLoadFigures(ctx, startedAt, hrSamples, profile)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	weekSessions, err := h.activityWeekSessions(ctx, startedAt, nil, row.SportType)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration := int(endedAt.Sub(startedAt).Seconds())
	var compare *activitydetail.Compare
	previous, err := h.st.LatestWorkoutBefore(ctx, row.SportType, startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if previous != nil {
		compare = activitydetail.CompareWorkouts(
			activitydetail.WorkoutCompare{
				ID: id, DayKey: dayKey, DurationSec: duration, AvgHR: row.AvgHR,
			},
			activitydetail.WorkoutCompare{
				ID: previous.ID, DayKey: health.DayOf(previous.StartedAt).Format(health.DateLayout),
				DurationSec: int(previous.EndedAt.Sub(previous.StartedAt).Seconds()),
				DistanceM:   previous.DistanceM, AvgHR: previous.AvgHR,
			})
	}
	var recoveryHours, hrDropBpm *int
	if row.Kind == health.KindWorkout {
		figures, err := h.st.WorkoutRecovery(ctx, startedAt)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
		recoveryHours = figures.RecoveryHours
		hrDropBpm = figures.HRDropBpm
	}
	sportName := row.SportName
	if row.Kind == health.KindWorkout {
		sportName = health.SportName(row.SportType)
	}
	source := "auto"
	if row.Kind == health.KindWorkout {
		source = "recorded"
	}
	response := activityDetailResponse{
		ID: id, Kind: row.Kind, DayKey: dayKey,
		StartedAt: formatInstant(startedAt), EndedAt: formatInstant(endedAt),
		DurationSec: duration, SportType: row.SportType, SportName: sportName,
		Calories: row.Calories, AvgHr: row.AvgHR, MaxHr: row.MaxHR, MinHr: row.MinHR,
		Steps: row.Steps, HasDetail: row.HasDetail, Source: source,
		CaloriesEstimated: false,
		Zones:             activitydetail.Zones(zoneSamples, maxHrBpm, maxhr.ZoneStartsPct),
		TrainingLoad:      trainingLoad,
		TrainingEffect:    activityTrainingEffect(row.AerobicTE),
		RecoveryHours:     recoveryHours,
		HrDropBpm:         hrDropBpm,
		LoadUsual:         loadUsual,
		CompareToLast:     compare,
		WeekSessions:      weekSessions,
	}
	writeJSON(w, http.StatusOK, response)
}

func activityTrainingEffect(value *float64) *float64 {
	if value == nil || *value < 0 || *value > 5 {
		return nil
	}
	rounded := roundOne(*value)
	return &rounded
}

func parseActivityID(id string) (phone bool, kind string, startedAt time.Time, ok bool) {
	if len(id) == 20 && id[:4] == "act_" {
		for i := 4; i < len(id); i++ {
			c := id[i]
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false, "", time.Time{}, false
			}
		}
		return true, health.KindWorkout, time.Time{}, true
	}
	if len(id) < 2 || (id[0] != 'w' && id[0] != 'u') {
		return false, "", time.Time{}, false
	}
	seconds, err := strconv.ParseInt(id[1:], 10, 64)
	if err != nil || strconv.FormatInt(seconds, 10) != id[1:] {
		return false, "", time.Time{}, false
	}
	kind = health.KindWorkout
	if id[0] == 'u' {
		kind = health.KindAuto
	}
	return false, kind, time.Unix(seconds, 0).UTC(), true
}

func parsePhoneDetail(workout *store.PhoneWorkout) (phoneDetailParts, error) {
	var out phoneDetailParts
	if len(workout.Plan) > 0 {
		var plan phonePlanPayload
		if err := json.Unmarshal(workout.Plan, &plan); err != nil {
			return out, err
		}
		out.exercise = plan.Exercise
	}
	if len(workout.Events) > 0 {
		if err := json.Unmarshal(workout.Events, &out.events); err != nil {
			return out, err
		}
	}
	for _, event := range out.events {
		if event.Type != "set" {
			continue
		}
		set := activitySetResponse{
			N: event.N, Reps: event.Reps, Kg: event.Kg, Exercise: out.exercise,
		}
		if event.At != nil {
			at := formatInstant(*event.At)
			set.At = &at
		}
		out.sets = append(out.sets, set)
		out.lifts = append(out.lifts, activitydetail.LiftSet{Kg: event.Kg, Reps: event.Reps})
	}
	if len(workout.PeakHRByRound) > 0 {
		var peaks []phonePeakPayload
		if err := json.Unmarshal(workout.PeakHRByRound, &peaks); err != nil {
			return out, err
		}
		for _, peak := range peaks {
			out.rounds = append(out.rounds, activityRoundResponse{Round: peak.Round, Bpm: peak.Bpm})
		}
	}
	if len(workout.Pauses) > 0 {
		if err := json.Unmarshal(workout.Pauses, &out.pauses); err != nil {
			return out, err
		}
	}
	return out, nil
}

func parseEventLifts(raw []byte) ([]activitydetail.LiftSet, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var events []phoneEventPayload
	if err := json.Unmarshal(raw, &events); err != nil {
		return nil, err
	}
	var out []activitydetail.LiftSet
	for _, event := range events {
		if event.Type == "set" {
			out = append(out, activitydetail.LiftSet{Kg: event.Kg, Reps: event.Reps})
		}
	}
	return out, nil
}

func (h *metricsHandler) activityWeekSessions(ctx context.Context, startedAt time.Time,
	phoneSportID *string, sportType int) (int, error) {
	day := health.DayOf(startedAt)
	offset := (int(day.Weekday()) + 6) % 7
	monday := day.AddDate(0, 0, -offset)
	sunday := monday.AddDate(0, 0, 6)
	activities, err := h.st.ListActivities(ctx, formatDay(monday), formatDay(sunday))
	if err != nil {
		return 0, err
	}
	count := 0
	for _, activity := range activities {
		if activity.Row.Kind != health.KindWorkout {
			continue
		}
		if phoneSportID != nil {
			if activity.SportID != nil && *activity.SportID == *phoneSportID {
				count++
			}
			continue
		}
		if activity.SportID == nil && activity.Row.SportType == sportType {
			count++
		}
	}
	return count, nil
}

func (h *metricsHandler) activityLoadFigures(ctx context.Context, startedAt time.Time,
	currentHR []health.HeartRateSample, profile store.Profile) (*float64, *float64, error) {
	params := readiness.DefaultParams()
	fromDay := health.DayOf(startedAt.Add(-30*24*time.Hour)).AddDate(0, 0, -params.BaselineDays)
	toDay := health.DayOf(startedAt)
	days, err := h.st.ListDays(ctx, formatDay(fromDay), formatDay(toDay))
	if err != nil {
		return nil, nil, err
	}
	resting := make(map[int]float64, len(days))
	for _, day := range days {
		if day.RestingHr == nil {
			continue
		}
		parsed, err := health.ParseDay(day.DayKey)
		if err != nil {
			continue
		}
		resting[readiness.DateKey(parsed)] = *day.RestingHr
	}
	sex := ""
	if profile.Sex != nil {
		sex = *profile.Sex
	}
	loadOf := func(workoutStart time.Time, samples []health.HeartRateSample) *float64 {
		day := health.DayOf(workoutStart)
		var currentResting *float64
		if value, ok := resting[readiness.DateKey(day)]; ok {
			currentResting = new(value)
		}
		return rollup.Load(day, samples, profile.BirthDate, sex, resting, currentResting, params)
	}
	var trainingLoad *float64
	if raw := loadOf(startedAt, currentHR); raw != nil {
		rounded := roundOne(*raw)
		trainingLoad = &rounded
	}
	windowStart := startedAt.Add(-30 * 24 * time.Hour)
	strapInputs, err := h.st.StrapWorkoutLoadInputs(ctx, windowStart, startedAt)
	if err != nil {
		return nil, nil, err
	}
	phoneInputs, err := h.st.PhoneWorkoutLoadInputs(ctx, windowStart, startedAt)
	if err != nil {
		return nil, nil, err
	}
	loaded := make([]activitydetail.LoadWorkout, 0, len(strapInputs)+len(phoneInputs))
	for _, input := range strapInputs {
		loaded = append(loaded, activitydetail.LoadWorkout{
			StartedAt: input.StartedAt, Load: loadOf(input.StartedAt, input.Samples),
		})
	}
	for _, input := range phoneInputs {
		loaded = append(loaded, activitydetail.LoadWorkout{
			StartedAt: input.StartedAt, Load: loadOf(input.StartedAt, input.Samples),
		})
	}
	usual := activitydetail.LoadUsual(startedAt, loaded)
	var loadUsual *float64
	if usual != nil {
		rounded := roundOne(*usual)
		loadUsual = &rounded
	}
	return trainingLoad, loadUsual, nil
}
