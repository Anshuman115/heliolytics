package store

import (
	"context"
	"fmt"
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
	queries := []func(context.Context) ([]pgtype.Date, error){
		t.q.HeartRateDayBounds,
		t.q.StepDayBounds,
		t.q.TemperatureDayBounds,
		t.q.HrvDayBounds,
		t.q.StressDayBounds,
		t.q.RespDayBounds,
		t.q.Spo2DayBounds,
		t.q.SleepDayBounds,
		t.q.ActivityDayBounds,
		t.q.PaiDayBounds,
	}
	var first, last *time.Time
	for _, query := range queries {
		days, err := query(ctx)
		if err != nil {
			return nil, nil, err
		}
		if len(days) == 0 {
			continue
		}
		candidates := []time.Time{dateOf(days[0]), dateOf(days[len(days)-1])}
		for _, d := range candidates {
			if first == nil || d.Before(*first) {
				first = new(d)
			}
			if last == nil || d.After(*last) {
				last = new(d)
			}
		}
	}
	return first, last, nil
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
		row, err := sleepRowOf(r.StartedAt.Time, r.EndedAt.Time, r.DayKey, r.IsNap, r.Score,
			r.TotalMins, r.DeepMins, r.RemMins, r.LightMins, r.WakeMins, r.Stages, r.StagesTruncated)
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
		out = append(out, activityOf(r.StartedAt, r.EndedAt, r.Kind, r.SportType, r.SportName,
			r.Calories, r.AvgHr, r.MaxHr, r.MinHr, r.Steps, r.HasDetail))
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

func (t *Tx) WriteDailyAggregates(ctx context.Context, rows []DailyAggregate) error {
	if len(rows) == 0 {
		return nil
	}
	days := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		days = append(days, health.DayOf(r.DayKey))
	}
	if err := rejectDuplicateDays(days); err != nil {
		return err
	}
	supported, err := t.supportedSet(ctx, days)
	if err != nil {
		return err
	}

	params := db.WriteDailyAggregatesParams{
		DayKey:             make([]pgtype.Date, 0, len(rows)),
		Steps:              make([]pgtype.Numeric, 0, len(rows)),
		AvgHr:              make([]pgtype.Numeric, 0, len(rows)),
		RestingHr:          make([]pgtype.Numeric, 0, len(rows)),
		HrvRmssdMs:         make([]pgtype.Numeric, 0, len(rows)),
		RespRate:           make([]pgtype.Numeric, 0, len(rows)),
		Spo2Avg:            make([]pgtype.Numeric, 0, len(rows)),
		Spo2Min:            make([]pgtype.Numeric, 0, len(rows)),
		Spo2SleepAvg:       make([]pgtype.Numeric, 0, len(rows)),
		Spo2SleepMin:       make([]pgtype.Numeric, 0, len(rows)),
		Spo2N:              make([]int32, 0, len(rows)),
		StressAvg:          make([]pgtype.Numeric, 0, len(rows)),
		SkinTempNightC:     make([]pgtype.Numeric, 0, len(rows)),
		SleepScore:         make([]pgtype.Numeric, 0, len(rows)),
		SleepMins:          make([]pgtype.Numeric, 0, len(rows)),
		SleepDeepMins:      make([]pgtype.Numeric, 0, len(rows)),
		SleepRemMins:       make([]pgtype.Numeric, 0, len(rows)),
		SleepLightMins:     make([]pgtype.Numeric, 0, len(rows)),
		SleepWakeMins:      make([]pgtype.Numeric, 0, len(rows)),
		TimeInBedMins:      make([]pgtype.Numeric, 0, len(rows)),
		SleepEfficiencyPct: make([]pgtype.Numeric, 0, len(rows)),
		NapCount:           make([]pgtype.Numeric, 0, len(rows)),
		WorkoutCount:       make([]pgtype.Numeric, 0, len(rows)),
		AutoActivityCount:  make([]pgtype.Numeric, 0, len(rows)),
		WorkoutCalories:    make([]pgtype.Numeric, 0, len(rows)),
		PaiScore:           make([]pgtype.Numeric, 0, len(rows)),
	}
	for _, r := range rows {
		day := health.DayOf(r.DayKey)
		if _, ok := supported[day.UnixNano()]; !ok {
			continue
		}
		steps, err := numericIntPtr(r.Steps)
		if err != nil {
			return invalidRow("daily_metrics", "steps not representable")
		}
		avgHR, err := numericPtr(r.AvgHR)
		if err != nil {
			return invalidRow("daily_metrics", "avg_hr not representable")
		}
		restingHR, err := numericPtr(r.RestingHR)
		if err != nil {
			return invalidRow("daily_metrics", "resting_hr not representable")
		}
		hrv, err := numericPtr(r.HRVRMSSDMS)
		if err != nil {
			return invalidRow("daily_metrics", "hrv_rmssd_ms not representable")
		}
		resp, err := numericPtr(r.RespRate)
		if err != nil {
			return invalidRow("daily_metrics", "resp_rate not representable")
		}
		spo2Avg, err := numericPtr(r.SpO2Avg)
		if err != nil {
			return invalidRow("daily_metrics", "spo2_avg not representable")
		}
		spo2Min, err := numericIntPtr(r.SpO2Min)
		if err != nil {
			return invalidRow("daily_metrics", "spo2_min not representable")
		}
		spo2SleepAvg, err := numericPtr(r.SpO2SleepAvg)
		if err != nil {
			return invalidRow("daily_metrics", "spo2_sleep_avg not representable")
		}
		spo2SleepMin, err := numericIntPtr(r.SpO2SleepMin)
		if err != nil {
			return invalidRow("daily_metrics", "spo2_sleep_min not representable")
		}
		stress, err := numericPtr(r.StressAvg)
		if err != nil {
			return invalidRow("daily_metrics", "stress_avg not representable")
		}
		skinTemp, err := numericPtr(r.SkinTempNightC)
		if err != nil {
			return invalidRow("daily_metrics", "skin_temp_night_c not representable")
		}
		sleepScore, err := numericIntPtr(r.SleepScore)
		if err != nil {
			return invalidRow("daily_metrics", "sleep_score not representable")
		}
		sleepMins, err := numericIntPtr(r.SleepMins)
		if err != nil {
			return invalidRow("daily_metrics", "sleep_mins not representable")
		}
		deepMins, err := numericIntPtr(r.SleepDeepMins)
		if err != nil {
			return invalidRow("daily_metrics", "sleep_deep_mins not representable")
		}
		remMins, err := numericIntPtr(r.SleepRemMins)
		if err != nil {
			return invalidRow("daily_metrics", "sleep_rem_mins not representable")
		}
		lightMins, err := numericIntPtr(r.SleepLightMins)
		if err != nil {
			return invalidRow("daily_metrics", "sleep_light_mins not representable")
		}
		wakeMins, err := numericIntPtr(r.SleepWakeMins)
		if err != nil {
			return invalidRow("daily_metrics", "sleep_wake_mins not representable")
		}
		timeInBed, err := numericIntPtr(r.TimeInBedMins)
		if err != nil {
			return invalidRow("daily_metrics", "time_in_bed_mins not representable")
		}
		efficiency, err := numericIntPtr(r.SleepEfficiencyPct)
		if err != nil {
			return invalidRow("daily_metrics", "sleep_efficiency_pct not representable")
		}
		ops := []struct {
			dst *[]pgtype.Numeric
			val pgtype.Numeric
		}{
			{&params.Steps, steps}, {&params.AvgHr, avgHR}, {&params.RestingHr, restingHR},
			{&params.HrvRmssdMs, hrv}, {&params.RespRate, resp}, {&params.Spo2Avg, spo2Avg},
			{&params.Spo2Min, spo2Min}, {&params.Spo2SleepAvg, spo2SleepAvg},
			{&params.Spo2SleepMin, spo2SleepMin}, {&params.StressAvg, stress},
			{&params.SkinTempNightC, skinTemp}, {&params.SleepScore, sleepScore},
			{&params.SleepMins, sleepMins}, {&params.SleepDeepMins, deepMins},
			{&params.SleepRemMins, remMins}, {&params.SleepLightMins, lightMins},
			{&params.SleepWakeMins, wakeMins}, {&params.TimeInBedMins, timeInBed},
			{&params.SleepEfficiencyPct, efficiency},
		}
		for _, op := range ops {
			*op.dst = append(*op.dst, op.val)
		}
		nap, err := numericFromInt(r.NapCount)
		if err != nil {
			return invalidRow("daily_metrics", "nap_count not representable")
		}
		workout, err := numericFromInt(r.WorkoutCount)
		if err != nil {
			return invalidRow("daily_metrics", "workout_count not representable")
		}
		auto, err := numericFromInt(r.AutoActivityCount)
		if err != nil {
			return invalidRow("daily_metrics", "auto_activity_count not representable")
		}
		calories, err := numericIntPtr(r.WorkoutCalories)
		if err != nil {
			return invalidRow("daily_metrics", "workout_calories not representable")
		}
		pai, err := numericIntPtr(r.PAIScore)
		if err != nil {
			return invalidRow("daily_metrics", "pai_score not representable")
		}
		params.DayKey = append(params.DayKey, pgDate(day))
		params.Spo2N = append(params.Spo2N, int32(r.SpO2N))
		params.NapCount = append(params.NapCount, nap)
		params.WorkoutCount = append(params.WorkoutCount, workout)
		params.AutoActivityCount = append(params.AutoActivityCount, auto)
		params.WorkoutCalories = append(params.WorkoutCalories, calories)
		params.PaiScore = append(params.PaiScore, pai)
	}
	if len(params.DayKey) == 0 {
		return nil
	}
	return t.q.WriteDailyAggregates(ctx, params)
}

func (t *Tx) WriteLoad(ctx context.Context, rows []LoadUpdate) error {
	if len(rows) == 0 {
		return nil
	}
	days := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		days = append(days, health.DayOf(r.DayKey))
	}
	if err := rejectDuplicateDays(days); err != nil {
		return err
	}
	supported, err := t.supportedSet(ctx, days)
	if err != nil {
		return err
	}
	params := db.WriteDailyLoadParams{
		DayKey: make([]pgtype.Date, 0, len(rows)),
		Trimp:  make([]pgtype.Numeric, 0, len(rows)),
	}
	for _, r := range rows {
		day := health.DayOf(r.DayKey)
		if _, ok := supported[day.UnixNano()]; !ok {
			continue
		}
		trimp, err := numericPtr(r.TRIMP)
		if err != nil {
			return invalidRow("daily_metrics", "trimp not representable")
		}
		params.DayKey = append(params.DayKey, pgDate(day))
		params.Trimp = append(params.Trimp, trimp)
	}
	if len(params.DayKey) == 0 {
		return nil
	}
	return t.q.WriteDailyLoad(ctx, params)
}

func (t *Tx) WriteReadiness(ctx context.Context, rows []ReadinessUpdate) error {
	if len(rows) == 0 {
		return nil
	}
	days := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		days = append(days, health.DayOf(r.DayKey))
	}
	if err := rejectDuplicateDays(days); err != nil {
		return err
	}
	supported, err := t.supportedSet(ctx, days)
	if err != nil {
		return err
	}
	params := db.WriteDailyReadinessParams{
		DayKey:       make([]pgtype.Date, 0, len(rows)),
		Readiness:    make([]pgtype.Numeric, 0, len(rows)),
		Components:   make([][]byte, 0, len(rows)),
		SkinTempDevC: make([]pgtype.Numeric, 0, len(rows)),
	}
	for _, r := range rows {
		day := health.DayOf(r.DayKey)
		if _, ok := supported[day.UnixNano()]; !ok {
			continue
		}
		score, err := numericIntPtr(r.Score)
		if err != nil {
			return invalidRow("daily_metrics", "readiness not representable")
		}
		dev, err := numericPtr(r.TempDeviationC)
		if err != nil {
			return invalidRow("daily_metrics", "skin_temp_dev_c not representable")
		}
		components := []byte(nil)
		if len(r.Components) > 0 {
			components = []byte(r.Components)
		}
		params.DayKey = append(params.DayKey, pgDate(day))
		params.Readiness = append(params.Readiness, score)
		params.Components = append(params.Components, components)
		params.SkinTempDevC = append(params.SkinTempDevC, dev)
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
		out = append(out, activityOf(r.StartedAt, r.EndedAt, health.KindAuto, r.SportType, r.SportName,
			r.Calories, r.AvgHr, r.MaxHr, r.MinHr, r.Steps, r.HasDetail))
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
		if err := validateActivityRow(r, "activities"); err != nil {
			return Mutation{}, err
		}
		r.Kind = health.KindAuto
		r.StartedAt = normInstant(r.StartedAt)
		r.EndedAt = normInstant(r.EndedAt)
		normalized = append(normalized, r)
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

	if len(normalized) > 0 {
		params := db.InsertAutoActivitiesParams{
			StartedAt:  make([]pgtype.Timestamptz, 0, len(normalized)),
			EndedAt:    make([]pgtype.Timestamptz, 0, len(normalized)),
			SportType:  make([]int16, 0, len(normalized)),
			SportName:  make([]string, 0, len(normalized)),
			Calories:   make([]pgtype.Numeric, 0, len(normalized)),
			AvgHr:      make([]pgtype.Numeric, 0, len(normalized)),
			MaxHr:      make([]pgtype.Numeric, 0, len(normalized)),
			MinHr:      make([]pgtype.Numeric, 0, len(normalized)),
			Steps:      make([]pgtype.Numeric, 0, len(normalized)),
			HasDetail:  make([]bool, 0, len(normalized)),
			ObservedAt: make([]pgtype.Timestamptz, 0, len(normalized)),
			SessionID:  make([]string, 0, len(normalized)),
		}
		for _, r := range normalized {
			m, err := activityMetricsOf(r, "activities")
			if err != nil {
				return Mutation{}, err
			}
			params.StartedAt = append(params.StartedAt, tsAt(r.StartedAt))
			params.EndedAt = append(params.EndedAt, tsAt(r.EndedAt))
			params.SportType = append(params.SportType, int16(r.SportType))
			params.SportName = append(params.SportName, r.SportName)
			params.Calories = append(params.Calories, m.calories)
			params.AvgHr = append(params.AvgHr, m.avgHR)
			params.MaxHr = append(params.MaxHr, m.maxHR)
			params.MinHr = append(params.MinHr, m.minHR)
			params.Steps = append(params.Steps, m.steps)
			params.HasDetail = append(params.HasDetail, r.HasDetail)
			params.ObservedAt = append(params.ObservedAt, tsAt(observedAt))
			params.SessionID = append(params.SessionID, sessionID)
		}
		if err := t.q.InsertAutoActivities(ctx, params); err != nil {
			return Mutation{}, err
		}
	}

	newByStart := make(map[int64]health.ActivityRow, len(normalized))
	for _, r := range normalized {
		newByStart[r.StartedAt.UnixNano()] = r
	}
	for _, old := range current {
		if next, ok := newByStart[old.StartedAt.UnixNano()]; ok && activityRowsEqual(old, next) {
			continue
		}
		b.addDay(health.DayOf(old.StartedAt))
		b.addSpan(old.StartedAt, old.EndedAt)
	}
	oldByStart := make(map[int64]health.ActivityRow, len(current))
	for _, old := range current {
		oldByStart[old.StartedAt.UnixNano()] = old
	}
	for _, next := range normalized {
		if old, ok := oldByStart[next.StartedAt.UnixNano()]; ok && activityRowsEqual(old, next) {
			continue
		}
		b.addDay(health.DayOf(next.StartedAt))
		b.addSpan(next.StartedAt, next.EndedAt)
	}
	return b.result(), nil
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
