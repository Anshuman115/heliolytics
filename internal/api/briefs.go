package api

import (
	"context"
	"net/http"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/briefs"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type briefsHandler struct {
	writer *briefs.Writer
	now    func() time.Time
}

type briefResponse struct {
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt"`
}

type weekBriefResponse struct {
	WeekStart string `json:"weekStart"`
	briefResponse
}

type briefsResponse struct {
	DayKey  string             `json:"dayKey"`
	Morning *briefResponse     `json:"morning"`
	Week    *weekBriefResponse `json:"week"`
	Writing bool               `json:"writing"`
}

func (h *briefsHandler) get(w http.ResponseWriter, r *http.Request) {
	date, failure := optionalDay(r, h.now())
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	day, err := h.writer.Day(r.Context(), date)
	if err != nil {
		writeStoreFailure(w, "/api/briefs", err, "")
		return
	}
	out := briefsResponse{DayKey: formatDay(date), Writing: day.Writing}
	if day.Morning != nil {
		out.Morning = &briefResponse{Text: day.Morning.Text, CreatedAt: formatInstant(day.Morning.WrittenAt)}
	}
	if day.Week != nil {
		out.Week = &weekBriefResponse{
			WeekStart:     formatDay(day.WeekStart),
			briefResponse: briefResponse{Text: day.Week.Text, CreatedAt: formatInstant(day.Week.WrittenAt)},
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// afterUpload calls done once an upload is committed.
func afterUpload(run IngestFunc, done func()) IngestFunc {
	return func(ctx context.Context, meta store.SessionMeta, catalog []byte,
		blobs map[string][]byte) (ingest.Result, error) {
		result, err := run(ctx, meta, catalog, blobs)
		if err == nil {
			done()
		}
		return result, err
	}
}

// noModel is the source until AI settings exist.
type noModel struct{}

func (noModel) Current(context.Context) (ai.Model, error) { return nil, ai.ErrNotSetUp }

// briefFacts reads the numbers of a brief with the functions of the routes.
type briefFacts struct {
	st      *store.Store
	metrics *metricsHandler
	normal  *yourNormalHandler
}

func (f *briefFacts) WeekStart(ctx context.Context, day time.Time) (time.Time, error) {
	profile, err := f.st.GetProfile(ctx)
	return profileWeekStart(day, profile.WeekStart), err
}

func (f *briefFacts) Morning(ctx context.Context, day time.Time) (briefs.Morning, error) {
	var out briefs.Morning
	night, err := f.metrics.mainSleepRow(ctx, day)
	if err != nil || night == nil {
		return out, err
	}
	yesterday := day.AddDate(0, 0, -1)
	days, err := f.metrics.dayMetrics(ctx, yesterday, day)
	if err != nil {
		return out, err
	}
	need, err := f.metrics.sleepNeed(ctx)
	if err != nil {
		return out, err
	}
	normal, err := f.normal.forDay(ctx, day)
	if err != nil {
		return out, err
	}
	journalDays, err := f.st.ListJournal(ctx, yesterday, yesterday)
	if err != nil {
		return out, err
	}

	in := briefs.MorningInput{
		Weekday:   day.Weekday().String(),
		LastNight: briefs.Night{FellAsleep: clockIST(night.StartedAt), WokeUp: clockIST(night.EndedAt), NeedMin: need},
		Signals:   []briefs.Signal{},
		Yesterday: briefs.Yesterday{JournalTags: []string{}},
	}
	for _, row := range days {
		if row.DayKey == formatDay(yesterday) {
			in.Yesterday.TrainingLoad, in.Yesterday.Steps = row.TrainingLoad, row.Steps
			in.Yesterday.Workouts = &row.WorkoutCount
			continue
		}
		in.Readiness = briefs.Readiness{
			Score: row.Readiness, Average: row.RecoveryBaseline.Average, Band: row.ReadinessBand, Verdict: row.Verdict,
		}
		in.LastNight.AsleepMin, in.LastNight.ShortByMin, in.LastNight.SleepScore = row.SleepMins, row.SleepDebtMin, row.SleepScore
	}
	for _, signal := range normal.Signals {
		if signal.Today == nil {
			continue
		}
		item := briefs.Signal{
			Name: signal.Label, Unit: briefSignalUnits[signal.ID], Value: *signal.Today,
			UsualLow: signal.Low, UsualHigh: signal.High,
		}
		if signal.Low != nil && signal.High != nil {
			item.Against = new(compareBandSide(*signal.Today, *signal.Low, *signal.High))
		}
		in.Signals = append(in.Signals, item)
	}
	for _, note := range journalDays {
		in.Yesterday.JournalTags = note.Tags
	}
	return briefs.Morning{SleepEnd: &night.EndedAt, Scored: in.Readiness.Score != nil, Input: in}, nil
}

var briefSignalUnits = map[string]string{
	"hrv": "ms", "rhr": "bpm", "breath": "breaths per minute", "temp": "°C from usual",
}

func (f *briefFacts) Week(ctx context.Context, start time.Time) (briefs.Week, error) {
	summary, err := f.metrics.buildWeekSummary(ctx, start)
	if err != nil {
		return briefs.Week{}, err
	}
	before := start.AddDate(0, 0, -weekSummaryDays)
	rows, err := f.st.ListDays(ctx, formatDay(before), formatDay(start.AddDate(0, 0, weekSummaryDays-1)))
	if err != nil {
		return briefs.Week{}, err
	}

	in := briefs.WeekInput{Averages: []briefs.Average{}}
	steps, workouts, active, goalDays := weekMean{}, 0, 0, 0
	hasGoal := false
	for _, day := range summary.Days {
		if !day.Recorded {
			continue
		}
		in.RecordedDays++
		workouts += *day.Workouts
		active += *day.ActiveMin
		if day.Steps != nil {
			steps.add(float64(*day.Steps))
		}
		if day.GoalMet != nil {
			hasGoal = true
			if *day.GoalMet {
				goalDays++
			}
		}
		if summary.BusiestDay != nil && *summary.BusiestDay == day.DayKey {
			date, _ := health.ParseDay(day.DayKey)
			in.BusiestDay = &briefs.Busiest{Weekday: date.Weekday().String(), Steps: *day.Steps}
		}
	}
	in.Workouts, in.ActiveMin = &workouts, &active
	if hasGoal {
		in.StepGoalDays = &goalDays
	}
	stepsBefore := weekMean{}
	if last := summary.LastWeek; last != nil && last.StepDays >= briefs.MinWeekDays {
		in.WorkoutsWeekBefore, in.ActiveWeekBeforeMin = last.Workouts, last.ActiveMin
		stepsBefore = weekMean{sum: float64(*last.Steps), days: last.StepDays}
	}
	addAverage(&in, "Steps a day", "steps", steps, stepsBefore)
	for _, metric := range nightMetrics {
		var this, last weekMean
		for _, row := range rows {
			value := metric.value(row)
			switch {
			case value == nil:
			case row.DayKey < formatDay(start):
				last.add(*value)
			default:
				this.add(*value)
			}
		}
		addAverage(&in, metric.name, metric.unit, this, last)
	}
	return briefs.Week{RecordedDays: in.RecordedDays, Input: in}, nil
}

type weekMean struct {
	sum  float64
	days int
}

func (m *weekMean) add(value float64) { m.sum += value; m.days++ }

func (m weekMean) value() float64 { return m.sum / float64(m.days) }

// addAverage leaves out a metric without a value in the week.
func addAverage(in *briefs.WeekInput, name, unit string, this, before weekMean) {
	if this.days == 0 {
		return
	}
	item := briefs.Average{Name: name, Unit: unit, Days: this.days, Average: roundOne(this.value())}
	if this.days >= briefs.MinWeekDays && before.days >= briefs.MinWeekDays {
		item.WeekBefore = new(roundOne(before.value()))
		item.Change = changeOf(this.value(), before.value())
	}
	in.Averages = append(in.Averages, item)
}
