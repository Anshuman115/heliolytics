package store

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

type DayMetric struct {
	DayKey              string
	Steps               *int
	AvgHr               *float64
	RestingHr           *float64
	HrvRmssd            *float64
	RespRate            *float64
	Spo2Avg             *float64
	Spo2Min             *int
	Spo2SleepAvg        *float64
	Spo2SleepMin        *int
	Spo2Samples         int
	StressAvg           *float64
	SkinTempNightC      *float64
	SkinTempDeviationC  *float64
	SleepScore          *int
	SleepMins           *int
	SleepDeepMins       *int
	SleepRemMins        *int
	SleepLightMins      *int
	SleepWakeMins       *int
	TimeInBedMins       *int
	SleepEfficiencyPct  *int
	NapCount            int
	WorkoutCount        int
	AutoActivityCount   int
	WorkoutCalories     *int
	TrainingLoad        *float64
	PaiScore            *int
	Readiness           *int
	ReadinessStatus     *string
	ReadinessBand       *string
	ReadinessComponents json.RawMessage
	UpdatedAt           time.Time
}

type SleepMetric struct {
	DayKey string
	ID     string
	Row    health.SleepRow
	Edited bool
}

type ActivityMetric struct {
	DayKey      string
	DurationSec int
	Row         health.ActivityRow
	ID          string
	SportID     *string
	DistanceM   *float64
	Sets        *int
}

type CompactDay struct {
	DayKey    string    `json:"dayKey"`
	StartTime time.Time `json:"startTime"`
	Offsets   []int32   `json:"offsets"`
	Values    []float64 `json:"values"`
}

func compactDay(day pgtype.Date, start pgtype.Timestamptz, offsets []int32, values []float64) CompactDay {
	return CompactDay{DayKey: dayKeyOf(day), StartTime: start.Time, Offsets: offsets, Values: values}
}

func (s *Store) ListDays(ctx context.Context, from, to string) ([]DayMetric, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListDailyMetrics(ctx, db.ListDailyMetricsParams{
		FromDay: pgDate(fromDay),
		ToDay:   pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	out := make([]DayMetric, 0, len(rows))
	for _, r := range rows {
		out = append(out, dayMetricFromRow(r))
	}
	return out, nil
}

func dayMetricFromRow(r db.DailyMetric) DayMetric {
	score := int2Val(r.Readiness)
	components := json.RawMessage(nil)
	if len(r.ReadinessComponents) > 0 {
		components = json.RawMessage(r.ReadinessComponents)
	}
	return DayMetric{
		DayKey:              dayKeyOf(r.DayKey),
		Steps:               int4Val(r.Steps),
		AvgHr:               float4Val(r.AvgHr),
		RestingHr:           float4Val(r.RestingHr),
		HrvRmssd:            float4Val(r.HrvRmssdMs),
		RespRate:            float4Val(r.RespRate),
		Spo2Avg:             float4Val(r.Spo2Avg),
		Spo2Min:             int2Val(r.Spo2Min),
		Spo2SleepAvg:        float4Val(r.Spo2SleepAvg),
		Spo2SleepMin:        int2Val(r.Spo2SleepMin),
		Spo2Samples:         int(r.Spo2N),
		StressAvg:           float4Val(r.StressAvg),
		SkinTempNightC:      float4Val(r.SkinTempNightC),
		SkinTempDeviationC:  float4Val(r.SkinTempDevC),
		SleepScore:          int2Val(r.SleepScore),
		SleepMins:           int2Val(r.SleepMins),
		SleepDeepMins:       int2Val(r.SleepDeepMins),
		SleepRemMins:        int2Val(r.SleepRemMins),
		SleepLightMins:      int2Val(r.SleepLightMins),
		SleepWakeMins:       int2Val(r.SleepWakeMins),
		TimeInBedMins:       int2Val(r.TimeInBedMins),
		SleepEfficiencyPct:  int2Val(r.SleepEfficiencyPct),
		NapCount:            int(r.NapCount),
		WorkoutCount:        int(r.WorkoutCount),
		AutoActivityCount:   int(r.AutoActivityCount),
		WorkoutCalories:     int4Val(r.WorkoutCalories),
		TrainingLoad:        float4Val(r.Trimp),
		PaiScore:            int2Val(r.PaiScore),
		Readiness:           score,
		ReadinessStatus:     readinessStatus(components),
		ReadinessBand:       readinessBand(score),
		ReadinessComponents: components,
		UpdatedAt:           r.UpdatedAt.Time,
	}
}

func readinessStatus(components json.RawMessage) *string {
	if len(components) == 0 {
		return nil
	}
	var wrapper struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(components, &wrapper); err != nil || wrapper.Status == "" {
		return nil
	}
	return new(wrapper.Status)
}

func readinessBand(score *int) *string {
	if score == nil {
		return nil
	}
	return new(readiness.Band(*score))
}

func (s *Store) ListSleep(ctx context.Context, from, to string) ([]SleepMetric, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	views, err := listSleepViews(ctx, s.q, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	out := make([]SleepMetric, 0, len(views))
	for _, view := range views {
		if view.DeletedAt != nil {
			continue
		}
		out = append(out, SleepMetric{
			DayKey: view.Row.DayKey.Format(health.DateLayout),
			ID:     view.ID,
			Row:    view.Row,
			Edited: view.Edited,
		})
	}
	return out, nil
}

func (s *Store) ListMainSleepDays(ctx context.Context, from, to string) ([]string, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	views, err := listSleepViews(ctx, s.q, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(views))
	out := make([]string, 0, len(views))
	for _, view := range views {
		if view.DeletedAt != nil || view.Row.IsNap {
			continue
		}
		day := view.Row.DayKey.Format(health.DateLayout)
		if _, ok := seen[day]; ok {
			continue
		}
		seen[day] = struct{}{}
		out = append(out, day)
	}
	sort.Strings(out)
	return out, nil
}

func (s *Store) ListActivities(ctx context.Context, from, to string) ([]ActivityMetric, error) {
	fromDay, toDay, err := dayBounds(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := listActivities(ctx, s.q, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	out := make([]ActivityMetric, 0, len(rows))
	for _, row := range rows {
		out = append(out, ActivityMetric{
			DayKey:      health.DayOf(row.StartedAt).Format(health.DateLayout),
			DurationSec: int(row.EndedAt.Sub(row.StartedAt).Seconds()),
			Row:         row,
			ID:          activityIDOf(row.Kind, row.StartedAt),
		})
	}
	phoneRows, err := s.q.ListPhoneWorkoutsByDayRange(ctx, db.ListPhoneWorkoutsByDayRangeParams{
		FromDay: pgDate(fromDay), ToDay: pgDate(toDay),
	})
	if err != nil {
		return nil, err
	}
	for _, row := range phoneRows {
		if !row.EndedAt.Valid {
			continue
		}
		startedAt, endedAt := row.StartedAt.Time, row.EndedAt.Time
		out = append(out, ActivityMetric{
			DayKey:      health.DayOf(startedAt).Format(health.DateLayout),
			DurationSec: int(endedAt.Sub(startedAt).Seconds()),
			Row: health.ActivityRow{
				StartedAt: startedAt,
				EndedAt:   endedAt,
				Kind:      "workout",
				Steps:     int4Val(row.Steps),
			},
			ID:        row.ID,
			SportID:   new(row.SportID),
			DistanceM: int4FloatPtr(row.DistanceM),
			Sets:      setEventCount(row.Events),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.Row.StartedAt.Equal(b.Row.StartedAt) {
			return a.Row.StartedAt.Before(b.Row.StartedAt)
		}
		if a.Row.Kind != b.Row.Kind {
			return a.Row.Kind < b.Row.Kind
		}
		return a.ID < b.ID
	})
	return out, nil
}

func activityIDOf(kind string, startedAt time.Time) string {
	prefix := "w"
	if kind == health.KindAuto {
		prefix = "u"
	}
	return prefix + strconv.FormatInt(startedAt.Unix(), 10)
}

func int4FloatPtr(v pgtype.Int4) *float64 {
	value := int4Val(v)
	if value == nil {
		return nil
	}
	return new(float64(*value))
}

func setEventCount(events []byte) *int {
	var entries []struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(events, &entries); err != nil {
		return nil
	}
	count := 0
	for _, entry := range entries {
		if entry.Type == "set" {
			count++
		}
	}
	return &count
}
