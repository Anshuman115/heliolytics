package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	maxToolResult   = 12 << 10
	maxToolDays     = 92
	maxToolMetrics  = 8
	maxToolWorkouts = 60
)

// aiTools reads for a model what the screens show, from the same functions.
type aiTools struct {
	metrics *metricsHandler
	normal  *yourNormalHandler
}

func newAITools(metrics *metricsHandler, normal *yourNormalHandler) []ai.Tool {
	t := &aiTools{metrics: metrics, normal: normal}
	return []ai.Tool{
		t.profileTool(), t.dayTool(), t.nightTool(), t.temperatureTool(), t.daysTool(), t.comparePeriodsTool(),
		t.trendTool(), t.unusualDaysTool(), t.workoutsTool(), t.workoutTool(),
	}
}

type toolParam struct {
	name     string
	schema   map[string]any
	optional bool
}

func dateParam(name, about string) toolParam {
	return toolParam{name: name, schema: map[string]any{
		"type": "string", "description": about + " Format YYYY-MM-DD, an IST calendar day, not after today.",
	}}
}

func (p toolParam) orLeaveOut() toolParam {
	p.optional = true
	return p
}

// readTool builds a tool from its typed function. It decodes strictly and
// refuses a result too large for a small model.
func readTool[T any](name, description string, params []toolParam,
	run func(context.Context, T) (any, *ai.Source, error)) ai.Tool {
	properties := make(map[string]any, len(params))
	names := make([]string, 0, len(params))
	required := make([]string, 0, len(params))
	for _, param := range params {
		properties[param.name] = param.schema
		names = append(names, param.name)
		if !param.optional {
			required = append(required, param.name)
		}
	}
	return ai.Tool{
		ToolSpec: ai.ToolSpec{Name: name, Description: description, Schema: map[string]any{
			"type": "object", "properties": properties, "required": required, "additionalProperties": false,
		}},
		Run: func(ctx context.Context, raw json.RawMessage) (ai.Output, error) {
			args, err := decodeToolArgs[T](raw, names)
			if err != nil {
				return ai.Output{}, err
			}
			value, source, err := run(ctx, args)
			if err != nil {
				return ai.Output{}, err
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return ai.Output{}, err
			}
			if len(encoded) > maxToolResult {
				return ai.Output{}, inputError("The result is too large. Ask for fewer days or fewer metrics.")
			}
			return ai.Output{Value: json.RawMessage(encoded), Source: source}, nil
		},
	}
}

// inputError makes a text for the model. It is also logged, so it never repeats
// an argument or a health value.
func inputError(format string, args ...any) error {
	return &ai.InputError{Reason: fmt.Sprintf(format, args...)}
}

func decodeToolArgs[T any](raw json.RawMessage, names []string) (T, error) {
	var args T
	if len(bytes.TrimSpace(raw)) == 0 {
		return args, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&args)
	if err == nil {
		if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
			return args, inputError("The arguments must be one JSON object.")
		}
		return args, nil
	}
	var wrongType *json.UnmarshalTypeError
	if errors.As(err, &wrongType) {
		if wrongType.Field == "" {
			return args, inputError("The arguments must be one JSON object.")
		}
		want := "text"
		switch wrongType.Type.Kind() {
		case reflect.Slice:
			want = "a list of texts"
		case reflect.Bool:
			want = "true or false"
		}
		return args, inputError("%s must be %s.", wrongType.Field, want)
	}
	if strings.HasPrefix(err.Error(), "json: unknown field ") {
		if len(names) == 0 {
			return args, inputError("This tool takes no arguments.")
		}
		return args, inputError("There is an unknown argument. Use only: %s.", strings.Join(names, ", "))
	}
	return args, inputError("The arguments are not valid JSON.")
}

func (t *aiTools) today() time.Time { return health.DayOf(t.metrics.now()) }

// day reads one date argument.
func (t *aiTools) day(name, text string) (time.Time, error) {
	today := t.today()
	if text == "" {
		return time.Time{}, inputError("%s is missing. Give a date as YYYY-MM-DD. Today is %s.", name, formatDay(today))
	}
	day, err := health.ParseDay(text)
	if err != nil {
		return time.Time{}, inputError("%s must be a real date as YYYY-MM-DD. Today is %s.", name, formatDay(today))
	}
	if day.After(today) {
		return time.Time{}, inputError("%s is in the future. Today is %s in IST, so use that day or an earlier one.",
			name, formatDay(today))
	}
	return day, nil
}

func (t *aiTools) dayOrToday(name, text string) (time.Time, error) {
	if text == "" {
		return t.today(), nil
	}
	return t.day(name, text)
}

func (t *aiTools) dayRange(fromName, toName, fromText, toText string, maxDays int) (from, to time.Time, err error) {
	if from, err = t.day(fromName, fromText); err != nil {
		return from, to, err
	}
	if to, err = t.day(toName, toText); err != nil {
		return from, to, err
	}
	if from.After(to) {
		return from, to, inputError("%s is after %s. Swap the two dates.", fromName, toName)
	}
	if daysInclusive(from, to) > maxDays {
		return from, to, inputError("%s to %s is too long. The most is %d days. Use a shorter range.",
			fromName, toName, maxDays)
	}
	return from, to, nil
}

// aiMetric is one daily number. key is its name in a result, with the unit.
type aiMetric struct {
	id    string
	key   string
	label string
	about string
	round func(*float64) *float64
}

// The ids are those of the trend route, then the keys of a day row.
var aiMetrics = []aiMetric{
	{"readiness", "readiness", "Recovery", "recovery score, 0 to 100, higher is better", round1},
	{"sleepScore", "sleepScore", "Sleep score", "sleep score, 0 to 100, higher is better", round1},
	{"hrv", "hrvMs", "HRV", "heart rate variability asleep (RMSSD), ms", round1},
	{"restingHr", "restingHrBpm", "Resting heart rate", "resting heart rate, bpm", round1},
	{"stressAvg", "stressAvg", "Stress", "average stress of the day, 0 to 100, lower is calmer", round1},
	{"steps", "steps", "Steps", "steps in the day", round1},
	{"regularity", "regularity", "Sleep regularity", "how regular sleep times are, 0 to 100", round1},
	{"sleepMins", "asleepAtNight", "Time asleep", "time asleep at night, without naps", wholeMins},
	{"sleepDeepMins", "deepSleep", "Deep sleep", "time in deep sleep", wholeMins},
	{"sleepRemMins", "remSleep", "REM sleep", "time in REM sleep", wholeMins},
	{"timeInBedMins", "timeInBed", "Time in bed", "time in bed", wholeMins},
	{"sleepEfficiencyPct", "sleepEfficiencyPct", "Sleep efficiency", "share of time in bed spent asleep, %", round1},
	{"respRate", "respRatePerMin", "Breathing rate", "breaths per minute asleep", round1},
	{"spo2Avg", "spo2AvgPct", "Blood oxygen", "average blood oxygen, %", round1},
	{"skinTempDeviationC", "skinTempDeviationC", "Skin temperature", "night skin temperature against the usual, °C, 0 is usual; get_temperature has the exact °C", round2},
	{"avgHr", "avgHrBpm", "Average heart rate", "average heart rate of the day, bpm", round1},
	{"trainingLoad", "trainingLoad", "Training load", "training load of the day, no unit", round1},
	{metricDayCalories, metricDayCalories, "Calories", "all energy used in the day, kcal", round1},
}

const metricDayCalories = "dayCaloriesKcal"

// toolNumber is one value of a metric as the model reads it. Minutes become
// text, because a model repeats "377" but must not work out 6 h 17 min.
type toolNumber struct {
	value   *float64
	minutes bool
}

func (n toolNumber) MarshalJSON() ([]byte, error) {
	if n.value != nil && n.minutes {
		return json.Marshal(health.DurationText(int(*n.value)))
	}
	return json.Marshal(n.value)
}

func (m aiMetric) number(value *float64) toolNumber {
	return toolNumber{value: m.round(value), minutes: strings.HasSuffix(m.id, "Mins")}
}

func wholeMins(v *float64) *float64 {
	if v == nil {
		return nil
	}
	return new(math.Round(*v))
}

func durationOf(mins *int) *string {
	if mins == nil {
		return nil
	}
	return new(health.DurationText(*mins))
}

func metricIDs() []string {
	ids := make([]string, len(aiMetrics))
	for i, metric := range aiMetrics {
		ids[i] = metric.id
	}
	return ids
}

func metricGuide() string {
	lines := make([]string, len(aiMetrics))
	for i, metric := range aiMetrics {
		lines[i] = metric.id + ": " + metric.about
	}
	return strings.Join(lines, "; ") + "."
}

func metricParam() toolParam {
	return toolParam{name: "metric", schema: map[string]any{
		"type": "string", "enum": metricIDs(), "description": "The metric. get_days explains each one.",
	}}
}

func metricsParam(about string) toolParam {
	return toolParam{name: "metrics", schema: map[string]any{
		"type": "array", "items": map[string]any{"type": "string", "enum": metricIDs()},
		"minItems": 1, "maxItems": maxToolMetrics,
		"description": fmt.Sprintf("1 to %d metrics. %s", maxToolMetrics, about),
	}}
}

func metricOf(id string) (aiMetric, error) {
	at := slices.IndexFunc(aiMetrics, func(metric aiMetric) bool { return metric.id == id })
	if at < 0 {
		return aiMetric{}, inputError("Unknown metric. Use one of: %s.", strings.Join(metricIDs(), ", "))
	}
	return aiMetrics[at], nil
}

func metricsOf(ids []string) ([]aiMetric, error) {
	if len(ids) == 0 || len(ids) > maxToolMetrics {
		return nil, inputError("metrics must name 1 to %d metrics.", maxToolMetrics)
	}
	out := make([]aiMetric, len(ids))
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			return nil, inputError("metrics names one metric twice. Name each metric once.")
		}
		metric, err := metricOf(id)
		if err != nil {
			return nil, err
		}
		out[i] = metric
	}
	return out, nil
}

type metricValues func(id, dayKey string) *float64

func (v metricValues) of(id string) func(string) *float64 {
	return func(dayKey string) *float64 { return v(id, dayKey) }
}

func (t *aiTools) values(ctx context.Context, from, to time.Time, metrics ...aiMetric) (metricValues, error) {
	ids := make([]string, len(metrics))
	for i, metric := range metrics {
		ids[i] = metric.id
	}
	byDay, nightly, err := t.metrics.loadMetricDays(ctx, from, to, t.today(), ids...)
	if err != nil {
		return nil, err
	}
	kcal := map[string]int{}
	if slices.Contains(ids, metricDayCalories) {
		days, err := t.metrics.st.ListDailyEnergy(ctx, formatDay(from), formatDay(to))
		if err != nil {
			return nil, err
		}
		for _, day := range days {
			kcal[day.DayKey] = day.TotalKcal
		}
	}
	return func(id, dayKey string) *float64 {
		if id != metricDayCalories {
			return metricDayValue(id, dayKey, byDay, nightly)
		}
		if total, ok := kcal[dayKey]; ok {
			return new(float64(total))
		}
		return nil
	}, nil
}

func dayLabel(day, today time.Time) string {
	if day.Year() == today.Year() {
		return day.Format("2 Jan")
	}
	return day.Format("2 Jan 2006")
}

func rangeLabel(from, to, today time.Time) string {
	switch {
	case from.Equal(to):
		return dayLabel(to, today)
	case from.Year() != to.Year():
		return from.Format("2 Jan 2006") + " to " + to.Format("2 Jan 2006")
	case from.Month() == to.Month():
		return from.Format("2") + " to " + dayLabel(to, today)
	}
	return from.Format("2 Jan") + " to " + dayLabel(to, today)
}

func metricsLabel(metrics []aiMetric) string {
	label := metrics[0].label
	switch len(metrics) {
	case 1:
		return label
	case 2:
		return label + " and " + metrics[1].label
	}
	return fmt.Sprintf("%s and %d more", label, len(metrics)-1)
}

func metricSource(kind string, metrics []aiMetric, from, to time.Time, label string) *ai.Source {
	return &ai.Source{
		Kind: kind, Label: metricsLabel(metrics) + ", " + label, Metric: metrics[0].id,
		From: formatDay(from), To: formatDay(to),
	}
}
