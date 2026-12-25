package api

import (
	"context"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type nightVitalsPoint struct {
	Ts    string  `json:"ts"`
	Value float64 `json:"value"`
}

type nightVitalsResponse struct {
	DayKey       string             `json:"dayKey"`
	SleepStart   *string            `json:"sleepStart"`
	SleepEnd     *string            `json:"sleepEnd"`
	HrMin        *int               `json:"hrMin"`
	HrMinAt      *string            `json:"hrMinAt"`
	HrAvgAsleep  *int               `json:"hrAvgAsleep"`
	Hrv          *float64           `json:"hrv"`
	HrSeries     []nightVitalsPoint `json:"hrSeries"`
	BreathSeries []nightVitalsPoint `json:"breathSeries"`
}

type metricSample struct {
	at    time.Time
	value float64
}

func (h *metricsHandler) nightVitals(w http.ResponseWriter, r *http.Request) {
	day, failure := parseDay(pathParam(r, "date"))
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	out, err := h.nightVitalsDay(r.Context(), day)
	if err != nil {
		writeStoreFailure(w, "/api/nights/{date}/vitals", err, "")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *metricsHandler) nightVitalsDay(ctx context.Context, day time.Time) (nightVitalsResponse, error) {
	row, err := h.mainSleepRow(ctx, day)
	if err != nil {
		return nightVitalsResponse{}, err
	}
	if row == nil {
		out := nightVitalsResponse{
			DayKey:       formatDay(day),
			HrSeries:     []nightVitalsPoint{},
			BreathSeries: []nightVitalsPoint{},
		}
		return out, nil
	}
	series, err := h.st.ListHealthSamplesCompact(ctx,
		formatDay(health.DayOf(row.StartedAt)), formatDay(health.DayOf(row.EndedAt)))
	if err != nil {
		return nightVitalsResponse{}, err
	}
	minutes, err := h.st.ListHeartRateMinuteMean(ctx, row.StartedAt, row.EndedAt)
	if err != nil {
		return nightVitalsResponse{}, err
	}
	out := buildNightVitals(
		formatDay(day),
		*row,
		minutes,
		seriesSamples(series, "hrv", row.StartedAt, row.EndedAt),
		seriesSamples(series, "resp", row.StartedAt, row.EndedAt),
	)
	return out, nil
}

func seriesSamples(days []store.SeriesDay, metric string, from, to time.Time) []metricSample {
	out := make([]metricSample, 0)
	for _, day := range days {
		if day.Metric != metric {
			continue
		}
		for i, offset := range day.Offsets {
			at := day.StartTime.Add(time.Duration(offset) * time.Second)
			if at.Before(from) || !at.Before(to) {
				continue
			}
			out = append(out, metricSample{at: at, value: day.Values[i]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out
}

func buildNightVitals(dayKey string, row health.SleepRow, minutes []store.HeartRateMinuteMean,
	hrv, resp []metricSample) nightVitalsResponse {
	out := nightVitalsResponse{
		DayKey:       dayKey,
		SleepStart:   new(formatInstant(row.StartedAt)),
		SleepEnd:     new(formatInstant(row.EndedAt)),
		HrSeries:     []nightVitalsPoint{},
		BreathSeries: []nightVitalsPoint{},
	}
	if len(hrv) > 0 {
		sum := 0.0
		for _, sample := range hrv {
			sum += sample.value
		}
		mean := roundOne(sum / float64(len(hrv)))
		out.Hrv = &mean
	}
	asleepMinutes := make([]store.HeartRateMinuteMean, 0, len(minutes))
	for _, minute := range minutes {
		if minute.Source != health.TypeActivity {
			continue
		}
		if !insideAsleepStage(row.Stages, minute.MinuteAt) {
			continue
		}
		asleepMinutes = append(asleepMinutes, minute)
	}
	if len(asleepMinutes) == 0 {
		return out
	}
	minBPM, minAt := asleepMinutes[0].BPM, asleepMinutes[0].MinuteAt
	sum := 0
	for _, minute := range asleepMinutes {
		sum += minute.BPM
		if minute.BPM < minBPM {
			minBPM, minAt = minute.BPM, minute.MinuteAt
		}
	}
	avg := int(math.Round(float64(sum) / float64(len(asleepMinutes))))
	out.HrMin = &minBPM
	out.HrMinAt = new(formatInstant(minAt))
	out.HrAvgAsleep = &avg

	hrPoints := make([]metricSample, 0, len(asleepMinutes))
	for _, minute := range asleepMinutes {
		hrPoints = append(hrPoints, metricSample{at: minute.MinuteAt, value: float64(minute.BPM)})
	}
	out.HrSeries = fiveMinuteMeans(hrPoints)

	asleepResp := make([]metricSample, 0, len(resp))
	for _, sample := range resp {
		if insideAsleepStage(row.Stages, sample.at) {
			asleepResp = append(asleepResp, sample)
		}
	}
	out.BreathSeries = fiveMinuteMeans(asleepResp)
	return out
}

func insideAsleepStage(stages []health.SleepStagePoint, at time.Time) bool {
	for _, stage := range stages {
		if !isAsleepStage(stage.Type) {
			continue
		}
		if !at.Before(stage.Start) && at.Before(stage.End) {
			return true
		}
	}
	return false
}

func fiveMinuteMeans(samples []metricSample) []nightVitalsPoint {
	out := make([]nightVitalsPoint, 0)
	if len(samples) == 0 {
		return out
	}
	bucket := samples[0].at.UTC().Truncate(5 * time.Minute)
	sum, count := 0.0, 0
	flush := func() {
		out = append(out, nightVitalsPoint{
			Ts:    formatInstant(bucket),
			Value: roundOne(sum / float64(count)),
		})
	}
	for _, sample := range samples {
		current := sample.at.UTC().Truncate(5 * time.Minute)
		if !current.Equal(bucket) {
			flush()
			bucket, sum, count = current, 0, 0
		}
		sum += sample.value
		count++
	}
	flush()
	return out
}
