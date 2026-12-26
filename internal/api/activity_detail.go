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

type activityDetailResponse struct {
	ID                string                  `json:"id"`
	Kind              string                  `json:"kind"`
	DayKey            string                  `json:"dayKey"`
	StartedAt         string                  `json:"startedAt"`
	EndedAt           string                  `json:"endedAt"`
	OriginalStart     string                  `json:"originalStart"`
	OriginalEnd       string                  `json:"originalEnd"`
	DurationSec       int                     `json:"durationSec"`
	SportType         int                     `json:"sportType"`
	SportName         string                  `json:"sportName"`
	SportID           *string                 `json:"sportId"`
	DistanceM         *int                    `json:"distanceM"`
	Calories          *int                    `json:"calories"`
	AvgHr             *int                    `json:"avgHr"`
	MaxHr             *int                    `json:"maxHr"`
	MinHr             *int                    `json:"minHr"`
	Steps             *int                    `json:"steps"`
	HasDetail         bool                    `json:"hasDetail"`
	Source            string                  `json:"source"`
	CaloriesEstimated bool                    `json:"caloriesEstimated"`
	Zones             []activitydetail.Zone   `json:"zones"`
	Splits            []activitydetail.Split  `json:"splits"`
	TrainingLoad      *float64                `json:"trainingLoad"`
	TrainingEffect    *float64                `json:"trainingEffect"`
	RecoveryHours     *int                    `json:"recoveryHours"`
	HrDropBpm         *int                    `json:"hrDropBpm"`
	LoadUsual         *float64                `json:"loadUsual"`
	CompareToLast     *activitydetail.Compare `json:"compareToLast"`
}

func (h *metricsHandler) activityDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := h.activityDetailOf(r.Context(), pathParam(r, "id"))
	if err != nil {
		writeStoreFailure(w, "activity_detail", err, "")
		return
	}
	if detail == nil {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// activityDetailOf returns nil when no activity is served under id.
func (h *metricsHandler) activityDetailOf(ctx context.Context, id string) (*activityDetailResponse, error) {
	served, err := h.st.GetServedActivity(ctx, id)
	if err != nil || served == nil {
		return nil, err
	}
	switch served.Origin {
	case store.ActivityOriginPhone:
		workout, err := h.st.GetFinishedPhoneWorkoutByID(ctx, served.ID)
		if err != nil || workout == nil {
			return nil, err
		}
		return h.phoneDetail(ctx, *served, workout)
	case store.ActivityOriginManual:
		return h.manualDetail(ctx, *served)
	default:
		return h.strapDetail(ctx, *served)
	}
}

func inActivityWindow(at, start, end time.Time) bool {
	return !at.Before(start) && !at.After(end)
}

func (h *metricsHandler) phoneDetail(ctx context.Context, served store.ServedActivity,
	workout *store.PhoneWorkout) (*activityDetailResponse, error) {
	if workout.EndedAt == nil {
		return nil, nil
	}
	startedAt := served.Row.StartedAt.UTC()
	endedAt := served.Row.EndedAt.UTC()
	pauses, err := decodePauses(workout.Pauses)
	if err != nil {
		return nil, err
	}
	zoneSamples, loadSamples, splitSamples, err := h.phoneSamples(ctx, served, workout)
	if err != nil {
		return nil, err
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return nil, err
	}
	maxHrBpm, _, err := resolveMaxHR(ctx, h.st, profile, h.now())
	if err != nil {
		return nil, err
	}
	loads, err := h.newActivityLoads(ctx, profile, startedAt.Add(-30*24*time.Hour), startedAt)
	if err != nil {
		return nil, err
	}
	trainingLoad, loadUsual := loads.figures(served.ID, startedAt, loadSamples)
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration, err := served.DurationSec()
	if err != nil {
		return nil, err
	}
	var compare *activitydetail.Compare
	previous, err := h.st.LatestSportWorkoutBefore(ctx, workout.SportID, startedAt)
	if err != nil {
		return nil, err
	}
	if previous != nil {
		compare = activitydetail.CompareWorkouts(
			activitydetail.WorkoutCompare{
				ID: served.ID, DayKey: dayKey, DurationSec: duration,
				DistanceM: workout.DistanceM, AvgHR: served.Row.AvgHR,
			},
			activitydetail.WorkoutCompare{
				ID: previous.ID, DayKey: health.DayOf(previous.StartedAt).Format(health.DateLayout),
				DurationSec: previous.DurationSec,
				DistanceM:   previous.DistanceM, AvgHR: previous.AvgHR,
			})
	}
	splits := activitydetail.Splits(splitSamples, pauses, startedAt, endedAt, maxHrBpm, zoneStarts(profile))
	figures, err := h.st.WorkoutRecovery(ctx, served)
	if err != nil {
		return nil, err
	}
	steps, err := h.st.WorkoutSteps(ctx, served)
	if err != nil {
		return nil, err
	}
	if total, ok := steps[served.ID]; ok {
		served.Row.Steps = &total
	}
	calories, estimated := served.Row.Calories, false
	if calories == nil {
		calories, estimated = phoneWorkoutKcal(profile, zoneSamples, pauses, startedAt, endedAt), true
	}
	return &activityDetailResponse{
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
		TrainingLoad:  trainingLoad,
		LoadUsual:     loadUsual,
		CompareToLast: compare,
	}, nil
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

func (h *metricsHandler) strapDetail(ctx context.Context, served store.ServedActivity) (*activityDetailResponse, error) {
	row := served.Row
	startedAt := row.StartedAt.UTC()
	endedAt := row.EndedAt.UTC()
	var zoneSamples []activitydetail.Sample
	var loadSamples []health.HeartRateSample
	var err error
	if strapStart, ok := served.StrapWorkoutStart(); ok {
		zoneSamples, loadSamples, err = h.strapHeartRate(ctx, strapStart, startedAt, endedAt)
		if err != nil {
			return nil, err
		}
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return nil, err
	}
	maxHrBpm, _, err := resolveMaxHR(ctx, h.st, profile, h.now())
	if err != nil {
		return nil, err
	}
	loads, err := h.newActivityLoads(ctx, profile, startedAt.Add(-30*24*time.Hour), startedAt)
	if err != nil {
		return nil, err
	}
	trainingLoad, loadUsual := loads.figures(served.ID, startedAt, loadSamples)
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration, err := served.DurationSec()
	if err != nil {
		return nil, err
	}
	var compare *activitydetail.Compare
	previous, err := h.st.LatestWorkoutBefore(ctx, row.SportType, startedAt)
	if err != nil {
		return nil, err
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
		return nil, err
	}
	steps, err := h.st.WorkoutSteps(ctx, served)
	if err != nil {
		return nil, err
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
	return &activityDetailResponse{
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
	}, nil
}

func (h *metricsHandler) manualDetail(ctx context.Context, served store.ServedActivity) (*activityDetailResponse, error) {
	startedAt := served.Row.StartedAt.UTC()
	endedAt := served.Row.EndedAt.UTC()
	dayKey := health.DayOf(startedAt).Format(health.DateLayout)
	duration := int(endedAt.Sub(startedAt).Seconds())
	heartRate, err := h.st.ManualHeartRate(ctx, served)
	if err != nil {
		return nil, err
	}
	samples := heartRate[served.ID]
	zoneSamples := make([]activitydetail.Sample, 0, len(samples))
	for _, sample := range samples {
		zoneSamples = append(zoneSamples, activitydetail.Sample{At: sample.At, BPM: sample.BPM})
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return nil, err
	}
	maxHrBpm, _, err := resolveMaxHR(ctx, h.st, profile, h.now())
	if err != nil {
		return nil, err
	}
	loads, err := h.newActivityLoads(ctx, profile, startedAt.Add(-30*24*time.Hour), startedAt)
	if err != nil {
		return nil, err
	}
	trainingLoad, loadUsual := loads.figures(served.ID, startedAt, samples)
	var compare *activitydetail.Compare
	if served.SportID != nil {
		previous, err := h.st.LatestSportWorkoutBefore(ctx, *served.SportID, startedAt)
		if err != nil {
			return nil, err
		}
		if previous != nil {
			compare = activitydetail.CompareWorkouts(
				activitydetail.WorkoutCompare{ID: served.ID, DayKey: dayKey, DurationSec: duration, AvgHR: served.Row.AvgHR},
				activitydetail.WorkoutCompare{
					ID: previous.ID, DayKey: health.DayOf(previous.StartedAt).Format(health.DateLayout),
					DurationSec: previous.DurationSec,
					DistanceM:   previous.DistanceM, AvgHR: previous.AvgHR,
				})
		}
	}
	return &activityDetailResponse{
		ID: served.ID, Kind: health.KindWorkout, DayKey: dayKey,
		StartedAt: formatInstant(startedAt), EndedAt: formatInstant(endedAt),
		OriginalStart: formatInstant(served.OriginalStart), OriginalEnd: formatInstant(served.OriginalEnd),
		DurationSec: duration, SportType: 0, SportName: "", SportID: served.SportID,
		AvgHr: served.Row.AvgHR, MaxHr: served.Row.MaxHR, MinHr: served.Row.MinHR,
		HasDetail: served.Row.HasDetail, Source: "recorded", CaloriesEstimated: false,
		Zones:         activitydetail.MinuteZones(zoneSamples, maxHrBpm, zoneStarts(profile)),
		TrainingLoad:  trainingLoad,
		LoadUsual:     loadUsual,
		CompareToLast: compare,
	}, nil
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

func decodePauses(raw []byte) ([]health.Pause, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var pauses []health.Pause
	err := json.Unmarshal(raw, &pauses)
	return pauses, err
}
