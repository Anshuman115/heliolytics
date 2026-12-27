package api

import (
	"context"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// A reading this far from the asked time does not answer for that time.
const maxTempReadingAway = 30 * time.Minute

type toolTemperature struct {
	Date           string         `json:"date"`
	Today          string         `json:"today"`
	TodayIsPartial bool           `json:"todayIsPartial"`
	MeasuredAt     string         `json:"measuredAt"`
	Readings       int            `json:"readings"`
	AskedTime      *toolTempAsked `json:"askedTime,omitempty"`
	Avg            *float64       `json:"avgC"`
	Lowest         *toolTemp      `json:"lowest"`
	Highest        *toolTemp      `json:"highest"`
	Latest         *toolTemp      `json:"latest"`
	NightAvg       *float64       `json:"nightAvgC"`
	NightVsUsual   *float64       `json:"nightAgainstUsualC"`
	Columns        []string       `json:"columns"`
	Hours          [][]any        `json:"hours"`
}

type toolTemp struct {
	At      string  `json:"at"`
	Celsius float64 `json:"celsius"`
}

type toolTempAsked struct {
	Time     string    `json:"time"`
	Nearest  *toolTemp `json:"nearestReading"`
	MinsAway *int      `json:"minsAway"`
}

type temperatureArgs struct {
	Date string `json:"date"`
	Time string `json:"time"`
}

func (t *aiTools) temperatureTool() ai.Tool {
	return readTool("get_temperature",
		"The exact skin temperature in °C, measured every minute at the wrist. Use it for \"what was my temperature at 3 pm\" or "+
			"\"what is my temperature\": give the time to get the reading at that minute. Also gives the lowest, highest and latest reading "+
			"of the day, the average of each hour and the average of the night. "+
			"It is skin temperature, which moves with the room and bedding: say so, and never call it body temperature or judge a fever by it. "+
			"There are no readings while the strap is off. For the night against the usual over many days use get_days with skinTempDeviationC.",
		[]toolParam{
			dateParam("date", "The day. Leave it out for today.").orLeaveOut(),
			{name: "time", optional: true, schema: map[string]any{
				"type": "string", "description": "A time of that day in IST, 24-hour HH:MM, such as 15:00. Leave it out for the whole day.",
			}},
		},
		func(ctx context.Context, args temperatureArgs) (any, *ai.Source, error) {
			day, err := t.dayOrToday("date", args.Date)
			if err != nil {
				return nil, nil, err
			}
			minute, ok := clockMinutes(args.Time)
			if args.Time != "" && !ok {
				return nil, nil, inputError("time must be a 24-hour time as HH:MM, such as 15:00.")
			}
			out, err := t.readTemperature(ctx, day)
			if err != nil {
				return nil, nil, err
			}
			if args.Time != "" {
				out.answer.AskedTime = askedTemp(out.samples, args.Time, minute)
			}
			metric, err := metricOf("skinTempDeviationC")
			if err != nil {
				return nil, nil, err
			}
			return out.answer, metricSource(ai.SourceMetric, []aiMetric{metric}, day, day, dayLabel(day, t.today())), nil
		})
}

type tempSample struct {
	at      time.Time
	celsius float64
}

func (s tempSample) reading() *toolTemp { return &toolTemp{At: clockIST(s.at), Celsius: s.celsius} }

type temperatureDay struct {
	answer  toolTemperature
	samples []tempSample
}

func (t *aiTools) readTemperature(ctx context.Context, day time.Time) (temperatureDay, error) {
	key, today := formatDay(day), t.today()
	out := temperatureDay{answer: toolTemperature{
		Date: key, Today: formatDay(today), TodayIsPartial: day.Equal(today), MeasuredAt: "skin of the wrist, not body temperature",
		Columns: []string{"hour", "avgC", "lowestC", "highestC", "readings"}, Hours: [][]any{},
	}}
	rows, err := t.metrics.st.ListDays(ctx, key, key)
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		out.answer.NightAvg, out.answer.NightVsUsual = round2(row.SkinTempNightC), round2(row.SkinTempDeviationC)
	}
	days, err := t.metrics.st.ListTemperatureCompact(ctx, key, key)
	if err != nil {
		return out, err
	}
	out.samples = tempSamples(days)
	if len(out.samples) == 0 {
		return out, nil
	}
	low, high, avg := tempRange(out.samples)
	out.answer.Readings, out.answer.Avg = len(out.samples), avg
	out.answer.Lowest, out.answer.Highest = low.reading(), high.reading()
	out.answer.Latest = out.samples[len(out.samples)-1].reading()
	for start := 0; start < len(out.samples); {
		hour := clockMinute(out.samples[start].at) / 60
		end := start
		for end < len(out.samples) && clockMinute(out.samples[end].at)/60 == hour {
			end++
		}
		low, high, avg := tempRange(out.samples[start:end])
		out.answer.Hours = append(out.answer.Hours, []any{formatClock(hour * 60), avg, low.celsius, high.celsius, end - start})
		start = end
	}
	return out, nil
}

func tempSamples(days []store.CompactDay) []tempSample {
	var out []tempSample
	for _, day := range days {
		for i, offset := range day.Offsets {
			out = append(out, tempSample{day.StartTime.Add(time.Duration(offset) * time.Second), day.Values[i]})
		}
	}
	return out
}

func tempRange(samples []tempSample) (low, high tempSample, avg *float64) {
	low, high = samples[0], samples[0]
	var sum float64
	for _, sample := range samples {
		if sample.celsius < low.celsius {
			low = sample
		}
		if sample.celsius > high.celsius {
			high = sample
		}
		sum += sample.celsius
	}
	return low, high, round2(new(sum / float64(len(samples))))
}

func askedTemp(samples []tempSample, text string, minute int) *toolTempAsked {
	out := &toolTempAsked{Time: text}
	away := func(s tempSample) int { return max(clockMinute(s.at)-minute, minute-clockMinute(s.at)) }
	if len(samples) == 0 {
		return out
	}
	nearest := slices.MinFunc(samples, func(a, b tempSample) int { return away(a) - away(b) })
	if mins := away(nearest); mins <= int(maxTempReadingAway/time.Minute) {
		out.Nearest, out.MinsAway = nearest.reading(), &mins
	}
	return out
}
