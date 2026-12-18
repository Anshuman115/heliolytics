package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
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

func invalidDate() *middleware.Error {
	return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidDate)
}

// optionalDay reads the optional single `date`, defaulting to today IST.
func optionalDay(r *http.Request, now time.Time) (time.Time, *middleware.Error) {
	date, present, failure := singleParam(r.URL.Query(), "date")
	if failure != nil {
		return time.Time{}, failure
	}
	if !present {
		return health.DayOf(now), nil
	}
	return parseDay(date)
}

// singleParam returns the value of name. It fails when name repeats.
func singleParam(query url.Values, name string) (string, bool, *middleware.Error) {
	if !query.Has(name) {
		return "", false, nil
	}
	if len(query[name]) != 1 {
		return "", false, invalidDate()
	}
	return query.Get(name), true, nil
}

// pairedParams returns a and b when both are present once each. It fails when
// only one is present or either repeats.
func pairedParams(query url.Values, a, b string) (string, string, bool, *middleware.Error) {
	hasA, hasB := query.Has(a), query.Has(b)
	if !hasA && !hasB {
		return "", "", false, nil
	}
	if hasA != hasB || len(query[a]) != 1 || len(query[b]) != 1 {
		return "", "", false, invalidDate()
	}
	return query.Get(a), query.Get(b), true, nil
}

func parseDay(value string) (time.Time, *middleware.Error) {
	day, err := health.ParseDay(value)
	if err != nil {
		return time.Time{}, invalidDate()
	}
	return day, nil
}

func formatDay(day time.Time) string { return day.Format(health.DateLayout) }

func daysInclusive(from, to time.Time) int { return int(to.Sub(from)/(24*time.Hour)) + 1 }

func (h *metricsHandler) rangeBounds(r *http.Request, maxDays int) (time.Time, time.Time, *middleware.Error) {
	fromText, toText, present, failure := pairedParams(r.URL.Query(), "from", "to")
	if failure != nil {
		return time.Time{}, time.Time{}, failure
	}
	if !present {
		today := health.DayOf(h.now())
		return today.AddDate(0, 0, -(defaultRangeDays - 1)), today, nil
	}
	from, failure := parseDay(fromText)
	if failure != nil {
		return time.Time{}, time.Time{}, failure
	}
	to, failure := parseDay(toText)
	if failure != nil {
		return time.Time{}, time.Time{}, failure
	}
	if from.After(to) {
		return time.Time{}, time.Time{}, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidRange)
	}
	if daysInclusive(from, to) > maxDays {
		return time.Time{}, time.Time{}, middleware.Fail(http.StatusBadRequest, middleware.CodeRangeTooLarge)
	}
	return from, to, nil
}

func formatInstant(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func formatOptional(t *time.Time) *string {
	if t == nil {
		return nil
	}
	formatted := formatInstant(*t)
	return &formatted
}

func roundOne(v float64) float64 { return math.Round(v*10) / 10 }

func round1(v *float64) *float64 {
	if v == nil {
		return nil
	}
	rounded := roundOne(*v)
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

var clockPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func clockMinute(at time.Time) int {
	local := at.In(health.IST)
	return local.Hour()*60 + local.Minute()
}

func clockIST(at time.Time) string { return formatClock(clockMinute(at)) }

func clockMinutes(value string) (int, bool) {
	if !clockPattern.MatchString(value) {
		return 0, false
	}
	hour, _ := strconv.Atoi(value[:2])
	minute, _ := strconv.Atoi(value[3:])
	return hour*60 + minute, true
}

func wrapMinutes(minutes int) int {
	day := health.MinutesPerDay
	return (minutes%day + day) % day
}

// formatClock renders minutes as HH:MM, wrapping into one day.
func formatClock(minutes int) string {
	minutes = wrapMinutes(minutes)
	return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60)
}

func plannedBedMinutes(wake, target int) int {
	return wrapMinutes(wake - target)
}

// shortestClockDelta is target − from on the 24-hour wall clock, in
// [-720, 720].
func shortestClockDelta(from, to int) int {
	day := health.MinutesPerDay
	diff := (to - from) % day
	if diff > day/2 {
		diff -= day
	}
	if diff <= -day/2 {
		diff += day
	}
	return diff
}

func newID(prefix string) (string, error) {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw), nil
}

func parseStartEndBody(body []byte, invalid func() *middleware.Error) (time.Time, time.Time, *middleware.Error) {
	fields, failure := strictObject(body)
	if failure != nil {
		return time.Time{}, time.Time{}, failure
	}
	if len(fields) != 2 {
		return time.Time{}, time.Time{}, invalid()
	}
	startRaw, okStart := fields["start"]
	endRaw, okEnd := fields["end"]
	if !okStart || !okEnd {
		return time.Time{}, time.Time{}, invalid()
	}
	startText, ok := decodeString(startRaw)
	if !ok {
		return time.Time{}, time.Time{}, invalid()
	}
	endText, ok := decodeString(endRaw)
	if !ok {
		return time.Time{}, time.Time{}, invalid()
	}
	start, err := time.Parse(time.RFC3339, startText)
	if err != nil {
		return time.Time{}, time.Time{}, invalid()
	}
	end, err := time.Parse(time.RFC3339, endText)
	if err != nil {
		return time.Time{}, time.Time{}, invalid()
	}
	return start, end, nil
}
