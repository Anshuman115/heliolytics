package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/readiness"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

// DayMetric is one day. Its readiness is the strap's score; Readings compares
// the night with the prior ones. StrapOnly marks a day with no measurements.
type DayMetric struct {
	DayKey             string
	Steps              *int
	AvgHr              *float64
	RestingHr          *float64
	HrvRmssd           *float64
	RespRate           *float64
	Spo2Avg            *float64
	Spo2Min            *int
	Spo2SleepAvg       *float64
	Spo2SleepMin       *int
	Spo2Samples        int
	StressAvg          *float64
	SkinTempNightC     *float64
	SkinTempDeviationC *float64
	SleepScore         *int
	SleepMins          *int
	SleepDeepMins      *int
	SleepRemMins       *int
	SleepLightMins     *int
	SleepWakeMins      *int
	TimeInBedMins      *int
	SleepEfficiencyPct *int
	NapCount           int
	WorkoutCount       int
	AutoActivityCount  int
	WorkoutCalories    *int
	TrainingLoad       *float64
	PaiScore           *int
	Readiness          *int
	ReadinessStatus    string
	ReadinessBand      *string
	Readings           readiness.Result
	Strap              *StrapReadiness
	StrapOnly          bool
	UpdatedAt          time.Time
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
	strap, err := s.strapReadinessByDay(ctx, fromDay, toDay)
	if err != nil {
		return nil, err
	}
	out := make([]DayMetric, 0, len(rows)+len(strap))
	for _, r := range rows {
		day, err := dayMetricFromRow(r)
		if err != nil {
			return nil, err
		}
		if score, ok := strap[day.DayKey]; ok {
			day.setStrap(score)
			delete(strap, day.DayKey)
		}
		out = append(out, day)
	}
	if len(strap) == 0 {
		return out, nil
	}
	for key, score := range strap {
		day := DayMetric{
			DayKey:    key,
			Readings:  readiness.Result{Components: []readiness.Component{}, Flags: []string{}},
			StrapOnly: true,
			UpdatedAt: score.observedAt,
		}
		day.setStrap(score)
		out = append(out, day)
	}
	slices.SortFunc(out, func(a, b DayMetric) int { return strings.Compare(a.DayKey, b.DayKey) })
	return out, nil
}

func (d *DayMetric) setStrap(strap StrapReadiness) {
	d.Strap = &strap
	d.Readiness = &strap.Score
	d.ReadinessStatus = readiness.StatusScored
	d.ReadinessBand = new(readiness.Band(strap.Score))
}

func dayMetricFromRow(r db.DailyMetric) (DayMetric, error) {
	readings := readiness.Result{Components: []readiness.Component{}, Flags: []string{}}
	if len(r.ReadinessComponents) > 0 {
		if err := json.Unmarshal(r.ReadinessComponents, &readings); err != nil {
			return DayMetric{}, fmt.Errorf("readings of %s: %w", dayKeyOf(r.DayKey), err)
		}
		// Older rows still carry a flag of the removed score weights.
		readings.Flags = slices.DeleteFunc(readings.Flags, func(flag string) bool { return flag == "low_coverage" })
	}
	return DayMetric{
		DayKey:             dayKeyOf(r.DayKey),
		Steps:              int4Val(r.Steps),
		AvgHr:              float4Val(r.AvgHr),
		RestingHr:          float4Val(r.RestingHr),
		HrvRmssd:           float4Val(r.HrvRmssdMs),
		RespRate:           float4Val(r.RespRate),
		Spo2Avg:            float4Val(r.Spo2Avg),
		Spo2Min:            int2Val(r.Spo2Min),
		Spo2SleepAvg:       float4Val(r.Spo2SleepAvg),
		Spo2SleepMin:       int2Val(r.Spo2SleepMin),
		Spo2Samples:        int(r.Spo2N),
		StressAvg:          float4Val(r.StressAvg),
		SkinTempNightC:     float4Val(r.SkinTempNightC),
		SkinTempDeviationC: float4Val(r.SkinTempDevC),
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
		TrainingLoad:       float4Val(r.Trimp),
		PaiScore:           int2Val(r.PaiScore),
		ReadinessStatus:    readiness.StatusNoData,
		Readings:           readings,
		UpdatedAt:          r.UpdatedAt.Time,
	}, nil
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
	served, err := s.ListServedActivities(ctx, fromDay, nextDay(toDay))
	if err != nil {
		return nil, err
	}
	steps, err := s.WorkoutSteps(ctx, served...)
	if err != nil {
		return nil, err
	}
	out := make([]ActivityMetric, 0, len(served))
	for _, activity := range served {
		day := health.DayOf(activity.Row.StartedAt)
		if day.Before(fromDay) || day.After(toDay) {
			continue
		}
		metric, err := activity.Metric()
		if err != nil {
			return nil, err
		}
		if total, ok := steps[activity.ID]; ok {
			metric.Row.Steps = &total
		}
		out = append(out, metric)
	}
	return out, nil
}

// Metric is the activity's list row.
func (a ServedActivity) Metric() (ActivityMetric, error) {
	duration, err := a.DurationSec()
	if err != nil {
		return ActivityMetric{}, err
	}
	metric := ActivityMetric{
		DayKey:      health.DayOf(a.Row.StartedAt).Format(health.DateLayout),
		DurationSec: duration,
		Row:         a.Row,
		ID:          a.ID,
		SportID:     a.SportID,
		Sets:        a.Sets,
	}
	if a.DistanceM != nil {
		metric.DistanceM = new(float64(*a.DistanceM))
	}
	return metric, nil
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
