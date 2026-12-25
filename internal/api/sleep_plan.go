package api

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	maxSleepPlanBody        int64 = 1 << 10
	sleepPlanWeekNights           = 7
	sleepPlanSettleNights         = 14
	sleepPlanHitMin               = 15
	sleepPlanNearMin              = 45
	sleepPlanMinLead              = 0
	sleepPlanMaxLead              = 1440
	sleepPlanStreakLookback       = maxDailyRangeDays
)

var sleepPlanMaskPattern = regexp.MustCompile(`^[01]{7}$`)

type sleepPlanHandler struct {
	st  *store.Store
	now func() time.Time
}

type sleepPlanPayload struct {
	wakeWeekday     string
	wakeWeekend     string
	daysMask        string
	windDownLeadMin *int
}

type sleepPlanNights struct {
	N  int `json:"n"`
	Of int `json:"of"`
}

type sleepPlanNight struct {
	DayKey string `json:"dayKey"`
	Result string `json:"result"`
}

type sleepPlanResponse struct {
	SleepNeedMin    *int             `json:"sleepNeedMin"`
	TargetMin       *int             `json:"targetMin"`
	TargetSource    *string          `json:"targetSource"`
	WakeWeekday     *string          `json:"wakeWeekday"`
	WakeWeekend     *string          `json:"wakeWeekend"`
	DaysMask        *string          `json:"daysMask"`
	WindDownLeadMin *int             `json:"windDownLeadMin"`
	Bedtime         *string          `json:"bedtime"`
	NightsWorn      *sleepPlanNights `json:"nightsWorn"`
	Nights          []sleepPlanNight `json:"nights"`
	UpdatedAt       *string          `json:"updatedAt"`
}

type morningSummaryPlan struct {
	Bed          *string `json:"bed"`
	Wake         *string `json:"wake"`
	SleepNeedMin *int    `json:"sleepNeedMin"`
	TargetMin    *int    `json:"targetMin"`
}

type morningSummaryActual struct {
	Bed       *string `json:"bed"`
	Wake      *string `json:"wake"`
	AsleepMin *int    `json:"asleepMin"`
}

type morningSummaryDeltas struct {
	BedMin  *int `json:"bedMin"`
	WakeMin *int `json:"wakeMin"`
}

type morningSummaryResponse struct {
	DayKey string               `json:"dayKey"`
	Plan   morningSummaryPlan   `json:"plan"`
	Actual morningSummaryActual `json:"actual"`
	Deltas morningSummaryDeltas `json:"deltas"`
	Alarm  any                  `json:"alarm"`
	Streak int                  `json:"streak"`
}

func prepareSleepPlan(_ *http.Request, body []byte) (any, error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return nil, failure
	}
	for key := range fields {
		switch key {
		case "wakeWeekday", "wakeWeekend", "daysMask", "windDownLeadMin":
		default:
			return nil, invalid
		}
	}
	var payload sleepPlanPayload
	var ok bool
	raw, present := fields["wakeWeekday"]
	if !present {
		return nil, invalid
	}
	if payload.wakeWeekday, ok = decodeNonNullString(raw); !ok {
		return nil, invalid
	}
	raw, present = fields["wakeWeekend"]
	if !present {
		return nil, invalid
	}
	if payload.wakeWeekend, ok = decodeNonNullString(raw); !ok {
		return nil, invalid
	}
	raw, present = fields["daysMask"]
	if !present {
		return nil, invalid
	}
	if payload.daysMask, ok = decodeNonNullString(raw); !ok {
		return nil, invalid
	}
	if raw, present := fields["windDownLeadMin"]; present {
		number, ok := decodeNullableNumber(raw)
		if !ok || number == nil {
			return nil, invalid
		}
		lead, err := strconv.ParseInt(number.String(), 10, 64)
		if err != nil {
			return nil, invalid
		}
		value := int(lead)
		payload.windDownLeadMin = &value
	}
	return &payload, nil
}

func (p *sleepPlanPayload) validate() *middleware.Error {
	invalid := middleware.Fail(http.StatusUnprocessableEntity, middleware.CodeInvalidSleepPlan)
	if !clockPattern.MatchString(p.wakeWeekday) ||
		!clockPattern.MatchString(p.wakeWeekend) ||
		!sleepPlanMaskPattern.MatchString(p.daysMask) {
		return invalid
	}
	if p.windDownLeadMin != nil &&
		(*p.windDownLeadMin < sleepPlanMinLead || *p.windDownLeadMin > sleepPlanMaxLead) {
		return invalid
	}
	return nil
}

func (h *sleepPlanHandler) get(w http.ResponseWriter, r *http.Request) {
	out, err := h.planResponse(r.Context(), h.now())
	if err != nil {
		writeStoreFailure(w, "/api/sleep-plan", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *sleepPlanHandler) put(w http.ResponseWriter, r *http.Request) {
	payload, ok := middleware.Payload(r).(*sleepPlanPayload)
	if !ok {
		middleware.WriteCode(w, http.StatusInternalServerError, middleware.CodeInternal)
		return
	}
	if failure := payload.validate(); failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	now := h.now()
	err := h.st.PutSleepPlan(r.Context(), store.SleepPlan{
		WakeWeekday:     payload.wakeWeekday,
		WakeWeekend:     payload.wakeWeekend,
		DaysMask:        payload.daysMask,
		WindDownLeadMin: payload.windDownLeadMin,
		UpdatedAt:       now.UTC(),
	})
	if err != nil {
		writeStoreFailure(w, "/api/sleep-plan", err, middleware.CodeInvalidSleepPlan)
		return
	}
	out, err := h.planResponse(r.Context(), now)
	if err != nil {
		writeStoreFailure(w, "/api/sleep-plan", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *sleepPlanHandler) planResponse(ctx context.Context, now time.Time) (sleepPlanResponse, error) {
	plan, err := h.st.GetSleepPlan(ctx)
	if err != nil {
		return sleepPlanResponse{}, err
	}
	if plan == nil {
		return sleepPlanResponse{}, nil
	}
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return sleepPlanResponse{}, err
	}
	goals, err := h.st.GetGoals(ctx)
	if err != nil {
		return sleepPlanResponse{}, err
	}
	today := health.DayOf(now)
	need := profileSleepNeed(profile, today)
	target, source := sleepTarget(goals, profile, today)

	out := sleepPlanResponse{
		SleepNeedMin:    need,
		TargetMin:       target,
		TargetSource:    source,
		WakeWeekday:     new(plan.WakeWeekday),
		WakeWeekend:     new(plan.WakeWeekend),
		DaysMask:        new(plan.DaysMask),
		WindDownLeadMin: plan.WindDownLeadMin,
		UpdatedAt:       new(formatInstant(plan.UpdatedAt)),
		Nights:          []sleepPlanNight{},
	}
	if wake, ok := sleepPlanWake(plan, today.AddDate(0, 0, 1)); ok && target != nil {
		bed := new(formatClock(plannedBedMinutes(wake, *target)))
		out.Bedtime = bed
	}
	from := today.AddDate(0, 0, -(sleepPlanSettleNights - 1))
	metrics, err := h.st.ListSleep(ctx, formatDay(from), formatDay(today))
	if err != nil {
		return sleepPlanResponse{}, err
	}
	mainByDay := mainSleepByDay(metrics)
	worn := 0
	for _, main := range mainByDay {
		if main != nil {
			worn++
		}
	}
	out.NightsWorn = &sleepPlanNights{N: worn, Of: sleepPlanSettleNights}
	weekStart := today.AddDate(0, 0, -(sleepPlanWeekNights - 1))
	for offset := range sleepPlanWeekNights {
		day := weekStart.AddDate(0, 0, offset)
		main := mainByDay[formatDay(day)]
		if main == nil {
			continue
		}
		result, ok := sleepPlanResult(plan, target, day, main.Row.StartedAt)
		if !ok {
			continue
		}
		out.Nights = append(out.Nights, sleepPlanNight{DayKey: formatDay(day), Result: result})
	}
	return out, nil
}

func (h *sleepPlanHandler) morningSummary(w http.ResponseWriter, r *http.Request) {
	day, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	out, err := h.morningSummaryDay(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "/api/morning-summary", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *sleepPlanHandler) morningSummaryDay(ctx context.Context, day time.Time) (morningSummaryResponse, error) {
	now := h.now()
	dayKey := formatDay(day)
	profile, err := h.st.GetProfile(ctx)
	if err != nil {
		return morningSummaryResponse{}, err
	}
	goals, err := h.st.GetGoals(ctx)
	if err != nil {
		return morningSummaryResponse{}, err
	}
	plan, err := h.st.GetSleepPlan(ctx)
	if err != nil {
		return morningSummaryResponse{}, err
	}
	today := health.DayOf(now)
	need := profileSleepNeed(profile, today)
	target, _ := sleepTarget(goals, profile, today)

	out := morningSummaryResponse{
		DayKey: dayKey,
		Plan:   morningSummaryPlan{SleepNeedMin: need, TargetMin: target},
	}
	if plan != nil {
		if wakeMin, ok := sleepPlanWake(plan, day); ok {
			wake := formatClock(wakeMin)
			out.Plan.Wake = &wake
			if target != nil {
				bed := formatClock(plannedBedMinutes(wakeMin, *target))
				out.Plan.Bed = &bed
			}
		}
	}

	from := day.AddDate(0, 0, -(sleepPlanStreakLookback - 1))
	metrics, err := h.st.ListSleep(ctx, formatDay(from), dayKey)
	if err != nil {
		return morningSummaryResponse{}, err
	}
	mainByDay := mainSleepByDay(metrics)
	if main := mainByDay[dayKey]; main != nil {
		bed := clockIST(main.Row.StartedAt)
		wake := clockIST(main.Row.EndedAt)
		asleep := main.Row.TotalMins
		out.Actual = morningSummaryActual{Bed: &bed, Wake: &wake, AsleepMin: &asleep}
	}
	if out.Plan.Bed != nil && out.Actual.Bed != nil {
		planMin, _ := clockMinutes(*out.Plan.Bed)
		actualMin, _ := clockMinutes(*out.Actual.Bed)
		delta := shortestClockDelta(planMin, actualMin)
		out.Deltas.BedMin = &delta
	}
	if out.Plan.Wake != nil && out.Actual.Wake != nil {
		planMin, _ := clockMinutes(*out.Plan.Wake)
		actualMin, _ := clockMinutes(*out.Actual.Wake)
		delta := shortestClockDelta(planMin, actualMin)
		out.Deltas.WakeMin = &delta
	}
	out.Streak = sleepPlanStreak(plan, target, day, mainByDay)
	return out, nil
}

func sleepPlanWake(plan *store.SleepPlan, day time.Time) (int, bool) {
	if plan == nil || len(plan.DaysMask) != 7 {
		return 0, false
	}
	local := day.In(health.IST)
	index := (int(local.Weekday()) + 6) % 7
	if plan.DaysMask[index] != '1' {
		return 0, false
	}
	text := plan.WakeWeekday
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
		text = plan.WakeWeekend
	}
	return clockMinutes(text)
}

func sleepPlanResult(plan *store.SleepPlan, target *int, day time.Time, onset time.Time) (string, bool) {
	if target == nil {
		return "", false
	}
	wake, ok := sleepPlanWake(plan, day)
	if !ok {
		return "", false
	}
	bed := plannedBedMinutes(wake, *target)
	delta := shortestClockDelta(bed, clockMinute(onset))
	diff := max(delta, -delta)
	switch {
	case diff <= sleepPlanHitMin:
		return "hit", true
	case diff <= sleepPlanNearMin:
		return "near", true
	default:
		return "miss", true
	}
}

func sleepPlanStreak(plan *store.SleepPlan, target *int, day time.Time, mainByDay map[string]*store.SleepMetric) int {
	if plan == nil || target == nil {
		return 0
	}
	streak := 0
	for offset := range sleepPlanStreakLookback {
		d := day.AddDate(0, 0, -offset)
		main := mainByDay[formatDay(d)]
		if main == nil {
			break
		}
		result, ok := sleepPlanResult(plan, target, d, main.Row.StartedAt)
		if !ok || result != "hit" {
			break
		}
		streak++
	}
	return streak
}
