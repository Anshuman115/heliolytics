package api

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
)

type toolNight struct {
	Date  string `json:"date"`
	Today string `json:"today"`
	*nightTotal
	Sleep     *toolSleep     `json:"sleep"`
	Factors   []toolFactor   `json:"scoreFactors"`
	Vitals    *toolVitals    `json:"vitals"`
	Breathing *toolBreathing `json:"breathing"`
	Naps      []toolNap      `json:"naps"`
}

// nightTotal is for Ask only. A night can have several sessions, of which sleep
// describes the longest.
type nightTotal struct {
	AsleepAtNight  *string `json:"asleepAtNight"`
	AsleepWithNaps *string `json:"asleepWithNaps"`
}

type toolSleep struct {
	FellAsleep string  `json:"start"`
	WokeUp     string  `json:"end"`
	Score      *int    `json:"score"`
	Band       *string `json:"band"`
	*stageMins
	*stageText
	Efficiency *int       `json:"efficiencyPct"`
	WakeCount  *int       `json:"wakeCount"`
	Wakes      []toolWake `json:"wakes"`
}

type stageMins struct {
	Asleep int `json:"asleepMins"`
	Deep   int `json:"deepMins"`
	Rem    int `json:"remMins"`
	Light  int `json:"lightMins"`
	Awake  int `json:"awakeMins"`
}

type stageText struct {
	Asleep string `json:"asleep"`
	Deep   string `json:"deep"`
	Rem    string `json:"rem"`
	Light  string `json:"light"`
	Awake  string `json:"awake"`
}

type toolWake struct {
	At   string   `json:"at"`
	Mins *float64 `json:"mins,omitempty"`
	Time string   `json:"time,omitempty"`
}

type toolFactor struct {
	Factor string `json:"factor"`
	*factorMins
	*factorText
	Rating *string `json:"rating"`
}

type factorMins struct {
	Mins *int `json:"mins"`
	Need *int `json:"needMins,omitempty"`
}

type factorText struct {
	Time *string `json:"time"`
	Need *string `json:"need,omitempty"`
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
	Mins   *int   `json:"asleepMins,omitempty"`
	Asleep string `json:"asleep,omitempty"`
}

func istTime(at time.Time) string { return at.In(health.IST).Format("2006-01-02 15:04") }

func (t *aiTools) nightTool() ai.Tool {
	about := "One night in detail: start and end times (IST), time in each sleep stage, the sleep score with the factors behind it, " +
		"every wake with its time and length, HRV and lowest heart rate asleep, breathing disturbances per hour against the usual, and naps. " +
		"Use it for \"how did I sleep\" or \"why was my sleep score low\". The date is the day you woke up: last night is today's date. " +
		"sleep is null when no night was recorded. For sleep over many nights use get_days."
	if t.reader == forAsk {
		about += " sleep describes the longest session of the night. asleepAtNight adds every session of the night, " +
			"and asleepWithNaps adds the naps too: it answers \"how much did I sleep today\"."
	}
	return readTool("get_night", about,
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
	var atNight *int
	for _, sleep := range sleeps {
		if !sleep.Row.IsNap {
			if atNight == nil {
				atNight = new(int)
			}
			*atNight += sleep.Row.TotalMins
			continue
		}
		nap := toolNap{Start: istTime(sleep.Row.StartedAt), End: istTime(sleep.Row.EndedAt)}
		if t.reader == forMCP {
			nap.Mins = &sleep.Row.TotalMins
		} else {
			nap.Asleep = health.DurationText(sleep.Row.TotalMins)
		}
		out.Naps = append(out.Naps, nap)
	}
	if t.reader == forAsk {
		out.nightTotal = &nightTotal{AsleepAtNight: durationOf(atNight)}
		if total, ok := asleepByDay(sleeps)[out.Date]; ok {
			out.AsleepWithNaps = durationOf(&total)
		}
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
		Efficiency: sleepEfficiencyPct(night),
	}
	if t.reader == forMCP {
		out.Sleep.stageMins = &stageMins{
			Asleep: night.TotalMins, Deep: night.DeepMins, Rem: night.RemMins, Light: night.LightMins, Awake: night.WakeMins,
		}
	} else {
		out.Sleep.stageText = &stageText{
			Asleep: health.DurationText(night.TotalMins), Deep: health.DurationText(night.DeepMins),
			Rem: health.DurationText(night.RemMins), Light: health.DurationText(night.LightMins),
			Awake: health.DurationText(night.WakeMins),
		}
	}
	if len(night.Stages) > 0 && !night.StagesTruncated {
		out.Sleep.Wakes = []toolWake{}
		for _, wake := range wakesOf(night.Stages) {
			item, length := toolWake{At: clockIST(wake.Start)}, wake.End.Sub(wake.Start)
			if t.reader == forMCP {
				item.Mins = new(roundOne(length.Minutes()))
			} else {
				item.Time = health.SecondsText(int(length.Round(time.Second) / time.Second))
			}
			out.Sleep.Wakes = append(out.Sleep.Wakes, item)
		}
		out.Sleep.WakeCount = new(len(out.Sleep.Wakes))
	}
	for _, factor := range score.Factors {
		item := toolFactor{Factor: factor.Key, Rating: factor.Rating}
		if t.reader == forMCP {
			item.factorMins = &factorMins{Mins: factor.Value, Need: factor.Need}
		} else {
			item.factorText = &factorText{Time: durationOf(factor.Value), Need: durationOf(factor.Need)}
		}
		out.Factors = append(out.Factors, item)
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
