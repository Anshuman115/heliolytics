package api

import (
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type coverageResponse struct {
	HasData      bool               `json:"hasData"`
	LastIngestAt *string            `json:"lastIngestAt"`
	DataThrough  *string            `json:"dataThrough"`
	Types        map[string]*string `json:"types"`
	Cursors      map[string]string  `json:"cursors"`
}

func (h *metricsHandler) coverage(w http.ResponseWriter, r *http.Request) {
	cov, err := h.st.GetCoverage(r.Context())
	if err != nil {
		writeStoreFailure(w, "coverage", err, "")
		return
	}
	writeJSON(w, http.StatusOK, coverageBody(cov))
}

func coverageBody(cov store.DataCoverage) coverageResponse {
	out := coverageResponse{
		HasData:      cov.HasData,
		LastIngestAt: formatOptional(cov.LastIngestAt),
		DataThrough:  formatOptional(cov.DataThrough),
		Types:        make(map[string]*string, len(health.MeasuredTypes)),
		Cursors:      make(map[string]string, len(cov.Cursors)),
	}
	for _, code := range health.MeasuredTypes {
		out.Types[code] = formatOptional(cov.Types[code])
	}
	for key, at := range cov.Cursors {
		out.Cursors[key] = at.UTC().Format(time.RFC3339Nano)
	}
	return out
}
