package api

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// A result with durations embeds the form of its reader and leaves the other
// nil: numbers for MCP, text for Ask.
type toolProfile struct {
	Today          string   `json:"today"`
	Timezone       string   `json:"timezone"`
	AgeYears       *int     `json:"ageYears"`
	Sex            *string  `json:"sex"`
	HeightCm       *float64 `json:"heightCm"`
	WeightKg       *float64 `json:"weightKg"`
	PreferredUnits *string  `json:"preferredUnits"`
	WeekStart      *string  `json:"weekStart"`
	*targetMins
	*targetText
	Goals            *toolGoals `json:"goals"`
	SleepTargetBasis *string    `json:"sleepTargetBasis"`
}

type targetMins struct {
	SleepTargetMins *int `json:"sleepTargetMins"`
}

type targetText struct {
	SleepTarget *string `json:"sleepTarget"`
}

type toolGoals struct {
	Steps           int32  `json:"stepsPerDay"`
	SleepMins       *int32 `json:"sleepMinsPerNight,omitempty"`
	Sleep           string `json:"sleepPerNight,omitempty"`
	ActiveHours     int32  `json:"activeHoursPerDay"`
	WorkoutsPerWeek int32  `json:"workoutsPerWeek"`
	ActiveKcal      int32  `json:"activeKcalPerDay"`
}

func (t *aiTools) profileTool() ai.Tool {
	return readTool("get_profile",
		"Who the owner is and what they aim for: today's date (IST), age, sex, height, weight, daily and weekly goals, "+
			"and the sleep target that the sleep score uses. Use it first when you need today's date or a goal. It has no measurements.",
		nil,
		func(ctx context.Context, _ struct{}) (any, *ai.Source, error) {
			profile, err := t.metrics.st.GetProfile(ctx)
			if err != nil {
				return nil, nil, err
			}
			goals, err := t.metrics.st.GetGoals(ctx)
			if err != nil {
				return nil, nil, err
			}
			today := t.today()
			out := toolProfile{
				Today: formatDay(today), Timezone: "IST (UTC+05:30)",
				Sex: profile.Sex, HeightCm: profile.HeightCm, WeightKg: profile.WeightKg,
				PreferredUnits: profile.Units, WeekStart: profile.WeekStart,
			}
			target, basis := sleepTarget(goals, profile, today)
			out.SleepTargetBasis = basis
			if t.reader == forMCP {
				out.targetMins = &targetMins{target}
			} else {
				out.targetText = &targetText{durationOf(target)}
			}
			if profile.BirthDate != nil {
				out.AgeYears = new(health.CompletedAge(today, *profile.BirthDate))
			}
			if goals != nil {
				out.Goals = &toolGoals{
					Steps: goals.Steps, ActiveHours: goals.ActiveHours,
					WorkoutsPerWeek: goals.WorkoutsPerWeek, ActiveKcal: goals.ActiveKcal,
				}
				if t.reader == forMCP {
					out.Goals.SleepMins = &goals.SleepMin
				} else {
					out.Goals.Sleep = health.DurationText(int(goals.SleepMin))
				}
			}
			return out, &ai.Source{Kind: ai.SourceProfile, Label: "Profile and goals"}, nil
		})
}

type toolDay struct {
	Date           string          `json:"date"`
	Today          string          `json:"today"`
	TodayIsPartial bool            `json:"todayIsPartial"`
	HasData        bool            `json:"hasData"`
	Recovery       *toolRecovery   `json:"recovery"`
	Sleep          *toolDaySleep   `json:"sleep"`
	Overnight      []toolOvernight `json:"overnight"`
	Activity       *toolActivity   `json:"activity"`
	CheckIn        *int            `json:"checkInFeeling1to5"`
}

type toolRecovery struct {
	Score         *int                            `json:"score"`
	Band          *string                         `json:"band"`
	Verdict       *string                         `json:"verdict"`
	Average30     *int                            `json:"averageOf30DaysBefore"`
	AverageDays   int                             `json:"daysInAverage"`
	PartScores    *store.StrapReadinessComponents `json:"partScores"`
	HoldingBack   []string                        `json:"holdingBack"`
	NightReadings []toolReading                   `json:"nightReadings"`
}

type toolReading struct {
	Name   string  `json:"name"`
	Effect *string `json:"effect"`
}

type toolDaySleep struct {
	Score *int    `json:"score"`
	Band  *string `json:"band"`
	*daySleepMins
	*daySleepText
	EfficiencyPct *int `json:"efficiencyPct"`
	Naps          int  `json:"naps"`
}

// asleepMins is the night only; shortOfTargetMins counts the naps too.
type daySleepMins struct {
	Asleep        *int `json:"asleepMins"`
	Deep          *int `json:"deepMins"`
	Rem           *int `json:"remMins"`
	Light         *int `json:"lightMins"`
	Awake         *int `json:"awakeMins"`
	InBed         *int `json:"inBedMins"`
	ShortOfTarget *int `json:"shortOfTargetMins"`
}

type daySleepText struct {
	AsleepWithNaps *string `json:"asleepWithNaps"`
	AsleepAtNight  *string `json:"asleepAtNight"`
	Deep           *string `json:"deep"`
	Rem            *string `json:"rem"`
	Light          *string `json:"light"`
	Awake          *string `json:"awake"`
	InBed          *string `json:"inBed"`
	ShortOfTarget  *string `json:"shortOfTargetWithNaps"`
}

type toolOvernight struct {
	Signal        string   `json:"signal"`
	Unit          string   `json:"unit"`
	Value         *float64 `json:"value"`
	UsualLow      *float64 `json:"usualLow"`
	UsualHigh     *float64 `json:"usualHigh"`
	Position      *string  `json:"position"`
	NightsInUsual int      `json:"nightsInUsual"`
}

type toolActivity struct {
	Steps               *int     `json:"steps"`
	StepsGoal           *int     `json:"stepsGoal"`
	Workouts            int      `json:"workouts"`
	DetectedActivities  int      `json:"detectedActivities"`
	WorkoutCaloriesKcal *int     `json:"workoutCaloriesKcal"`
	DayCaloriesKcal     *int     `json:"dayCaloriesKcal"`
	TrainingLoad        *float64 `json:"trainingLoad"`
	StressAvg           *float64 `json:"stressAvg"`
	AvgHrBpm            *float64 `json:"avgHrBpm"`
	Spo2AvgPct          *float64 `json:"spo2AvgPct"`
}

var overnightUnits = map[string]string{"hrv": "ms", "rhr": "bpm", "breath": "breaths/min", "temp": "°C against usual"}

type dayArgs struct {
	Date string `json:"date"`
}

func (t *aiTools) dayTool() ai.Tool {
	about := "Everything about one day: recovery score with its verdict (Push, Train, Easy or Rest) and what holds it back, " +
		"a sleep summary, overnight signals (HRV, resting heart rate, breathing, skin temperature) against the usual band, " +
		"steps, load, calories, stress and the check-in (1 poor to 5 great). Use it for \"how am I today\" or \"why is my recovery low\". " +
		"For several days use get_days. For bed times, wakes and sleep detail use get_night. " +
		"The night belongs to the day you wake up."
	if t.reader == forAsk {
		about += " asleepWithNaps is the night and the naps of that day together."
	}
	return readTool("get_day", about,
		[]toolParam{dateParam("date", "The day. Leave it out for today.").orLeaveOut()},
		func(ctx context.Context, args dayArgs) (any, *ai.Source, error) {
			day, err := t.dayOrToday("date", args.Date)
			if err != nil {
				return nil, nil, err
			}
			out, err := t.readDay(ctx, day)
			if err != nil {
				return nil, nil, err
			}
			return out, &ai.Source{
				Kind: ai.SourceDay, Label: "Day of " + dayLabel(day, t.today()), From: formatDay(day), To: formatDay(day),
			}, nil
		})
}

func (t *aiTools) readDay(ctx context.Context, day time.Time) (toolDay, error) {
	today := t.today()
	out := toolDay{Date: formatDay(day), Today: formatDay(today), TodayIsPartial: day.Equal(today), Overnight: []toolOvernight{}}
	days, err := t.metrics.dayMetrics(ctx, day, day)
	if err != nil {
		return out, err
	}
	normal, err := t.normal.forDay(ctx, day)
	if err != nil {
		return out, err
	}
	for _, signal := range normal.Signals {
		out.Overnight = append(out.Overnight, toolOvernight{
			Signal: signal.Label, Unit: overnightUnits[signal.ID], Value: signal.Today,
			UsualLow: signal.Low, UsualHigh: signal.High, NightsInUsual: signal.NightsCounted,
			Position: bandPosition(signal.Today, signal.Low, signal.High),
		})
	}
	checkIn, err := t.metrics.st.GetCheckIn(ctx, day)
	if err != nil {
		return out, err
	}
	if checkIn != nil {
		out.CheckIn = &checkIn.Score
	}
	if len(days) == 0 {
		return out, nil
	}
	goals, err := t.metrics.st.GetGoals(ctx)
	if err != nil {
		return out, err
	}
	row := days[0]
	out.HasData = true
	out.Recovery = &toolRecovery{
		Score: row.Readiness, Band: row.ReadinessBand, Verdict: row.Verdict,
		Average30: row.RecoveryBaseline.Average, AverageDays: row.RecoveryBaseline.NightsScored,
		HoldingBack: []string{}, NightReadings: []toolReading{},
	}
	if row.StrapReadiness != nil {
		out.Recovery.PartScores = &row.StrapReadiness.Components
		out.Recovery.HoldingBack = row.StrapReadiness.HoldingBack
	}
	for _, reading := range row.ReadinessComponents.Components {
		if reading.Effect != nil {
			out.Recovery.NightReadings = append(out.Recovery.NightReadings,
				toolReading{Name: reading.Name, Effect: reading.Effect})
		}
	}
	out.Sleep = &toolDaySleep{Score: row.SleepScore, EfficiencyPct: row.SleepEfficiencyPct, Naps: row.NapCount}
	if t.reader == forMCP {
		out.Sleep.daySleepMins = &daySleepMins{
			Asleep: row.SleepMins, Deep: row.SleepDeepMins, Rem: row.SleepRemMins, Light: row.SleepLightMins,
			Awake: row.SleepWakeMins, InBed: row.TimeInBedMins, ShortOfTarget: row.SleepDebtMin,
		}
	} else {
		out.Sleep.daySleepText = &daySleepText{
			AsleepWithNaps: durationOf(row.asleepWithNapsMins), AsleepAtNight: durationOf(row.SleepMins),
			Deep: durationOf(row.SleepDeepMins), Rem: durationOf(row.SleepRemMins), Light: durationOf(row.SleepLightMins),
			Awake: durationOf(row.SleepWakeMins), InBed: durationOf(row.TimeInBedMins),
			ShortOfTarget: durationOf(row.SleepDebtMin),
		}
	}
	if row.SleepScore != nil {
		out.Sleep.Band = new(sleepBand(*row.SleepScore))
	}
	out.Activity = &toolActivity{
		Steps: row.Steps, Workouts: row.WorkoutCount, DetectedActivities: row.AutoActivityCount,
		WorkoutCaloriesKcal: row.WorkoutCalories, DayCaloriesKcal: row.DayCaloriesKcal,
		TrainingLoad: row.TrainingLoad, StressAvg: row.StressAvg, AvgHrBpm: row.AvgHr, Spo2AvgPct: row.Spo2Avg,
	}
	if goals != nil {
		out.Activity.StepsGoal = new(int(goals.Steps))
	}
	return out, nil
}

func bandPosition(value, low, high *float64) *string {
	if value == nil || low == nil || high == nil {
		return nil
	}
	return new(compareBandSide(*value, *low, *high))
}

type toolSummary struct {
	Avg          toolNumber `json:"avg"`
	Min          toolNumber `json:"min"`
	MinDay       *string    `json:"minDay"`
	Max          toolNumber `json:"max"`
	MaxDay       *string    `json:"maxDay"`
	DaysWithData int        `json:"daysWithData"`
}

func summarize(metric aiMetric, from, to time.Time, values metricValues) toolSummary {
	var out toolSummary
	var avg, lowest, highest *float64
	sum := 0.0
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		key := formatDay(day)
		value := values(metric.id, key)
		if value == nil {
			continue
		}
		sum += *value
		out.DaysWithData++
		if lowest == nil || *value < *lowest {
			lowest, out.MinDay = value, &key
		}
		if highest == nil || *value > *highest {
			highest, out.MaxDay = value, &key
		}
	}
	if out.DaysWithData > 0 {
		avg = new(sum / float64(out.DaysWithData))
	}
	out.Avg, out.Min, out.Max = metric.number(avg), metric.number(lowest), metric.number(highest)
	return out
}

type toolDays struct {
	Today           string                 `json:"today"`
	From            string                 `json:"from"`
	To              string                 `json:"to"`
	DaysInRange     int                    `json:"daysInRange"`
	IncludesPartial bool                   `json:"includesPartialToday"`
	Summary         map[string]toolSummary `json:"summary"`
	Columns         []string               `json:"columns"`
	Rows            [][]any                `json:"rows"`
}

type daysArgs struct {
	Metrics []string `json:"metrics"`
	From    string   `json:"from"`
	To      string   `json:"to"`
}

func (t *aiTools) daysTool() ai.Tool {
	return readTool("get_days",
		"Chosen metrics for each day of a range of up to 92 days, oldest first, with the average, lowest, highest and "+
			"number of days with data already worked out. Use it for \"this week\" or \"last month\". null means not measured. "+
			"To compare two ranges use compare_periods. For a year use get_trend. "+
			"Today is still running, so its steps, calories, load and stress can grow.",
		[]toolParam{metricsParam(metricGuide()), dateParam("from", "First day."), dateParam("to", "Last day.")},
		func(ctx context.Context, args daysArgs) (any, *ai.Source, error) {
			metrics, err := t.metricsOf(args.Metrics)
			if err != nil {
				return nil, nil, err
			}
			from, to, err := t.dayRange("from", "to", args.From, args.To, maxToolDays)
			if err != nil {
				return nil, nil, err
			}
			values, err := t.values(ctx, from, to, metrics...)
			if err != nil {
				return nil, nil, err
			}
			today := t.today()
			out := toolDays{
				Today: formatDay(today), From: formatDay(from), To: formatDay(to), DaysInRange: daysInclusive(from, to),
				IncludesPartial: to.Equal(today), Summary: make(map[string]toolSummary, len(metrics)), Columns: []string{"day"},
			}
			for _, metric := range metrics {
				out.Columns = append(out.Columns, metric.key)
				out.Summary[metric.key] = summarize(metric, from, to, values)
			}
			for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
				key := formatDay(day)
				row := []any{key}
				for _, metric := range metrics {
					row = append(row, metric.number(values(metric.id, key)))
				}
				out.Rows = append(out.Rows, row)
			}
			return out, metricSource(ai.SourceMetric, metrics, from, to, rangeLabel(from, to, today)), nil
		})
}

type toolPeriod struct {
	From        string `json:"from"`
	To          string `json:"to"`
	DaysInRange int    `json:"daysInRange"`
}

type toolChange struct {
	Metric     string      `json:"metric"`
	Period     toolSummary `json:"period"`
	Comparison toolSummary `json:"comparison"`
	Change     toolNumber  `json:"avgChange"`
	ChangePct  *float64    `json:"avgChangePct"`
}

type toolComparison struct {
	Today           string       `json:"today"`
	Period          toolPeriod   `json:"period"`
	Comparison      toolPeriod   `json:"comparison"`
	IncludesPartial bool         `json:"includesPartialToday"`
	Metrics         []toolChange `json:"metrics"`
}

type comparePeriodsArgs struct {
	Metrics     []string `json:"metrics"`
	From        string   `json:"from"`
	To          string   `json:"to"`
	CompareFrom string   `json:"compareFrom"`
	CompareTo   string   `json:"compareTo"`
}

func (t *aiTools) comparePeriodsTool() ai.Tool {
	return readTool("compare_periods",
		"Compares the averages of two date ranges, such as this week with last week, each up to 366 days. For each metric it gives both "+
			"averages, avgChange (period minus comparison), avgChangePct and the days with data. Use it instead of working out "+
			"a change yourself. A side with few days with data is weak evidence. For the daily values use get_days.",
		[]toolParam{
			metricsParam("get_days explains each one."),
			dateParam("from", "First day of the period asked about."), dateParam("to", "Last day of the period asked about."),
			dateParam("compareFrom", "First day of the period to compare with."),
			dateParam("compareTo", "Last day of the period to compare with."),
		},
		func(ctx context.Context, args comparePeriodsArgs) (any, *ai.Source, error) {
			metrics, err := t.metricsOf(args.Metrics)
			if err != nil {
				return nil, nil, err
			}
			from, to, err := t.dayRange("from", "to", args.From, args.To, maxDailyRangeDays)
			if err != nil {
				return nil, nil, err
			}
			baseFrom, baseTo, err := t.dayRange("compareFrom", "compareTo", args.CompareFrom, args.CompareTo, maxDailyRangeDays)
			if err != nil {
				return nil, nil, err
			}
			values, err := t.values(ctx, from, to, metrics...)
			if err != nil {
				return nil, nil, err
			}
			baseValues, err := t.values(ctx, baseFrom, baseTo, metrics...)
			if err != nil {
				return nil, nil, err
			}
			today := t.today()
			out := toolComparison{
				Today:           formatDay(today),
				Period:          toolPeriod{formatDay(from), formatDay(to), daysInclusive(from, to)},
				Comparison:      toolPeriod{formatDay(baseFrom), formatDay(baseTo), daysInclusive(baseFrom, baseTo)},
				IncludesPartial: to.Equal(today) || baseTo.Equal(today),
			}
			for _, metric := range metrics {
				out.Metrics = append(out.Metrics, periodChange(metric,
					summarize(metric, from, to, values), summarize(metric, baseFrom, baseTo, baseValues)))
			}
			first, last := from, to
			if baseFrom.Before(first) {
				first = baseFrom
			}
			if baseTo.After(last) {
				last = baseTo
			}
			return out, metricSource(ai.SourceMetric, metrics, first, last,
				rangeLabel(from, to, today)+" and "+rangeLabel(baseFrom, baseTo, today)), nil
		})
}

// periodChange works on the rounded averages, so the shown numbers add up.
func periodChange(metric aiMetric, period, comparison toolSummary) toolChange {
	out := toolChange{Metric: metric.key, Period: period, Comparison: comparison}
	now, before := period.Avg.value, comparison.Avg.value
	if now == nil || before == nil {
		return out
	}
	change := *now - *before
	out.Change = metric.number(&change)
	// A share of a deviation from usual has no meaning.
	if *before != 0 && metric.id != "skinTempDeviationC" {
		out.ChangePct = new(roundOne(100 * change / math.Abs(*before)))
	}
	return out
}

type toolTrend struct {
	Today            string           `json:"today"`
	Metric           string           `json:"metric"`
	From             string           `json:"from"`
	To               string           `json:"to"`
	LastWeekPartial  bool             `json:"lastWeekIsPartial"`
	WeeksWithData    int              `json:"weeksWithData"`
	WeeksByBand      *yearTrendCounts `json:"weeksByBand,omitempty"`
	Columns          []string         `json:"columns"`
	WeeksOldestFirst [][]any          `json:"weeksOldestFirst"`
}

type trendArgs struct {
	Metric string `json:"metric"`
	To     string `json:"to"`
}

func (t *aiTools) trendTool() ai.Tool {
	return readTool("get_trend",
		"The long view of one metric: 52 weekly averages, Monday to Sunday, oldest first, each with its number of days with data. "+
			"Use it for \"over the last months\" or \"this year\". For readiness it also counts good, fair and low weeks. "+
			"For single days use get_days. For the exact change between two ranges use compare_periods.",
		[]toolParam{metricParam(), dateParam("to", "Last day of the 52 weeks. Leave it out for today.").orLeaveOut()},
		func(ctx context.Context, args trendArgs) (any, *ai.Source, error) {
			metric, err := t.metric(args.Metric)
			if err != nil {
				return nil, nil, err
			}
			end, err := t.dayOrToday("to", args.To)
			if err != nil {
				return nil, nil, err
			}
			from, to := yearTrendBounds(end)
			values, err := t.values(ctx, from, to, metric)
			if err != nil {
				return nil, nil, err
			}
			points, counts := buildYearTrend(from, to, values.of(metric.id), values.of("readiness"))
			slices.Reverse(points)
			today := t.today()
			out := toolTrend{
				Today: formatDay(today), Metric: metric.key, From: formatDay(from), To: formatDay(to),
				LastWeekPartial: to.Equal(today) || to.Weekday() != time.Sunday,
				Columns:         []string{"weekStart", "avg", "daysWithData"},
			}
			if metric.id == "readiness" {
				out.WeeksByBand = &counts
			}
			for _, point := range points {
				if point.DaysWithData > 0 {
					out.WeeksWithData++
				}
				out.WeeksOldestFirst = append(out.WeeksOldestFirst, []any{point.WeekStart, metric.number(point.Avg), point.DaysWithData})
			}
			return out, metricSource(ai.SourceTrend, []aiMetric{metric}, from, to, "52 weeks to "+dayLabel(to, today)), nil
		})
}

type toolUnusual struct {
	Today           string   `json:"today"`
	Metric          string   `json:"metric"`
	From            string   `json:"from"`
	To              string   `json:"to"`
	DaysInRange     int      `json:"daysInRange"`
	IncludesPartial bool     `json:"includesPartialToday"`
	DaysWithData    int      `json:"daysWithData"`
	DaysChecked     int      `json:"daysChecked"`
	Above           int      `json:"daysAbove"`
	Below           int      `json:"daysBelow"`
	Columns         []string `json:"columns"`
	UnusualDays     [][]any  `json:"unusualDays"`
}

type unusualArgs struct {
	Metric string `json:"metric"`
	From   string `json:"from"`
	To     string `json:"to"`
}

func (t *aiTools) unusualDaysTool() ai.Tool {
	return readTool("find_unusual_days",
		"Finds the days in a range of up to 92 days when one metric was above or below its usual band. The band is the middle half "+
			"of the 30 days before each day and needs 14 of them with data, so about half of ordinary days also fall outside it. "+
			"daysChecked counts the days that had a value and a band. Use it for \"which days stood out\". "+
			"For all signals of one day use get_day.",
		[]toolParam{metricParam(), dateParam("from", "First day."), dateParam("to", "Last day.")},
		func(ctx context.Context, args unusualArgs) (any, *ai.Source, error) {
			metric, err := t.metric(args.Metric)
			if err != nil {
				return nil, nil, err
			}
			from, to, err := t.dayRange("from", "to", args.From, args.To, maxToolDays)
			if err != nil {
				return nil, nil, err
			}
			values, err := t.values(ctx, from.AddDate(0, 0, -bandWindowDays), to, metric)
			if err != nil {
				return nil, nil, err
			}
			today := t.today()
			out := toolUnusual{
				Today: formatDay(today), Metric: metric.key, From: formatDay(from), To: formatDay(to),
				DaysInRange: daysInclusive(from, to), IncludesPartial: to.Equal(today),
				Columns: []string{"day", "value", "usualLow", "usualHigh", "side"}, UnusualDays: [][]any{},
			}
			for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
				value := values(metric.id, formatDay(day))
				if value == nil {
					continue
				}
				out.DaysWithData++
				low, high := bandBefore(day, values.of(metric.id))
				if low == nil {
					continue
				}
				out.DaysChecked++
				// Ask compares what it shows, so a value that reads the same as
				// its bound is not listed. MCP compares the exact numbers.
				at, floor, ceiling := value, low, high
				if t.reader == forAsk {
					at, floor, ceiling = metric.number(value).value, metric.number(low).value, metric.number(high).value
				}
				side := compareBandSide(*at, *floor, *ceiling)
				switch side {
				case "above":
					out.Above++
				case "below":
					out.Below++
				default:
					continue
				}
				out.UnusualDays = append(out.UnusualDays,
					[]any{formatDay(day), metric.number(value), metric.number(low), metric.number(high), side})
			}
			return out, metricSource(ai.SourceMetric, []aiMetric{metric}, from, to, rangeLabel(from, to, today)), nil
		})
}
