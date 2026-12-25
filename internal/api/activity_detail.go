package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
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
	OriginalStart       string                  `json:"originalStart"`
	OriginalEnd         string                  `json:"originalEnd"`
	DurationSec         int                     `json:"durationSec"`
	SportType           int                     `json:"sportType"`
	SportName           string                  `json:"sportName"`
	SportID             *string                 `json:"sportId"`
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
	pauses   []health.Pause
}

func (h *metricsHandler) activityDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	served, err := h.st.GetServedActivity(ctx, pathParam(r, "id"))
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if served == nil {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	switch served.Origin {
	case store.ActivityOriginPhone:
		workout, err := h.st.GetFinishedPhoneWorkoutByID(ctx, served.ID)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
		if workout == nil {
			middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
			return
		}
		h.servePhoneDetail(w, r, *served, workout)
	case store.ActivityOriginManual:
		h.serveManualDetail(w, r, *served)
	default:
		h.serveStrapDetail(w, r, *served)
	}
}

func inActivityWindow(at, start, end time.Time) bool {
	return !at.Before(start) && !at.After(end)
}

func (h *metricsHandler) servePhoneDetail(w http.ResponseWriter, r *http.Request,
	served store.ServedActivity, workout *store.PhoneWorkout) {
	ctx := r.Context()
	if workout.EndedAt == nil {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	startedAt := served.Row.StartedAt.UTC()
	endedAt := served.Row.EndedAt.UTC()
	parts, err := parsePhoneDetail(workout)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	zoneSamples, loadSamples, splitSamples, err := h.phoneSamples(ctx, served, workout)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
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
	loads, err := h.newActivityLoads(ctx, profile, startedAt.Add(-30*24*time.Hour), startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	trainingLoad, loadUsual := loads.figures(served.ID, startedAt, loadSamples)
	sportID := workout.SportID
	weekSessions, err := h.activityWeekSessions(ctx, startedAt, &sportID, 0)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration, err := served.DurationSec()
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	var compare *activitydetail.Compare
	previous, err := h.st.LatestSportWorkoutBefore(ctx, workout.SportID, startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if previous != nil {
		_, previousLifts, err := parsePhoneEvents(previous.Events)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
		compare = activitydetail.CompareWorkouts(
			activitydetail.WorkoutCompare{
				ID: served.ID, DayKey: dayKey, DurationSec: duration,
				DistanceM: workout.DistanceM, AvgHR: served.Row.AvgHR, Sets: parts.lifts,
			},
			activitydetail.WorkoutCompare{
				ID: previous.ID, DayKey: health.DayOf(previous.StartedAt).Format(health.DateLayout),
				DurationSec: previous.DurationSec,
				DistanceM:   previous.DistanceM, AvgHR: previous.AvgHR, Sets: previousLifts,
			})
	}
	splits := activitydetail.Splits(splitSamples, parts.pauses, startedAt, endedAt, maxHrBpm, zoneStarts(profile))
	figures, err := h.st.WorkoutRecovery(ctx, served)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	steps, err := h.st.WorkoutSteps(ctx, served)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if total, ok := steps[served.ID]; ok {
		served.Row.Steps = &total
	}
	calories, estimated := served.Row.Calories, false
	if calories == nil {
		calories, estimated = phoneWorkoutKcal(profile, zoneSamples, parts.pauses, startedAt, endedAt), true
	}
	response := activityDetailResponse{
		ID: served.ID, Kind: health.KindWorkout, DayKey: dayKey,
		StartedAt: formatInstant(startedAt), EndedAt: formatInstant(endedAt),
		OriginalStart: formatInstant(served.OriginalStart), OriginalEnd: formatInstant(served.OriginalEnd),
		DurationSec: duration, SportType: 0, SportName: "", SportID: served.SportID,
		AvgHr: served.Row.AvgHR, MaxHr: served.Row.MaxHR, MinHr: served.Row.MinHR,
		DistanceM: workout.DistanceM, Steps: served.Row.Steps, HasDetail: served.Row.HasDetail,
		Source: "recorded", CaloriesEstimated: estimated,
		TrainingEffect: activityTrainingEffect(served.Row.AerobicTE),
		RecoveryHours:  figures.RecoveryHours, HrDropBpm: figures.HRDropBpm,
		Calories:      calories,
		Zones:         activitydetail.Zones(zoneSamples, maxHrBpm, zoneStarts(profile)),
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

// phoneSamples returns the phone's heart rate and track inside the served
// bounds. A workout without phone heart rate uses the strap's.
func (h *metricsHandler) phoneSamples(ctx context.Context, served store.ServedActivity, workout *store.PhoneWorkout) (
	[]activitydetail.Sample, []health.HeartRateSample, []activitydetail.TrackSample, error) {
	startedAt, endedAt := served.Row.StartedAt.UTC(), served.Row.EndedAt.UTC()
	samples := append([]store.PhoneWorkoutSample(nil), workout.Samples...)
	sort.SliceStable(samples, func(i, j int) bool { return samples[i].TS.Before(samples[j].TS) })
	zoneSamples := make([]activitydetail.Sample, 0, len(samples))
	loadSamples := make([]health.HeartRateSample, 0, len(samples))
	splitSamples := make([]activitydetail.TrackSample, 0, len(samples))
	for _, sample := range samples {
		if !inActivityWindow(sample.TS, startedAt, endedAt) {
			continue
		}
		if sample.HR != nil {
			zoneSamples = append(zoneSamples, activitydetail.Sample{At: sample.TS, BPM: *sample.HR})
			loadSamples = append(loadSamples, health.HeartRateSample{At: sample.TS, BPM: *sample.HR})
		}
		splitSamples = append(splitSamples, activitydetail.TrackSample{
			At: sample.TS, HR: sample.HR, DistanceM: sample.DistanceM,
		})
	}
	if strapStart, ok := served.StrapWorkoutStart(); ok && len(loadSamples) == 0 {
		var err error
		zoneSamples, loadSamples, err = h.strapHeartRate(ctx, strapStart, startedAt, endedAt)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	return zoneSamples, loadSamples, splitSamples, nil
}

// strapHeartRate returns the strap's workout samples inside the served bounds.
func (h *metricsHandler) strapHeartRate(ctx context.Context, strapStart, startedAt, endedAt time.Time) (
	[]activitydetail.Sample, []health.HeartRateSample, error) {
	samples, err := h.st.WorkoutHRSamples(ctx, strapStart)
	if err != nil {
		return nil, nil, err
	}
	zoneSamples := make([]activitydetail.Sample, 0, len(samples))
	loadSamples := make([]health.HeartRateSample, 0, len(samples))
	for _, sample := range samples {
		if !inActivityWindow(sample.At, startedAt, endedAt) {
			continue
		}
		zoneSamples = append(zoneSamples, activitydetail.Sample{At: sample.At, BPM: sample.BPM})
		loadSamples = append(loadSamples, sample)
	}
	return zoneSamples, loadSamples, nil
}

func (h *metricsHandler) serveStrapDetail(w http.ResponseWriter, r *http.Request, served store.ServedActivity) {
	ctx := r.Context()
	row := served.Row
	startedAt := row.StartedAt.UTC()
	endedAt := row.EndedAt.UTC()
	var zoneSamples []activitydetail.Sample
	var loadSamples []health.HeartRateSample
	var err error
	if strapStart, ok := served.StrapWorkoutStart(); ok {
		zoneSamples, loadSamples, err = h.strapHeartRate(ctx, strapStart, startedAt, endedAt)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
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
	loads, err := h.newActivityLoads(ctx, profile, startedAt.Add(-30*24*time.Hour), startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	trainingLoad, loadUsual := loads.figures(served.ID, startedAt, loadSamples)
	weekSessions, err := h.activityWeekSessions(ctx, startedAt, nil, row.SportType)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration, err := served.DurationSec()
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	var compare *activitydetail.Compare
	previous, err := h.st.LatestWorkoutBefore(ctx, row.SportType, startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if previous != nil {
		compare = activitydetail.CompareWorkouts(
			activitydetail.WorkoutCompare{
				ID: served.ID, DayKey: dayKey, DurationSec: duration, AvgHR: row.AvgHR,
			},
			activitydetail.WorkoutCompare{
				ID: previous.ID, DayKey: health.DayOf(previous.StartedAt).Format(health.DateLayout),
				DurationSec: previous.DurationSec,
				DistanceM:   previous.DistanceM, AvgHR: previous.AvgHR,
			})
	}
	figures, err := h.st.WorkoutRecovery(ctx, served)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	steps, err := h.st.WorkoutSteps(ctx, served)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if total, ok := steps[served.ID]; ok {
		row.Steps = &total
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
		ID: served.ID, Kind: row.Kind, DayKey: dayKey,
		StartedAt: formatInstant(startedAt), EndedAt: formatInstant(endedAt),
		OriginalStart: formatInstant(served.OriginalStart), OriginalEnd: formatInstant(served.OriginalEnd),
		DurationSec: duration, SportType: row.SportType, SportName: sportName,
		Calories: row.Calories, AvgHr: row.AvgHR, MaxHr: row.MaxHR, MinHr: row.MinHR,
		Steps: row.Steps, HasDetail: row.HasDetail, Source: source,
		CaloriesEstimated: false,
		Zones:             activitydetail.Zones(zoneSamples, maxHrBpm, zoneStarts(profile)),
		TrainingLoad:      trainingLoad,
		TrainingEffect:    activityTrainingEffect(row.AerobicTE),
		RecoveryHours:     figures.RecoveryHours,
		HrDropBpm:         figures.HRDropBpm,
		LoadUsual:         loadUsual,
		CompareToLast:     compare,
		WeekSessions:      weekSessions,
	}
	writeJSON(w, http.StatusOK, response)
}

func (h *metricsHandler) serveManualDetail(w http.ResponseWriter, r *http.Request, served store.ServedActivity) {
	ctx := r.Context()
	startedAt := served.Row.StartedAt.UTC()
	endedAt := served.Row.EndedAt.UTC()
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration := int(endedAt.Sub(startedAt).Seconds())
	heartRate, err := h.st.ManualHeartRate(ctx, served)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	samples := heartRate[served.ID]
	zoneSamples := make([]activitydetail.Sample, 0, len(samples))
	for _, sample := range samples {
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
	loads, err := h.newActivityLoads(ctx, profile, startedAt.Add(-30*24*time.Hour), startedAt)
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	trainingLoad, loadUsual := loads.figures(served.ID, startedAt, samples)
	weekSessions := 0
	var compare *activitydetail.Compare
	if served.SportID != nil {
		weekSessions, err = h.activityWeekSessions(ctx, startedAt, served.SportID, 0)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
		previous, err := h.st.LatestSportWorkoutBefore(ctx, *served.SportID, startedAt)
		if err != nil {
			writeStoreFailure(w, "activity_detail", err, "")
			return
		}
		if previous != nil {
			_, previousLifts, err := parsePhoneEvents(previous.Events)
			if err != nil {
				writeStoreFailure(w, "activity_detail", err, "")
				return
			}
			compare = activitydetail.CompareWorkouts(
				activitydetail.WorkoutCompare{ID: served.ID, DayKey: dayKey, DurationSec: duration, AvgHR: served.Row.AvgHR},
				activitydetail.WorkoutCompare{
					ID: previous.ID, DayKey: health.DayOf(previous.StartedAt).Format(health.DateLayout),
					DurationSec: previous.DurationSec,
					DistanceM:   previous.DistanceM, AvgHR: previous.AvgHR, Sets: previousLifts,
				})
		}
	}
	response := activityDetailResponse{
		ID: served.ID, Kind: health.KindWorkout, DayKey: dayKey,
		StartedAt: formatInstant(startedAt), EndedAt: formatInstant(endedAt),
		OriginalStart: formatInstant(served.OriginalStart), OriginalEnd: formatInstant(served.OriginalEnd),
		DurationSec: duration, SportType: 0, SportName: "", SportID: served.SportID,
		AvgHr: served.Row.AvgHR, MaxHr: served.Row.MaxHR, MinHr: served.Row.MinHR,
		HasDetail: served.Row.HasDetail, Source: "recorded", CaloriesEstimated: false,
		Zones:         activitydetail.MinuteZones(zoneSamples, maxHrBpm, zoneStarts(profile)),
		TrainingLoad:  trainingLoad,
		LoadUsual:     loadUsual,
		CompareToLast: compare, WeekSessions: weekSessions,
	}
	writeJSON(w, http.StatusOK, response)
}

// phoneWorkoutKcal is null without weight, birth date, sex or HR samples.
func phoneWorkoutKcal(profile store.Profile, samples []activitydetail.Sample,
	pauses []health.Pause, startedAt, endedAt time.Time) *int {
	if profile.WeightKg == nil || profile.BirthDate == nil || profile.Sex == nil {
		return nil
	}
	return activitydetail.Kcal(samples, pauses, endedAt, *profile.WeightKg,
		health.CompletedAge(startedAt, *profile.BirthDate), *profile.Sex)
}

func activityTrainingEffect(value *float64) *float64 {
	if value == nil || *value < 0 || *value > 5 {
		return nil
	}
	rounded := roundOne(*value)
	return &rounded
}

func parsePhoneEvents(raw []byte) ([]phoneEventPayload, []activitydetail.LiftSet, error) {
	if len(raw) == 0 {
		return nil, nil, nil
	}
	var events []phoneEventPayload
	if err := json.Unmarshal(raw, &events); err != nil {
		return nil, nil, err
	}
	var lifts []activitydetail.LiftSet
	for _, event := range events {
		if event.Type == "set" {
			lifts = append(lifts, activitydetail.LiftSet{Kg: event.Kg, Reps: event.Reps})
		}
	}
	return events, lifts, nil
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
	events, lifts, err := parsePhoneEvents(workout.Events)
	if err != nil {
		return out, err
	}
	out.events = events
	out.lifts = lifts
	for _, event := range events {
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
