package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/onfeet"
)

type onYourFeetOffWrist struct {
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt"`
}

type onYourFeetTotals struct {
	WalkMin             int     `json:"walkMin"`
	StandMin            int     `json:"standMin"`
	RunMin              int     `json:"runMin"`
	SitMin              int     `json:"sitMin"`
	OnFeetMin           int     `json:"onFeetMin"`
	LongestSitMin       int     `json:"longestSitMin"`
	LongestSitStartedAt *string `json:"longestSitStartedAt"`
	LongSit             bool    `json:"longSit"`
}

type onYourFeetCoverage struct {
	RecordedMin int `json:"recordedMin"`
	OffWristMin int `json:"offWristMin"`
}

type onYourFeetResponse struct {
	DayKey   string               `json:"dayKey"`
	Totals   *onYourFeetTotals    `json:"totals"`
	Coverage onYourFeetCoverage   `json:"coverage"`
	OffWrist []onYourFeetOffWrist `json:"offWrist"`
	Hourly   []onfeet.Hour        `json:"hourly"`
}

func (h *metricsHandler) onYourFeet(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	out, err := h.onYourFeetDay(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "on-your-feet", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *metricsHandler) onYourFeetDay(ctx context.Context, day time.Time) (onYourFeetResponse, error) {
	minutes, err := h.st.ListPostureMinutes(ctx, day)
	if err != nil {
		return onYourFeetResponse{}, err
	}
	wear, err := h.st.ListWearMinutes(ctx, day, day.AddDate(0, 0, 1))
	if err != nil {
		return onYourFeetResponse{}, err
	}
	computed := onfeet.Compute(day, minutes, wear)
	response := onYourFeetResponse{
		DayKey: computed.DayKey,
		Coverage: onYourFeetCoverage{
			RecordedMin: computed.Coverage.RecordedMin,
			OffWristMin: computed.Coverage.OffWristMin,
		},
		OffWrist: make([]onYourFeetOffWrist, 0, len(computed.OffWrist)),
		Hourly:   computed.Hourly,
	}
	for _, span := range computed.OffWrist {
		response.OffWrist = append(response.OffWrist, onYourFeetOffWrist{
			StartedAt: formatInstant(span.StartedAt),
			EndedAt:   formatInstant(span.EndedAt),
		})
	}
	if computed.Totals != nil {
		response.Totals = &onYourFeetTotals{
			WalkMin:             computed.Totals.WalkMin,
			StandMin:            computed.Totals.StandMin,
			RunMin:              computed.Totals.RunMin,
			SitMin:              computed.Totals.SitMin,
			OnFeetMin:           computed.Totals.OnFeetMin,
			LongestSitMin:       computed.Totals.LongestSitMin,
			LongestSitStartedAt: formatOptional(computed.Totals.LongestSitStartedAt),
			LongSit:             computed.Totals.LongSit,
		}
	}
	return response, nil
}
