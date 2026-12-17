package api

import (
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const maxSleepEditBody int64 = 1 << 10

type sleepEditPayload struct {
	start time.Time
	end   time.Time
}

type sleepStageMinutes struct {
	Deep  int `json:"deep"`
	Rem   int `json:"rem"`
	Light int `json:"light"`
	Wake  int `json:"wake"`
}

type sleepTimesResponse struct {
	ID            string            `json:"id"`
	DayKey        string            `json:"dayKey"`
	Nap           bool              `json:"nap"`
	Start         string            `json:"start"`
	End           string            `json:"end"`
	OriginalStart string            `json:"originalStart"`
	OriginalEnd   string            `json:"originalEnd"`
	Edited        bool              `json:"edited"`
	Score         *int              `json:"score"`
	EfficiencyPct *int              `json:"efficiencyPct"`
	StageMin      sleepStageMinutes `json:"stageMin"`
}

type sleepDeletedItem struct {
	ID           string `json:"id"`
	DayKey       string `json:"dayKey"`
	Start        string `json:"start"`
	End          string `json:"end"`
	Nap          bool   `json:"nap"`
	Score        *int   `json:"score"`
	DeletedAt    string `json:"deletedAt"`
	RestoreUntil string `json:"restoreUntil"`
}

type sleepDeletedResponse struct {
	Count int                `json:"count"`
	Items []sleepDeletedItem `json:"items"`
}

func prepareSleepEdit(_ *http.Request, body []byte) (any, error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	if len(fields) != 2 {
		return nil, invalid
	}
	startRaw, okStart := fields["start"]
	endRaw, okEnd := fields["end"]
	if !okStart || !okEnd {
		return nil, invalid
	}
	startText, ok := decodeString(startRaw)
	if !ok {
		return nil, invalid
	}
	endText, ok := decodeString(endRaw)
	if !ok {
		return nil, invalid
	}
	start, err := time.Parse(time.RFC3339, startText)
	if err != nil {
		return nil, invalid
	}
	end, err := time.Parse(time.RFC3339, endText)
	if err != nil {
		return nil, invalid
	}
	return sleepEditPayload{start: start, end: end}, nil
}

func sleepEfficiencyPct(row health.SleepRow) *int {
	inBed := row.TotalMins + row.WakeMins
	if inBed <= 0 {
		return nil
	}
	pct := int(math.Round(100 * float64(row.TotalMins) / float64(inBed)))
	return &pct
}

func sleepTimesOf(view store.SleepView) sleepTimesResponse {
	return sleepTimesResponse{
		ID:            view.ID,
		DayKey:        view.Row.DayKey.Format(health.DateLayout),
		Nap:           view.Row.IsNap,
		Start:         formatInstant(view.Row.StartedAt),
		End:           formatInstant(view.Row.EndedAt),
		OriginalStart: formatInstant(view.Original.StartedAt),
		OriginalEnd:   formatInstant(view.Original.EndedAt),
		Edited:        view.Edited,
		Score:         view.Row.Score,
		EfficiencyPct: sleepEfficiencyPct(view.Row),
		StageMin: sleepStageMinutes{
			Deep:  view.Row.DeepMins,
			Rem:   view.Row.RemMins,
			Light: view.Row.LightMins,
			Wake:  view.Row.WakeMins,
		},
	}
}

func writeSleepFailure(w http.ResponseWriter, route string, err error) {
	switch {
	case errors.Is(err, store.ErrSleepNotFound):
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
	case errors.Is(err, store.ErrSleepInvalidRange):
		middleware.WriteCode(w, http.StatusUnprocessableEntity, middleware.CodeInvalidRange)
	case errors.Is(err, store.ErrSleepRestoreExpired):
		middleware.WriteCode(w, http.StatusConflict, middleware.CodeRestoreExpired)
	default:
		writeStoreFailure(w, route, err, "")
	}
}

func (h *metricsHandler) sleepSession(w http.ResponseWriter, r *http.Request) {
	view, err := h.st.GetSleepView(r.Context(), pathParam(r, "id"))
	if err != nil {
		writeStoreFailure(w, "/api/sleep/{id}", err, "")
		return
	}
	if view == nil || view.DeletedAt != nil {
		middleware.WriteCode(w, http.StatusNotFound, middleware.CodeNotFound)
		return
	}
	writeJSON(w, http.StatusOK, sleepTimesOf(*view))
}

func (h *metricsHandler) patchSleep(w http.ResponseWriter, r *http.Request) {
	payload := middleware.Payload(r).(sleepEditPayload)
	view, err := ingest.UpdateSleep(r.Context(), h.st, pathParam(r, "id"),
		payload.start, payload.end, h.now())
	if err != nil {
		writeSleepFailure(w, "/api/sleep/{id}", err)
		return
	}
	writeJSON(w, http.StatusOK, sleepTimesOf(view))
}

func (h *metricsHandler) deleteSleep(w http.ResponseWriter, r *http.Request) {
	if err := ingest.DeleteSleep(r.Context(), h.st, pathParam(r, "id"), h.now()); err != nil {
		writeSleepFailure(w, "/api/sleep/{id}", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *metricsHandler) restoreSleep(w http.ResponseWriter, r *http.Request) {
	if err := ingest.RestoreSleep(r.Context(), h.st, pathParam(r, "id"), h.now()); err != nil {
		writeSleepFailure(w, "/api/sleep/{id}/restore", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *metricsHandler) deletedSleep(w http.ResponseWriter, r *http.Request) {
	views, err := h.st.ListDeletedSleep(r.Context(), h.now())
	if err != nil {
		writeStoreFailure(w, "/api/sleep/deleted", err, "")
		return
	}
	items := make([]sleepDeletedItem, 0, len(views))
	for _, view := range views {
		if view.DeletedAt == nil {
			continue
		}
		until := view.RestoreUntil()
		items = append(items, sleepDeletedItem{
			ID:           view.ID,
			DayKey:       view.Row.DayKey.Format(health.DateLayout),
			Start:        formatInstant(view.Row.StartedAt),
			End:          formatInstant(view.Row.EndedAt),
			Nap:          view.Row.IsNap,
			Score:        view.Row.Score,
			DeletedAt:    formatInstant(*view.DeletedAt),
			RestoreUntil: formatInstant(*until),
		})
	}
	writeJSON(w, http.StatusOK, sleepDeletedResponse{Count: len(items), Items: items})
}
