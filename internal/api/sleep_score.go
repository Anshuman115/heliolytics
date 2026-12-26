package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/readiness"
)

const (
	sleepScoreOnTrackPct          = 90
	sleepScoreHoldingBackPct      = 75
	sleepScoreAwakeHelpingMaxMin  = 20
	sleepScoreAwakeOnTrackMaxMin  = 30
	sleepScoreAwakeHoldBackMaxMin = 45
)

const (
	sleepRatingHelping            = "helping"
	sleepRatingOnTrack            = "onTrack"
	sleepRatingHoldingBackALittle = "holdingBackALittle"
	sleepRatingHoldingBack        = "holdingBack"
)

type sleepScoreAwakeThresholds struct {
	HelpingMaxMin     int `json:"helpingMaxMin"`
	OnTrackMaxMin     int `json:"onTrackMaxMin"`
	HoldingBackMaxMin int `json:"holdingBackMaxMin"`
}

type sleepScoreThresholds struct {
	OnTrackPct     int                       `json:"onTrackPct"`
	HoldingBackPct int                       `json:"holdingBackPct"`
	Awake          sleepScoreAwakeThresholds `json:"awake"`
}

type sleepScoreFactor struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Value  *int    `json:"value"`
	Unit   string  `json:"unit"`
	Need   *int    `json:"need,omitempty"`
	Rating *string `json:"rating"`
}

type sleepScoreResponse struct {
	DayKey     string               `json:"dayKey"`
	Score      *int                 `json:"score"`
	Band       *string              `json:"band"`
	Factors    []sleepScoreFactor   `json:"factors"`
	Thresholds sleepScoreThresholds `json:"thresholds"`
}

var sleepScoreThresholdValues = sleepScoreThresholds{
	OnTrackPct:     sleepScoreOnTrackPct,
	HoldingBackPct: sleepScoreHoldingBackPct,
	Awake: sleepScoreAwakeThresholds{
		HelpingMaxMin:     sleepScoreAwakeHelpingMaxMin,
		OnTrackMaxMin:     sleepScoreAwakeOnTrackMaxMin,
		HoldingBackMaxMin: sleepScoreAwakeHoldBackMaxMin,
	},
}

func (h *metricsHandler) sleepScore(w http.ResponseWriter, r *http.Request) {
	day, failure := parseDay(pathParam(r, "date"))
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	out, err := h.sleepScoreDay(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "/api/sleep/{date}/score", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *metricsHandler) sleepScoreDay(ctx context.Context, day time.Time) (sleepScoreResponse, error) {
	row, err := h.mainSleepRow(ctx, day)
	if err != nil {
		return sleepScoreResponse{}, err
	}
	need, err := h.sleepNeed(ctx)
	if err != nil {
		return sleepScoreResponse{}, err
	}
	return sleepScoreOf(formatDay(day), row, need), nil
}

func (h *metricsHandler) mainSleepRow(ctx context.Context, day time.Time) (*health.SleepRow, error) {
	rows, err := h.st.ListSleep(ctx, formatDay(day), formatDay(day))
	if err != nil {
		return nil, err
	}
	main := mainSleepMetric(rows)
	if main == nil {
		return nil, nil
	}
	return &main.Row, nil
}

func (h *metricsHandler) sleepNeed(ctx context.Context) (*int, error) {
	goals, err := h.st.GetGoals(ctx)
	if err != nil {
		return nil, err
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return nil, err
	}
	target, _ := sleepTarget(goals, profile, health.DayOf(h.now()))
	return target, nil
}

// sleepBand names the display band of the strap's sleep score.
func sleepBand(score int) string {
	switch {
	case score >= 67:
		return readiness.BandGood
	case score >= 34:
		return readiness.BandFair
	}
	return readiness.BandLow
}

func sleepScoreOf(dayKey string, row *health.SleepRow, need *int) sleepScoreResponse {
	out := sleepScoreResponse{
		DayKey:     dayKey,
		Factors:    make([]sleepScoreFactor, 0, 2),
		Thresholds: sleepScoreThresholdValues,
	}
	var asleepValue, awakeValue *int
	if row != nil {
		value := row.TotalMins
		asleepValue = &value
		awakeValue = awakeAfterOnset(row.Stages)
		if row.Score != nil {
			score := *row.Score
			out.Score = &score
			band := sleepBand(score)
			out.Band = &band
		}
	}
	asleep := sleepScoreFactor{
		Key:   "asleep",
		Label: "Time asleep",
		Value: asleepValue,
		Unit:  "min",
		Need:  need,
	}
	if asleepValue != nil {
		asleep.Rating = rateAsleep(*asleepValue, need)
	}
	awake := sleepScoreFactor{
		Key:   "awakeAfterOnset",
		Label: "Staying asleep",
		Value: awakeValue,
		Unit:  "min",
	}
	if awakeValue != nil {
		awake.Rating = rateAwake(*awakeValue)
	}
	out.Factors = append(out.Factors, asleep, awake)
	return out
}

func rateAsleep(value int, need *int) *string {
	if need == nil || *need <= 0 {
		return nil
	}
	switch {
	case value*100 >= *need*sleepScoreOnTrackPct:
		return new(sleepRatingOnTrack)
	case value*100 >= *need*sleepScoreHoldingBackPct:
		return new(sleepRatingHoldingBackALittle)
	default:
		return new(sleepRatingHoldingBack)
	}
}

func rateAwake(value int) *string {
	switch {
	case value < sleepScoreAwakeHelpingMaxMin:
		return new(sleepRatingHelping)
	case value <= sleepScoreAwakeOnTrackMaxMin:
		return new(sleepRatingOnTrack)
	case value <= sleepScoreAwakeHoldBackMaxMin:
		return new(sleepRatingHoldingBackALittle)
	default:
		return new(sleepRatingHoldingBack)
	}
}

func awakeAfterOnset(stages []health.SleepStagePoint) *int {
	onset := -1
	for i, stage := range stages {
		if isAsleepStage(stage.Type) {
			onset = i
			break
		}
	}
	if onset < 0 {
		return nil
	}
	var total time.Duration
	for _, stage := range stages[onset:] {
		if stage.Type == stageAwake {
			total += stage.End.Sub(stage.Start)
		}
	}
	mins := int(total / time.Minute)
	return &mins
}

// wakesOf returns the awake stages of a night.
func wakesOf(stages []health.SleepStagePoint) []health.SleepStagePoint {
	var out []health.SleepStagePoint
	for _, stage := range stages {
		if stage.Type == stageAwake {
			out = append(out, stage)
		}
	}
	return out
}

func isAsleepStage(stageType int) bool {
	return stageType == 4 || stageType == 5 || stageType == 8
}
