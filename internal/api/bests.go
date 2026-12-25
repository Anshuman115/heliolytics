package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type bestResponse struct {
	Kind       string  `json:"kind"`
	Value      float64 `json:"value"`
	Unit       string  `json:"unit"`
	DayKey     string  `json:"dayKey"`
	ActivityID *string `json:"activityId"`
}

type bestsResponse struct {
	Bests []bestResponse `json:"bests"`
}

func (h *metricsHandler) bests(w http.ResponseWriter, r *http.Request) {
	bests, err := h.personalBests(r.Context())
	if err != nil {
		writeStoreFailure(w, "bests", err, "")
		return
	}
	writeJSON(w, http.StatusOK, bestsResponse{Bests: bests})
}

func (h *metricsHandler) personalBests(ctx context.Context) ([]bestResponse, error) {
	served, err := h.st.ListServedActivities(ctx, time.Unix(0, 0).UTC(), h.now().AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	out := make([]bestResponse, 0, 5)
	runBests, err := h.runBests(ctx, served)
	if err != nil {
		return nil, err
	}
	out = append(out, runBests...)
	day, steps, found, err := h.st.MostSteps(ctx)
	if err != nil {
		return nil, err
	}
	if found {
		out = append(out, bestResponse{Kind: "mostSteps", Value: float64(steps), Unit: "steps", DayKey: day})
	}
	return out, nil
}

func servedBest(kind string, value float64, unit string, a store.ServedActivity) *bestResponse {
	return &bestResponse{Kind: kind, Value: value, Unit: unit,
		DayKey: formatDay(health.DayOf(a.Row.StartedAt)), ActivityID: &a.ID}
}

// runBests expects served oldest first, so the earlier run keeps a tie.
func (h *metricsHandler) runBests(ctx context.Context, served []store.ServedActivity) ([]bestResponse, error) {
	var runs []store.ServedActivity
	var ids []string
	for _, a := range served {
		if a.Origin == store.ActivityOriginPhone && a.SportID != nil &&
			(*a.SportID == "run" || *a.SportID == "trail_run") {
			runs = append(runs, a)
			ids = append(ids, a.ID)
		}
	}
	if len(runs) == 0 {
		return nil, nil
	}
	samples, err := h.st.PhoneDistanceSamples(ctx, ids)
	if err != nil {
		return nil, err
	}
	kinds := [...]string{"fastest1k", "fastest5k", "fastest10k"}
	var longest *store.ServedActivity
	var fastest [len(kinds)]time.Duration
	var fastestRun [len(kinds)]store.ServedActivity
	for i, run := range runs {
		if run.DistanceM != nil && *run.DistanceM > 0 && (longest == nil || *run.DistanceM > *longest.DistanceM) {
			longest = &runs[i]
		}
		var pauses []health.Pause
		if len(run.Pauses) > 0 {
			if err := json.Unmarshal(run.Pauses, &pauses); err != nil {
				return nil, err
			}
		}
		times := activitydetail.FastestStretches(samples[run.ID], pauses,
			run.Row.StartedAt, run.Row.EndedAt, 1000, 5000, 10000)
		for k, took := range times {
			if took > 0 && (fastest[k] == 0 || took < fastest[k]) {
				fastest[k], fastestRun[k] = took, run
			}
		}
	}
	var out []bestResponse
	if longest != nil {
		out = append(out, *servedBest("longestRun", float64(*longest.DistanceM), "m", *longest))
	}
	for k, took := range fastest {
		if took > 0 {
			out = append(out, *servedBest(kinds[k], float64(health.RoundHalfUp(took.Seconds())), "s", fastestRun[k]))
		}
	}
	return out, nil
}
