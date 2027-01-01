package api

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
)

type toolNight struct {
	Date           string         `json:"date"`
	Today          string         `json:"today"`
	AsleepWithNaps *string        `json:"asleepWithNaps"`
	Sleep          *toolSleep     `json:"sleep"`
	Factors        []toolFactor   `json:"scoreFactors"`
	Vitals         *toolVitals    `json:"vitals"`
	Breathing      *toolBreathing `json:"breathing"`
	Naps           []toolNap      `json:"naps"`
}

type toolSleep struct {
	FellAsleep string     `json:"start"`
	WokeUp     string     `json:"end"`
	Score      *int       `json:"score"`
	Band       *string    `json:"band"`
	Asleep     string     `json:"asleep"`
	Deep       string     `json:"deep"`
	Rem        string     `json:"rem"`
	Light      string     `json:"light"`
	Awake      string     `json:"awake"`
	Efficiency *int       `json:"efficiencyPct"`
	WakeCount  *int       `json:"wakeCount"`
	Wakes      []toolWake `json:"wakes"`
}

type toolWake struct {
	At   string  `json:"at"`
	Mins float64 `json:"mins"`
}

type toolFactor struct {
	Factor string  `json:"factor"`
	Time   *string `json:"time"`
	Need   *string `json:"need,omitempty"`
	Rating *string `json:"rating"`
}

type toolVitals struct {
	HrvMs         *float64 `json:"hrvMs"`
	AvgHrBpm      *int     `json:"avgHrAsleepBpm"`
	LowestHrBpm   *int     `json:"lowestHrBpm"`
	LowestHrClock *string  `json:"lowestHrAt"`
}

type toolBreathing struct {
	PerHour   *float64 `json:"disturbancesPerHour"`
	UsualLow  *float64 `json:"usualLow"`
	UsualHigh *float64 `json:"usualHigh"`
	Position  *string  `json:"position"`
	Missing   *string  `json:"missingBecause"`
}

type toolNap struct {
	Start  string `json:"start"`
	End    string `json:"end"`
	Asleep string `json:"asleep"`
}

func istTime(at time.Time) string { return at.In(health.IST).Format("2006-01-02 15:04") }

func (t *aiTools) nightTool() ai.Tool {
	return readTool("get_night",
		"One night in detail: start and end times (IST), time in each sleep stage, the sleep score with the factors behind it, "+
			"every wake with its time and minutes, HRV and lowest heart rate asleep, breathing disturbances per hour against the usual, and naps. "+
			"Use it for \"how did I sleep\" or \"why was my sleep score low\". asleepWithNaps is the night and the naps of that day together: "+
			"it answers \"how much did I sleep today\". The date is the day you woke up: last night is today's date. "+
			"sleep is null when no night was recorded. For sleep over many nights use get_days.",
		[]toolParam{dateParam("date", "The day the night ended. Leave it out for last night.").orLeaveOut()},
		func(ctx context.Context, args dayArgs) (any, *ai.Source, error) {
			day, err := t.dayOrToday("date", args.Date)
			if err != nil {
				return nil, nil, err
			}
			out, err := t.readNight(ctx, day)
			if err != nil {
				return nil, nil, err
			}
			return out, &ai.Source{
				Kind: ai.SourceNight, Label: "Night of " + dayLabel(day, t.today()), From: formatDay(day), To: formatDay(day),
			}, nil
		})
}

func (t *aiTools) readNight(ctx context.Context, day time.Time) (toolNight, error) {
	out := toolNight{Date: formatDay(day), Today: formatDay(t.today()), Factors: []toolFactor{}, Naps: []toolNap{}}
	sleeps, err := t.metrics.st.ListSleep(ctx, formatDay(day), formatDay(day))
	if err != nil {
		return out, err
	}
	asleep := 0
	for _, sleep := range sleeps {
		asleep += sleep.Row.TotalMins
		if sleep.Row.IsNap {
			out.Naps = append(out.Naps, toolNap{
				Start: istTime(sleep.Row.StartedAt), End: istTime(sleep.Row.EndedAt), Asleep: health.DurationText(sleep.Row.TotalMins),
			})
		}
	}
	if len(sleeps) > 0 {
		out.AsleepWithNaps = new(health.DurationText(asleep))
	}
	main := mainSleepMetric(sleeps)
	if main == nil {
		return out, nil
	}
	night := main.Row
	score, err := t.metrics.sleepScoreDay(ctx, day)
	if err != nil {
		return out, err
	}
	vitals, err := t.metrics.nightVitalsDay(ctx, day)
	if err != nil {
		return out, err
	}
	breathing, err := t.metrics.breathingDay(ctx, day)
	if err != nil {
		return out, err
	}
	out.Sleep = &toolSleep{
		FellAsleep: istTime(night.StartedAt), WokeUp: istTime(night.EndedAt), Score: score.Score, Band: score.Band,
		Asleep: health.DurationText(night.TotalMins), Deep: health.DurationText(night.DeepMins),
		Rem: health.DurationText(night.RemMins), Light: health.DurationText(night.LightMins),
		Awake: health.DurationText(night.WakeMins), Efficiency: sleepEfficiencyPct(night),
	}
	if len(night.Stages) > 0 && !night.StagesTruncated {
		out.Sleep.Wakes = []toolWake{}
		for _, wake := range wakesOf(night.Stages) {
			out.Sleep.Wakes = append(out.Sleep.Wakes, toolWake{
				At: clockIST(wake.Start), Mins: roundOne(wake.End.Sub(wake.Start).Minutes()),
			})
		}
		out.Sleep.WakeCount = new(len(out.Sleep.Wakes))
	}
	for _, factor := range score.Factors {
		out.Factors = append(out.Factors, toolFactor{
			Factor: factor.Key, Time: durationOf(factor.Value), Need: durationOf(factor.Need), Rating: factor.Rating,
		})
	}
	out.Vitals = &toolVitals{HrvMs: vitals.Hrv, AvgHrBpm: vitals.HrAvgAsleep, LowestHrBpm: vitals.HrMin}
	if vitals.HrMinAt != nil {
		at, err := time.Parse(time.RFC3339, *vitals.HrMinAt)
		if err != nil {
			return out, err
		}
		out.Vitals.LowestHrClock = new(clockIST(at))
	}
	out.Breathing = &toolBreathing{PerHour: breathing.PerHour, Missing: breathing.Reason}
	if breathing.Band != nil {
		out.Breathing.UsualLow, out.Breathing.UsualHigh = breathing.Band.Low, breathing.Band.High
		out.Breathing.Position = bandPosition(breathing.PerHour, breathing.Band.Low, breathing.Band.High)
	}
	return out, nil
}
