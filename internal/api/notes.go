package api

import (
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type notesHandler struct {
	st  *store.Store
	now func() time.Time
}

type notesResponse struct {
	DayKey string            `json:"dayKey"`
	Notes  map[string]string `json:"notes"`
}

func (h *notesHandler) get(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	notes, err := h.st.GetNotes(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "/api/notes", err, "")
		return
	}
	if notes == nil {
		notes = map[string]string{}
	}
	writeJSON(w, http.StatusOK, notesResponse{DayKey: formatDay(day), Notes: notes})
}
