package store

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func (t *Tx) EnsureDailyMetricsRows(ctx context.Context, days []time.Time) error {
	supported, err := t.ListCanonicalDayKeys(ctx, days)
	if err != nil {
		return err
	}
	if len(supported) == 0 {
		return nil
	}
	return t.q.EnsureDailyRows(ctx, pgDates(supported))
}

func (t *Tx) ListCanonicalDayKeys(ctx context.Context, days []time.Time) ([]time.Time, error) {
	unique := uniqueDays(days)
	if len(unique) == 0 {
		return []time.Time{}, nil
	}
	rows, err := t.q.ListCanonicalDayKeys(ctx, pgDates(unique))
	if err != nil {
		return nil, err
	}
	return daysOf(rows), nil
}

func (t *Tx) NormalizeDailyDomain(ctx context.Context, days []time.Time) ([]time.Time, error) {
	if len(days) == 0 {
		return []time.Time{}, nil
	}
	supported, err := t.ListCanonicalDayKeys(ctx, days)
	if err != nil {
		return nil, err
	}
	deleted, err := t.q.DeleteUnsupportedDailyRows(ctx, db.DeleteUnsupportedDailyRowsParams{
		Days:      pgDates(days),
		Supported: pgDates(supported),
	})
	if err != nil {
		return nil, err
	}
	present, err := t.q.ListDailyRowDays(ctx, pgDates(supported))
	if err != nil {
		return nil, err
	}
	have := make(map[int64]struct{}, len(present))
	for _, d := range present {
		have[dateOf(d).UnixNano()] = struct{}{}
	}
	for _, d := range supported {
		if _, ok := have[d.UnixNano()]; !ok {
			return nil, fmt.Errorf("daily_metrics missing computed row for supported day %s",
				d.Format(health.DateLayout))
		}
	}
	return daysOf(deleted), nil
}

func (t *Tx) CanonicalDayBounds(ctx context.Context) (*time.Time, *time.Time, error) {
	row, err := t.q.CanonicalDayBounds(ctx)
	if err != nil {
		return nil, nil, err
	}
	return dateVal(row.FirstDay), dateVal(row.LastDay), nil
}

func (t *Tx) ReadRollupInputs(ctx context.Context, fromDay, toDay time.Time) (RollupInputs, error) {
	fromAt := fromDay
	toAt := nextDay(toDay)

	sleepRows, err := t.q.ListSleepSessions(ctx, db.ListSleepSessionsParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return RollupInputs{}, err
	}
	sleep := make([]health.SleepRow, 0, len(sleepRows))
	readFrom := fromAt
	for _, r := range sleepRows {
		row, err := sleepRowOf(r.SleepSession)
		if err != nil {
			return RollupInputs{}, err
		}
		if row.StartedAt.Before(readFrom) {
			readFrom = row.StartedAt
		}
		sleep = append(sleep, row)
	}

	out := RollupInputs{Sleep: sleep}
	if out.HR, err = listHeartRate(ctx, t.q, readFrom, toAt); err != nil {
		return RollupInputs{}, err
	}
	if out.Steps, err = listSteps(ctx, t.q, readFrom, toAt); err != nil {
		return RollupInputs{}, err
	}
	if out.Temperatures, err = listTemperature(ctx, t.q, readFrom, toAt); err != nil {
		return RollupInputs{}, err
	}
	if out.HRV, err = listHRV(ctx, t.q, readFrom, toAt); err != nil {
		return RollupInputs{}, err
	}
	if out.Stress, err = listStress(ctx, t.q, readFrom, toAt); err != nil {
		return RollupInputs{}, err
	}
	if out.Resp, err = listResp(ctx, t.q, readFrom, toAt); err != nil {
		return RollupInputs{}, err
	}
	if out.SpO2, err = listSpO2(ctx, t.q, readFrom, toAt); err != nil {
		return RollupInputs{}, err
	}
	if out.Activities, err = listActivities(ctx, t.q, fromDay, toDay); err != nil {
		return RollupInputs{}, err
	}
	if out.PAI, err = listPAI(ctx, t.q, fromDay, toDay); err != nil {
		return RollupInputs{}, err
	}
	return out, nil
}

func listActivities(ctx context.Context, q *db.Queries, fromDay, toDay time.Time) ([]health.ActivityRow, error) {
	rows, err := q.ListActivitiesRange(ctx, db.ListActivitiesRangeParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	out := make([]health.ActivityRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, activityRowOf(r.Activity))
	}
	return out, nil
}

func listPAI(ctx context.Context, q *db.Queries, fromDay, toDay time.Time) ([]health.PAIScore, error) {
	rows, err := q.ListPaiScoresRange(ctx, db.ListPaiScoresRangeParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	out := make([]health.PAIScore, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.PAIScore{
			DayKey:    dateOf(r.DayKey),
			SampledAt: r.SampledAt.Time,
			Score:     int(r.Score),
		})
	}
	return out, nil
}

func (t *Tx) AffectedSleepDays(ctx context.Context, from, to time.Time) ([]time.Time, error) {
	rows, err := t.q.AffectedSleepDays(ctx, db.AffectedSleepDaysParams{
		ToAt:   tsAt(to),
		FromAt: tsAt(from),
	})
	if err != nil {
		return nil, err
	}
	return daysOf(rows), nil
}

func rejectDuplicateDays(days []time.Time) error {
	if len(uniqueDays(days)) != len(days) {
		return invalidRow("daily_metrics", "duplicate day_key in one write batch")
	}
	return nil
}

func (t *Tx) supportedSet(ctx context.Context, days []time.Time) (map[int64]struct{}, error) {
	supported, err := t.ListCanonicalDayKeys(ctx, days)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]struct{}, len(supported))
	for _, d := range supported {
		out[d.UnixNano()] = struct{}{}
	}
	return out, nil
}

// supportedDays rejects a batch that repeats a day and returns the set of
// its days that are canonical-supported.
func supportedDays[R any](ctx context.Context, t *Tx, rows []R, dayOf func(R) time.Time) (map[int64]struct{}, error) {
	days := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		days = append(days, dayOf(r))
	}
	if err := rejectDuplicateDays(days); err != nil {
		return nil, err
	}
	return t.supportedSet(ctx, days)
}

// numCols appends daily_metrics numeric columns and keeps the first float that
// cannot be represented.
type numCols struct{ err error }

func (c *numCols) float(dst *[]pgtype.Numeric, name string, v *float64) {
	n, err := numericPtr(v)
	if err != nil && c.err == nil {
		c.err = invalidRow("daily_metrics", "%s not representable", name)
	}
	*dst = append(*dst, n)
}

func (c *numCols) int(dst *[]pgtype.Numeric, v *int) {
	*dst = append(*dst, numericIntPtr(v))
}

func (t *Tx) WriteDailyAggregates(ctx context.Context, rows []DailyAggregate) error {
	dayOf := func(r DailyAggregate) time.Time { return health.DayOf(r.DayKey) }
	supported, err := supportedDays(ctx, t, rows, dayOf)
	if err != nil {
		return err
	}
	var params db.WriteDailyAggregatesParams
	for _, r := range rows {
		day := dayOf(r)
		if _, ok := supported[day.UnixNano()]; !ok {
			continue
		}
		var c numCols
		c.int(&params.Steps, r.Steps)
		c.float(&params.AvgHr, "avg_hr", r.AvgHR)
		c.float(&params.RestingHr, "resting_hr", r.RestingHR)
		c.float(&params.HrvRmssdMs, "hrv_rmssd_ms", r.HRVRMSSDMS)
		c.float(&params.RespRate, "resp_rate", r.RespRate)
		c.float(&params.Spo2Avg, "spo2_avg", r.SpO2Avg)
		c.int(&params.Spo2Min, r.SpO2Min)
		c.float(&params.Spo2SleepAvg, "spo2_sleep_avg", r.SpO2SleepAvg)
		c.int(&params.Spo2SleepMin, r.SpO2SleepMin)
		c.float(&params.StressAvg, "stress_avg", r.StressAvg)
		c.float(&params.SkinTempNightC, "skin_temp_night_c", r.SkinTempNightC)
		c.int(&params.SleepScore, r.SleepScore)
		c.int(&params.SleepMins, r.SleepMins)
		c.int(&params.SleepDeepMins, r.SleepDeepMins)
		c.int(&params.SleepRemMins, r.SleepRemMins)
		c.int(&params.SleepLightMins, r.SleepLightMins)
		c.int(&params.SleepWakeMins, r.SleepWakeMins)
		c.int(&params.TimeInBedMins, r.TimeInBedMins)
		c.int(&params.SleepEfficiencyPct, r.SleepEfficiencyPct)
		c.int(&params.WorkoutCalories, r.WorkoutCalories)
		c.int(&params.PaiScore, r.PAIScore)
		if c.err != nil {
			return c.err
		}
		params.DayKey = append(params.DayKey, pgDate(day))
		params.Spo2N = append(params.Spo2N, int32(r.SpO2N))
		params.NapCount = append(params.NapCount, numericFromInt(r.NapCount))
		params.WorkoutCount = append(params.WorkoutCount, numericFromInt(r.WorkoutCount))
		params.AutoActivityCount = append(params.AutoActivityCount, numericFromInt(r.AutoActivityCount))
	}
	if len(params.DayKey) == 0 {
		return nil
	}
	return t.q.WriteDailyAggregates(ctx, params)
}

func (t *Tx) WriteLoad(ctx context.Context, rows []LoadUpdate) error {
	dayOf := func(r LoadUpdate) time.Time { return health.DayOf(r.DayKey) }
	supported, err := supportedDays(ctx, t, rows, dayOf)
	if err != nil {
		return err
	}
	var params db.WriteDailyLoadParams
	for _, r := range rows {
		day := dayOf(r)
		if _, ok := supported[day.UnixNano()]; !ok {
			continue
		}
		var c numCols
		c.float(&params.Trimp, "trimp", r.TRIMP)
		if c.err != nil {
			return c.err
		}
		params.DayKey = append(params.DayKey, pgDate(day))
	}
	if len(params.DayKey) == 0 {
		return nil
	}
	return t.q.WriteDailyLoad(ctx, params)
}

func (t *Tx) WriteReadiness(ctx context.Context, rows []ReadinessUpdate) error {
	dayOf := func(r ReadinessUpdate) time.Time { return health.DayOf(r.DayKey) }
	supported, err := supportedDays(ctx, t, rows, dayOf)
	if err != nil {
		return err
	}
	var params db.WriteDailyReadinessParams
	for _, r := range rows {
		day := dayOf(r)
		if _, ok := supported[day.UnixNano()]; !ok {
			continue
		}
		var c numCols
		c.int(&params.Readiness, r.Score)
		c.float(&params.SkinTempDevC, "skin_temp_dev_c", r.TempDeviationC)
		if c.err != nil {
			return c.err
		}
		components := []byte(nil)
		if len(r.Components) > 0 {
			components = []byte(r.Components)
		}
		params.DayKey = append(params.DayKey, pgDate(day))
		params.Components = append(params.Components, components)
	}
	if len(params.DayKey) == 0 {
		return nil
	}
	return t.q.WriteDailyReadiness(ctx, params)
}

func (t *Tx) ReadReadinessHistory(ctx context.Context, fromDay, toDay time.Time) ([]DailyAggregate, error) {
	rows, err := t.q.ListDailyMetrics(ctx, db.ListDailyMetricsParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	days := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		days = append(days, dateOf(r.DayKey))
	}
	supported, err := t.supportedSet(ctx, days)
	if err != nil {
		return nil, err
	}
	out := make([]DailyAggregate, 0, len(rows))
	for _, r := range rows {
		day := dateOf(r.DayKey)
		if _, ok := supported[day.UnixNano()]; !ok {
			continue
		}
		out = append(out, dailyAggregateFromRow(r))
	}
	return out, nil
}

func dailyAggregateFromRow(r db.DailyMetric) DailyAggregate {
	return DailyAggregate{
		DayKey:             dateOf(r.DayKey),
		Steps:              int4Val(r.Steps),
		AvgHR:              float4Val(r.AvgHr),
		RestingHR:          float4Val(r.RestingHr),
		HRVRMSSDMS:         float4Val(r.HrvRmssdMs),
		RespRate:           float4Val(r.RespRate),
		SpO2Avg:            float4Val(r.Spo2Avg),
		SpO2Min:            int2Val(r.Spo2Min),
		SpO2SleepAvg:       float4Val(r.Spo2SleepAvg),
		SpO2SleepMin:       int2Val(r.Spo2SleepMin),
		SpO2N:              int(r.Spo2N),
		StressAvg:          float4Val(r.StressAvg),
		SkinTempNightC:     float4Val(r.SkinTempNightC),
		SleepScore:         int2Val(r.SleepScore),
		SleepMins:          int2Val(r.SleepMins),
		SleepDeepMins:      int2Val(r.SleepDeepMins),
		SleepRemMins:       int2Val(r.SleepRemMins),
		SleepLightMins:     int2Val(r.SleepLightMins),
		SleepWakeMins:      int2Val(r.SleepWakeMins),
		TimeInBedMins:      int2Val(r.TimeInBedMins),
		SleepEfficiencyPct: int2Val(r.SleepEfficiencyPct),
		NapCount:           int(r.NapCount),
		WorkoutCount:       int(r.WorkoutCount),
		AutoActivityCount:  int(r.AutoActivityCount),
		WorkoutCalories:    int4Val(r.WorkoutCalories),
		PAIScore:           int2Val(r.PaiScore),
		TRIMP:              float4Val(r.Trimp),
	}
}

// ReadActivitySamples returns the step and heart-rate samples in [from, to).
func (t *Tx) ReadActivitySamples(ctx context.Context, from, to time.Time) ([]health.StepSample,
	[]health.HeartRateSample, error) {
	steps, err := listSteps(ctx, t.q, from, to)
	if err != nil {
		return nil, nil, err
	}
	hr, err := listHeartRate(ctx, t.q, from, to)
	return steps, hr, err
}

func (t *Tx) ListWorkoutIntervals(ctx context.Context, from, to time.Time) ([]health.InstantInterval, error) {
	rows, err := t.q.ListWorkoutIntervalsRange(ctx, db.ListWorkoutIntervalsRangeParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]health.InstantInterval, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.InstantInterval{From: r.StartedAt.Time, To: r.EndedAt.Time})
	}
	return out, nil
}

func (t *Tx) ListAutoActivitiesOverlapping(ctx context.Context, from, to time.Time) ([]health.ActivityRow, error) {
	rows, err := t.q.ListAutoActivities(ctx, db.ListAutoActivitiesParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]health.ActivityRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, activityRowOf(r.Activity))
	}
	return out, nil
}

func (t *Tx) ReplaceAutoActivities(ctx context.Context, from, to time.Time,
	rows []health.ActivityRow, sessionID string, observedAt time.Time) (Mutation, error) {
	b := newMutation()
	if err := validateSessionRef(sessionID, "activities"); err != nil {
		return Mutation{}, err
	}
	if err := validateObservedAt(observedAt, "activities"); err != nil {
		return Mutation{}, err
	}
	from = normInstant(from)
	to = normInstant(to)
	observedAt = normInstant(observedAt)
	if !to.After(from) {
		return Mutation{}, invalidRow("activities", "replacement interval must be non-empty")
	}

	normalized := make([]health.ActivityRow, 0, len(rows))
	for _, r := range rows {
		n, err := normalizeActivityRow(r, "activities", health.KindAuto)
		if err != nil {
			return Mutation{}, err
		}
		normalized = append(normalized, n)
	}
	sort.Slice(normalized, func(i, j int) bool { return normalized[i].StartedAt.Before(normalized[j].StartedAt) })
	if err := validateBatch(normalized, activitySpan, activityRowsEqual, "activities"); err != nil {
		return Mutation{}, err
	}

	current, err := t.ListAutoActivitiesOverlapping(ctx, from, to)
	if err != nil {
		return Mutation{}, err
	}
	if err := t.q.DeleteAutoActivities(ctx, db.DeleteAutoActivitiesParams{
		FromAt: tsAt(from),
		ToAt:   tsAt(to),
	}); err != nil {
		return Mutation{}, err
	}

	if n := len(normalized); n > 0 {
		c := activityColumnsOf(normalized)
		if err := t.q.InsertAutoActivities(ctx, db.InsertAutoActivitiesParams{
			StartedAt:  c.startedAt,
			EndedAt:    c.endedAt,
			SportType:  c.sportType,
			SportName:  c.sportName,
			Calories:   c.calories,
			AvgHr:      c.avgHR,
			MaxHr:      c.maxHR,
			MinHr:      c.minHR,
			Steps:      c.steps,
			HasDetail:  c.hasDetail,
			ObservedAt: slices.Repeat([]pgtype.Timestamptz{tsAt(observedAt)}, n),
			SessionID:  slices.Repeat([]string{sessionID}, n),
		}); err != nil {
			return Mutation{}, err
		}
	}

	touchUnmatched(b, current, normalized)
	touchUnmatched(b, normalized, current)
	return b.result(), nil
}

// touchUnmatched marks the days and spans of rows that have no equal row
// with the same start in other.
func touchUnmatched(b *mutationBuilder, rows, other []health.ActivityRow) {
	byStart := make(map[int64]health.ActivityRow, len(other))
	for _, r := range other {
		byStart[r.StartedAt.UnixNano()] = r
	}
	for _, r := range rows {
		if match, ok := byStart[r.StartedAt.UnixNano()]; ok && activityRowsEqual(r, match) {
			continue
		}
		b.addDay(health.DayOf(r.StartedAt))
		b.addSpan(r.StartedAt, r.EndedAt)
	}
}

func (t *Tx) SessionTypeDataThrough(ctx context.Context, sessionID string,
	typeCodes []string) (map[string]*time.Time, error) {
	if sessionID == "" {
		return nil, invalidRow("sync_sessions", "session_id required")
	}
	out := make(map[string]*time.Time, len(typeCodes))
	session := pgtype.Text{String: sessionID, Valid: true}
	for _, code := range typeCodes {
		if !isMeasuredType(code) {
			out[code] = nil
			continue
		}
		at, err := maxCanonicalAt(ctx, t.q, code, session)
		if err != nil {
			return nil, err
		}
		out[code] = at
	}
	return out, nil
}
