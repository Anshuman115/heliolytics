package store

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func validateSleepRow(r health.SleepRow) error {
	const table = "sleep_observations"
	if err := validateInterval(r.StartedAt, r.EndedAt, table); err != nil {
		return err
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
	if err := validateInterval(r.StartedAt, r.EndedAt, table); err != nil {
		return err
	}
	if r.SportType < 0 || r.SportType > math.MaxInt16 {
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
	if r.SportSubtype != nil && (*r.SportSubtype < 0 || *r.SportSubtype > math.MaxInt16) {
		return invalidRow(table, "sport_subtype out of range")
	}
	for _, v := range []*int{r.ExerciseDurationS, r.TotalDurationS} {
		if v != nil && (*v < 0 || *v > math.MaxInt32) {
			return invalidRow(table, "duration out of range")
		}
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
		score := numericIntPtr(r.Score)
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
	c := activityColumnsOf(rows)
	return q.InsertWorkoutObservations(ctx, db.InsertWorkoutObservationsParams{
		SessionID:         slices.Repeat([]string{sessionID}, len(rows)),
		StartedAt:         c.startedAt,
		EndedAt:           c.endedAt,
		SportType:         c.sportType,
		SportName:         c.sportName,
		Calories:          c.calories,
		AvgHr:             c.avgHR,
		MaxHr:             c.maxHR,
		MinHr:             c.minHR,
		Steps:             c.steps,
		HasDetail:         c.hasDetail,
		ObservedAt:        slices.Repeat([]pgtype.Timestamptz{tsAt(observedAt)}, len(rows)),
		TrackID:           c.trackID,
		SportSubtype:      c.sportSubtype,
		ExerciseDurationS: c.exerciseDurationS,
		TotalDurationS:    c.totalDurationS,
		AerobicTe:         c.aerobicTE,
		AnaerobicTe:       c.anaerobicTE,
		TrainingLoad:      c.trainingLoad,
		Vo2maxRaw:         c.vo2MaxRaw,
	})
}

// activityColumns holds activity rows as the parallel arrays the batch
// inserts take.
type activityColumns struct {
	startedAt, endedAt                   []pgtype.Timestamptz
	sportType                            []int16
	sportName                            []string
	calories, avgHR, maxHR, minHR, steps []pgtype.Numeric
	hasDetail                            []bool
	trackID, sportSubtype                []pgtype.Numeric
	exerciseDurationS, totalDurationS    []pgtype.Numeric
	aerobicTE, anaerobicTE               []pgtype.Numeric
	trainingLoad, vo2MaxRaw              []pgtype.Numeric
}

func activityColumnsOf(rows []health.ActivityRow) activityColumns {
	n := len(rows)
	c := activityColumns{
		startedAt:         make([]pgtype.Timestamptz, 0, n),
		endedAt:           make([]pgtype.Timestamptz, 0, n),
		sportType:         make([]int16, 0, n),
		sportName:         make([]string, 0, n),
		calories:          make([]pgtype.Numeric, 0, n),
		avgHR:             make([]pgtype.Numeric, 0, n),
		maxHR:             make([]pgtype.Numeric, 0, n),
		minHR:             make([]pgtype.Numeric, 0, n),
		steps:             make([]pgtype.Numeric, 0, n),
		hasDetail:         make([]bool, 0, n),
		trackID:           make([]pgtype.Numeric, 0, n),
		sportSubtype:      make([]pgtype.Numeric, 0, n),
		exerciseDurationS: make([]pgtype.Numeric, 0, n),
		totalDurationS:    make([]pgtype.Numeric, 0, n),
		aerobicTE:         make([]pgtype.Numeric, 0, n),
		anaerobicTE:       make([]pgtype.Numeric, 0, n),
		trainingLoad:      make([]pgtype.Numeric, 0, n),
		vo2MaxRaw:         make([]pgtype.Numeric, 0, n),
	}
	for _, r := range rows {
		c.startedAt = append(c.startedAt, tsAt(r.StartedAt))
		c.endedAt = append(c.endedAt, tsAt(r.EndedAt))
		c.sportType = append(c.sportType, int16(r.SportType))
		c.sportName = append(c.sportName, r.SportName)
		c.calories = append(c.calories, numericIntPtr(r.Calories))
		c.avgHR = append(c.avgHR, numericIntPtr(r.AvgHR))
		c.maxHR = append(c.maxHR, numericIntPtr(r.MaxHR))
		c.minHR = append(c.minHR, numericIntPtr(r.MinHR))
		c.steps = append(c.steps, numericIntPtr(r.Steps))
		c.hasDetail = append(c.hasDetail, r.HasDetail)
		c.trackID = append(c.trackID, numericInt64Ptr(r.TrackID))
		c.sportSubtype = append(c.sportSubtype, numericIntPtr(r.SportSubtype))
		c.exerciseDurationS = append(c.exerciseDurationS, numericIntPtr(r.ExerciseDurationS))
		c.totalDurationS = append(c.totalDurationS, numericIntPtr(r.TotalDurationS))
		c.aerobicTE = append(c.aerobicTE, numericFloatPtr(r.AerobicTE))
		c.anaerobicTE = append(c.anaerobicTE, numericFloatPtr(r.AnaerobicTE))
		c.trainingLoad = append(c.trainingLoad, numericInt64Ptr(r.TrainingLoad))
		c.vo2MaxRaw = append(c.vo2MaxRaw, numericInt64Ptr(r.VO2MaxRaw))
	}
	return c
}

// normalizeActivityRow validates an activity row and fixes its kind and
// instants for storage.
func normalizeActivityRow(r health.ActivityRow, table, kind string) (health.ActivityRow, error) {
	if err := validateActivityRow(r, table); err != nil {
		return r, err
	}
	r.Kind = kind
	r.StartedAt = normInstant(r.StartedAt)
	r.EndedAt = normInstant(r.EndedAt)
	return r, nil
}

// sleepRowOf maps a stored sleep row; sleep_observations rows convert to
// db.SleepSession because both share one column list.
func sleepRowOf(s db.SleepSession) (health.SleepRow, error) {
	decoded, err := decodeSleepStages(s.Stages)
	if err != nil {
		return health.SleepRow{}, err
	}
	return health.SleepRow{
		StartedAt:       s.StartedAt.Time,
		EndedAt:         s.EndedAt.Time,
		DayKey:          dateOf(s.DayKey),
		IsNap:           s.IsNap,
		Score:           int2Val(s.Score),
		TotalMins:       int(s.TotalMins),
		DeepMins:        int(s.DeepMins),
		RemMins:         int(s.RemMins),
		LightMins:       int(s.LightMins),
		WakeMins:        int(s.WakeMins),
		Stages:          decoded,
		StagesTruncated: s.StagesTruncated,
	}, nil
}

// activityRowOf maps a stored activity row; workout_observations rows convert
// to db.Activity because both share one column list.
func activityRowOf(a db.Activity) health.ActivityRow {
	return health.ActivityRow{
		StartedAt:         a.StartedAt.Time,
		EndedAt:           a.EndedAt.Time,
		Kind:              a.Kind,
		SportType:         int(a.SportType),
		SportName:         a.SportName,
		Calories:          int2Val(a.Calories),
		AvgHR:             int2Val(a.AvgHr),
		MaxHR:             int2Val(a.MaxHr),
		MinHR:             int2Val(a.MinHr),
		Steps:             int4Val(a.Steps),
		TrackID:           int8Val(a.TrackID),
		SportSubtype:      int2Val(a.SportSubtype),
		ExerciseDurationS: int4Val(a.ExerciseDurationS),
		TotalDurationS:    int4Val(a.TotalDurationS),
		AerobicTE:         float4Val(a.AerobicTe),
		AnaerobicTE:       float4Val(a.AnaerobicTe),
		TrainingLoad:      int8Val(a.TrainingLoad),
		VO2MaxRaw:         int8Val(a.Vo2maxRaw),
		HasDetail:         a.HasDetail,
	}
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
		equalIntPtr(a.Steps, b.Steps) && equalInt64Ptr(a.TrackID, b.TrackID) &&
		equalIntPtr(a.SportSubtype, b.SportSubtype) &&
		equalIntPtr(a.ExerciseDurationS, b.ExerciseDurationS) &&
		equalIntPtr(a.TotalDurationS, b.TotalDurationS) &&
		equalFloatPtr(a.AerobicTE, b.AerobicTE) && equalFloatPtr(a.AnaerobicTE, b.AnaerobicTE) &&
		equalInt64Ptr(a.TrainingLoad, b.TrainingLoad) && equalInt64Ptr(a.VO2MaxRaw, b.VO2MaxRaw)
}

func equalIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func equalInt64Ptr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func equalFloatPtr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return math.Float64bits(*a) == math.Float64bits(*b)
}
