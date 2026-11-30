package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type metricsHandler struct {
	st  *store.Store
	now func() time.Time
}

func serveHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// writeStoreFailure answers a failed store call. invalidCode, when set, answers
// rows the store rejected as invalid.
func writeStoreFailure(w http.ResponseWriter, route string, err error, invalidCode string) {
	var invalidRow *store.InvalidRowError
	switch {
	case invalidCode != "" && errors.As(err, &invalidRow):
		middleware.WriteCode(w, http.StatusUnprocessableEntity, invalidCode)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		middleware.WriteCode(w, http.StatusServiceUnavailable, middleware.CodeRequestTimeout)
	default:
		log.Printf("route=%s store error: %v", route, err)
		middleware.WriteCode(w, http.StatusInternalServerError, middleware.CodeInternal)
	}
}

func (h *metricsHandler) rangeBounds(r *http.Request, maxDays int) (string, string, *middleware.Error) {
	query := r.URL.Query()
	hasFrom := query.Has("from")
	hasTo := query.Has("to")
	if !hasFrom && !hasTo {
		today := health.DayOf(h.now())
		return today.AddDate(0, 0, -(defaultRangeDays - 1)).Format(health.DateLayout), today.Format(health.DateLayout), nil
	}
	if hasFrom != hasTo {
		return "", "", middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	if len(query["from"]) != 1 || len(query["to"]) != 1 {
		return "", "", middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	from, err := health.ParseDay(query.Get("from"))
	if err != nil {
		return "", "", middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	to, err := health.ParseDay(query.Get("to"))
	if err != nil {
		return "", "", middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
	}
	if from.After(to) {
		return "", "", middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidRange)
	}
	if days := int(to.Sub(from)/(24*time.Hour)) + 1; days > maxDays {
		return "", "", middleware.Fail(http.StatusBadRequest, middleware.CodeRangeTooLarge)
	}
	return from.Format(health.DateLayout), to.Format(health.DateLayout), nil
}

func formatInstant(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func formatOptional(t *time.Time) *string {
	if t == nil {
		return nil
	}
	formatted := formatInstant(*t)
	return &formatted
}

func round1(v *float64) *float64 {
	if v == nil {
		return nil
	}
	rounded := math.Round(*v*10) / 10
	return &rounded
}

func round2(v *float64) *float64 {
	if v == nil {
		return nil
	}
	rounded := math.Round(*v*100) / 100
	return &rounded
}

func normalizeCompact(day *store.CompactDay) {
	if day.Offsets == nil {
		day.Offsets = []int32{}
	}
	if day.Values == nil {
		day.Values = []float64{}
	}
}
