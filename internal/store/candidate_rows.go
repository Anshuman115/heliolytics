package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func validateSleepRow(r health.SleepRow) error {
	const table = "sleep_observations"
	if err := validateInstant(r.StartedAt, table); err != nil {
		return err
	}
	if err := validateInstant(r.EndedAt, table); err != nil {
		return err
	}
	if !r.EndedAt.After(r.StartedAt) {
		return invalidRow(table, "ended_at must be after started_at")
	}
	if r.TotalMins < 0 || r.TotalMins > health.MinutesPerDay {
		return invalidRow(table, "total_mins out of range")
	}
	if r.DeepMins < 0 || r.RemMins < 0 || r.LightMins < 0 || r.WakeMins < 0 {
		return invalidRow(table, "stage minutes must not be negative")
	}
	if r.DeepMins+r.RemMins+r.LightMins != r.TotalMins {
		return invalidRow(table, "asleep stage minutes must equal total_mins")
	}
	if r.Score != nil && (*r.Score < 0 || *r.Score > health.MaxSleepScore) {
		return invalidRow(table, "score out of range")
	}
	return nil
}

func validateActivityRow(r health.ActivityRow, table string) error {
	if err := validateInstant(r.StartedAt, table); err != nil {
		return err
	}
	if err := validateInstant(r.EndedAt, table); err != nil {
		return err
	}
	if !r.EndedAt.After(r.StartedAt) {
		return invalidRow(table, "ended_at must be after started_at")
	}
	if r.SportType < 0 || r.SportType > 32767 {
		return invalidRow(table, "sport_type out of range")
	}
	if r.SportName == "" {
		return invalidRow(table, "sport_name required")
	}
	if r.Calories != nil && (*r.Calories < 0 || *r.Calories > health.MaxWorkoutCalories) {
		return invalidRow(table, "calories out of range")
	}
	for _, v := range []*int{r.AvgHR, r.MaxHR, r.MinHR} {
		if v != nil && (*v < health.MinBPM || *v > health.MaxBPM) {
			return invalidRow(table, "heart rate out of range")
		}
	}
	if r.Steps != nil && (*r.Steps < 0 || *r.Steps > health.MaxSteps) {
		return invalidRow(table, "steps out of range")
	}
	return nil
}

func insertSleepObservations(ctx context.Context, q *db.Queries, rows []health.SleepRow,
	sessionID string, observedAt time.Time) error {
	params := db.InsertSleepObservationsParams{
		SessionID:       make([]string, 0, len(rows)),
		StartedAt:       make([]pgtype.Timestamptz, 0, len(rows)),
		EndedAt:         make([]pgtype.Timestamptz, 0, len(rows)),
		DayKey:          make([]pgtype.Date, 0, len(rows)),
		IsNap:           make([]bool, 0, len(rows)),
		Score:           make([]pgtype.Numeric, 0, len(rows)),
		TotalMins:       make([]int16, 0, len(rows)),
		DeepMins:        make([]int16, 0, len(rows)),
		RemMins:         make([]int16, 0, len(rows)),
		LightMins:       make([]int16, 0, len(rows)),
		WakeMins:        make([]int16, 0, len(rows)),
		Stages:          make([][]byte, 0, len(rows)),
		StagesTruncated: make([]bool, 0, len(rows)),
		ObservedAt:      make([]pgtype.Timestamptz, 0, len(rows)),
	}
	for _, r := range rows {
		score, err := numericIntPtr(r.Score)
		if err != nil {
			return invalidRow("sleep_observations", "score not representable")
		}
		stages, err := encodeSleepStages(r.Stages)
		if err != nil {
			return invalidRow("sleep_observations", "stages could not be encoded")
		}
		params.SessionID = append(params.SessionID, sessionID)
		params.StartedAt = append(params.StartedAt, tsAt(r.StartedAt))
		params.EndedAt = append(params.EndedAt, tsAt(r.EndedAt))
		params.DayKey = append(params.DayKey, pgDate(r.DayKey))
		params.IsNap = append(params.IsNap, r.IsNap)
		params.Score = append(params.Score, score)
		params.TotalMins = append(params.TotalMins, int16(r.TotalMins))
		params.DeepMins = append(params.DeepMins, int16(r.DeepMins))
		params.RemMins = append(params.RemMins, int16(r.RemMins))
		params.LightMins = append(params.LightMins, int16(r.LightMins))
		params.WakeMins = append(params.WakeMins, int16(r.WakeMins))
		params.Stages = append(params.Stages, stages)
		params.StagesTruncated = append(params.StagesTruncated, r.StagesTruncated)
		params.ObservedAt = append(params.ObservedAt, tsAt(observedAt))
	}
	return q.InsertSleepObservations(ctx, params)
}

func insertWorkoutObservations(ctx context.Context, q *db.Queries, rows []health.ActivityRow,
	sessionID string, observedAt time.Time) error {
	params := db.InsertWorkoutObservationsParams{
		SessionID:  make([]string, 0, len(rows)),
		StartedAt:  make([]pgtype.Timestamptz, 0, len(rows)),
		EndedAt:    make([]pgtype.Timestamptz, 0, len(rows)),
		SportType:  make([]int16, 0, len(rows)),
		SportName:  make([]string, 0, len(rows)),
		Calories:   make([]pgtype.Numeric, 0, len(rows)),
		AvgHr:      make([]pgtype.Numeric, 0, len(rows)),
		MaxHr:      make([]pgtype.Numeric, 0, len(rows)),
		MinHr:      make([]pgtype.Numeric, 0, len(rows)),
		Steps:      make([]pgtype.Numeric, 0, len(rows)),
		HasDetail:  make([]bool, 0, len(rows)),
		ObservedAt: make([]pgtype.Timestamptz, 0, len(rows)),
	}
	for _, r := range rows {
		m, err := activityMetricsOf(r, "workout_observations")
		if err != nil {
			return err
		}
		params.SessionID = append(params.SessionID, sessionID)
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
	}
	return q.InsertWorkoutObservations(ctx, params)
}

type activityMetrics struct {
	calories, avgHR, maxHR, minHR, steps pgtype.Numeric
}

func activityMetricsOf(r health.ActivityRow, table string) (activityMetrics, error) {
	var m activityMetrics
	for _, f := range []struct {
		name string
		v    *int
		out  *pgtype.Numeric
	}{
		{"calories", r.Calories, &m.calories},
		{"avg_hr", r.AvgHR, &m.avgHR},
		{"max_hr", r.MaxHR, &m.maxHR},
		{"min_hr", r.MinHR, &m.minHR},
		{"steps", r.Steps, &m.steps},
	} {
		n, err := numericIntPtr(f.v)
		if err != nil {
			return m, invalidRow(table, "%s not representable", f.name)
		}
		*f.out = n
	}
	return m, nil
}

func sleepRowOf(startedAt, endedAt time.Time, dayKey pgtype.Date, isNap bool, score pgtype.Int2,
	totalMins, deepMins, remMins, lightMins, wakeMins int16, stages []byte,
	truncated bool) (health.SleepRow, error) {
	decoded, err := decodeSleepStages(stages)
	if err != nil {
		return health.SleepRow{}, err
	}
	return health.SleepRow{
		StartedAt:       startedAt,
		EndedAt:         endedAt,
		DayKey:          dateOf(dayKey),
		IsNap:           isNap,
		Score:           int2Val(score),
		TotalMins:       int(totalMins),
		DeepMins:        int(deepMins),
		RemMins:         int(remMins),
		LightMins:       int(lightMins),
		WakeMins:        int(wakeMins),
		Stages:          decoded,
		StagesTruncated: truncated,
	}, nil
}

func sleepRowsEqual(a, b health.SleepRow) bool {
	if !a.StartedAt.Equal(b.StartedAt) || !a.EndedAt.Equal(b.EndedAt) {
		return false
	}
	if !a.DayKey.Equal(b.DayKey) || a.IsNap != b.IsNap || a.StagesTruncated != b.StagesTruncated {
		return false
	}
	if !equalIntPtr(a.Score, b.Score) {
		return false
	}
	if a.TotalMins != b.TotalMins || a.DeepMins != b.DeepMins || a.RemMins != b.RemMins ||
		a.LightMins != b.LightMins || a.WakeMins != b.WakeMins {
		return false
	}
	return stagesEqual(a.Stages, b.Stages)
}

func stagesEqual(a, b []health.SleepStagePoint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Start.Equal(b[i].Start) || !a[i].End.Equal(b[i].End) || a[i].Type != b[i].Type {
			return false
		}
	}
	return true
}

func activityRowsEqual(a, b health.ActivityRow) bool {
	if a.Kind != b.Kind || !a.StartedAt.Equal(b.StartedAt) || !a.EndedAt.Equal(b.EndedAt) {
		return false
	}
	if a.SportType != b.SportType || a.SportName != b.SportName || a.HasDetail != b.HasDetail {
		return false
	}
	return equalIntPtr(a.Calories, b.Calories) && equalIntPtr(a.AvgHR, b.AvgHR) &&
		equalIntPtr(a.MaxHR, b.MaxHR) && equalIntPtr(a.MinHR, b.MinHR) &&
		equalIntPtr(a.Steps, b.Steps)
}

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
