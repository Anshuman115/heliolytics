package api

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/activitydetail"
	"github.com/Anshuman115/heliolytics/internal/ai"
	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

type toolSportTotal struct {
	Sport        string   `json:"sport"`
	Count        int      `json:"count"`
	DurationMins *float64 `json:"durationMins,omitempty"`
	Duration     string   `json:"duration,omitempty"`
	DistanceKm   *float64 `json:"distanceKm"`
	CaloriesKcal *int     `json:"caloriesKcal"`
	seconds      int
	meters       float64
}

type toolWorkouts struct {
	Today             string           `json:"today"`
	From              string           `json:"from"`
	To                string           `json:"to"`
	Count             int              `json:"count"`
	DetectedNotListed int              `json:"detectedNotListed"`
	Totals            []toolSportTotal `json:"totalsBySport"`
	Columns           []string         `json:"columns"`
	Workouts          [][]any          `json:"workouts"`
}

type workoutsArgs struct {
	From            string `json:"from"`
	To              string `json:"to"`
	Sport           string `json:"sport"`
	IncludeDetected bool   `json:"includeDetected"`
}

func (t *aiTools) workoutsTool() ai.Tool {
	durationColumn := "durationMins"
	if t.reader == forAsk {
		durationColumn = "duration"
	}
	return readTool("list_workouts",
		"Workouts in a date range, oldest first: id, IST day and start time, sport, duration, distance, heart rate, calories, training load, and "+
			"loadVsUsual (1 is the owner's usual load). It also gives the count and totals for each sport, so do not add them up yourself. "+
			"At most 60 workouts and 366 days. For zones, splits and recovery of one workout pass its id to get_workout.",
		[]toolParam{
			dateParam("from", "First day."), dateParam("to", "Last day."),
			{name: "sport", optional: true, schema: map[string]any{
				"type": "string", "description": "Only sports with this word in the name, such as run, walk or cycling. Leave it out for all.",
			}},
			{name: "includeDetected", optional: true, schema: map[string]any{
				"type": "boolean", "description": "Also list walks and runs the strap noticed by itself. Normally false.",
			}},
		},
		func(ctx context.Context, args workoutsArgs) (any, *ai.Source, error) {
			from, to, err := t.dayRange("from", "to", args.From, args.To, maxDailyRangeDays)
			if err != nil {
				return nil, nil, err
			}
			out := toolWorkouts{
				Today: formatDay(t.today()), From: formatDay(from), To: formatDay(to),
				Columns: []string{"id", "day", "start", "sport", durationColumn, "distanceKm", "avgHrBpm", "maxHrBpm",
					"caloriesKcal", "trainingLoad", "loadVsUsual"},
				Totals: []toolSportTotal{}, Workouts: [][]any{},
			}
			wanted := strings.ToLower(strings.TrimSpace(args.Sport))
			workouts, err := t.metrics.activitiesBetween(ctx, from, to, func(row store.ActivityMetric) bool {
				if !strings.Contains(strings.ToLower(sportLabel(row.SportID, activityOf(row).SportName)), wanted) {
					return false
				}
				if row.Row.Kind == health.KindAuto && !args.IncludeDetected {
					out.DetectedNotListed++
					return false
				}
				return true
			})
			if err != nil {
				return nil, nil, err
			}
			if len(workouts) > maxToolWorkouts {
				return nil, nil, inputError("This range has more than %d workouts. Use a shorter range or name a sport.",
					maxToolWorkouts)
			}
			out.Count = len(workouts)
			for _, workout := range workouts {
				start, err := time.Parse(time.RFC3339, workout.StartedAt)
				if err != nil {
					return nil, nil, err
				}
				sport := sportLabel(workout.SportID, workout.SportName)
				out.Totals = addToTotals(out.Totals, sport, workout)
				var duration any
				if t.reader == forMCP {
					duration = minutesOf(workout.DurationSec)
				} else {
					duration = health.SecondsText(workout.DurationSec)
				}
				out.Workouts = append(out.Workouts, []any{
					workout.ID, workout.DayKey, clockIST(start), sport, duration, kilometres(workout.DistanceM),
					workout.AvgHr, workout.MaxHr, workout.Calories, workout.TrainingLoad, workout.LoadVsUsual,
				})
			}
			for i := range out.Totals {
				if total := &out.Totals[i]; t.reader == forMCP {
					total.DurationMins = new(minutesOf(total.seconds))
				} else {
					total.Duration = health.SecondsText(total.seconds)
				}
			}
			slices.SortStableFunc(out.Totals, func(a, b toolSportTotal) int { return cmp.Compare(b.Count, a.Count) })
			return out, &ai.Source{
				Kind: ai.SourceWorkouts, Label: "Workouts, " + rangeLabel(from, to, t.today()),
				From: formatDay(from), To: formatDay(to),
			}, nil
		})
}

func addToTotals(totals []toolSportTotal, sport string, workout activity) []toolSportTotal {
	at := slices.IndexFunc(totals, func(total toolSportTotal) bool { return total.Sport == sport })
	if at < 0 {
		at = len(totals)
		totals = append(totals, toolSportTotal{Sport: sport})
	}
	total := &totals[at]
	total.Count++
	total.seconds += workout.DurationSec
	if workout.DistanceM != nil {
		total.meters += *workout.DistanceM
		total.DistanceKm = kilometres(&total.meters)
	}
	if workout.Calories != nil {
		if total.CaloriesKcal == nil {
			total.CaloriesKcal = new(int)
		}
		*total.CaloriesKcal += *workout.Calories
	}
	return totals
}

func minutesOf(seconds int) float64 { return roundOne(float64(seconds) / 60) }

func kilometres(meters *float64) *float64 {
	if meters == nil {
		return nil
	}
	return round2(new(*meters / 1000))
}

// sportLabel turns an app sport id such as trail_run into words. The strap's
// workouts have a name instead.
func sportLabel(id *string, name string) string {
	if id == nil || *id == "" {
		return name
	}
	words := strings.ReplaceAll(*id, "_", " ")
	return strings.ToUpper(words[:1]) + words[1:]
}

type toolWorkout struct {
	ID       string `json:"id"`
	Sport    string `json:"sport"`
	Day      string `json:"day"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Detected bool   `json:"detectedByStrap"`
	*workoutNumbers
	*workoutText
	DistanceKm      *float64           `json:"distanceKm"`
	Steps           *int               `json:"steps"`
	CaloriesKcal    *int               `json:"caloriesKcal"`
	CaloriesGuessed bool               `json:"caloriesEstimated"`
	AvgHrBpm        *int               `json:"avgHrBpm"`
	MaxHrBpm        *int               `json:"maxHrBpm"`
	MinHrBpm        *int               `json:"minHrBpm"`
	TrainingLoad    *float64           `json:"trainingLoad"`
	UsualLoad       *float64           `json:"usualTrainingLoad"`
	TrainingEffect  *float64           `json:"trainingEffect0to5"`
	RecoveryHours   *int               `json:"recoveryHours"`
	HrDropBpm       *int               `json:"hrDropAfterBpm"`
	Previous        *toolWorkoutChange `json:"comparedWithPrevious"`
}

type workoutNumbers struct {
	DurationMins float64         `json:"durationMins"`
	PaceSecPerKm *int            `json:"avgPaceSecPerKm"`
	ZoneMins     map[int]float64 `json:"minsInHrZone"`
	SplitSecs    []int           `json:"secsPerKm"`
}

type workoutText struct {
	Duration   string         `json:"duration"`
	PacePerKm  *string        `json:"avgPacePerKm"`
	ZoneTimes  map[int]string `json:"timeInHrZone"`
	SplitTimes []string       `json:"timePerKm"`
}

type toolWorkoutChange struct {
	PreviousID  string   `json:"previousId"`
	PreviousDay string   `json:"previousDay"`
	PreviousKm  *float64 `json:"previousDistanceKm"`
	*paceChangeSecs
	*paceChangeText
	AvgHrChangeBpm *int `json:"avgHrChangeBpm"`
}

type paceChangeSecs struct {
	PaceSecPerKm *int `json:"paceChangeSecPerKm"`
}

type paceChangeText struct {
	PacePerKm *string `json:"paceChangePerKm"`
}

type workoutArgs struct {
	ID string `json:"id"`
}

func (t *aiTools) workoutTool() ai.Tool {
	return readTool("get_workout",
		"One workout in detail: duration, distance, pace, heart rate, time in each heart rate zone (0 is below zone 1, 5 is hardest), "+
			"the time of each full kilometre in order, training load against usual, training effect, recovery hours, heart rate drop afterwards, and the change from the "+
			"previous workout of the same sport (a negative pace change is faster). Get the id from list_workouts first.",
		[]toolParam{{name: "id", schema: map[string]any{"type": "string", "description": "The id of a workout from list_workouts."}}},
		func(ctx context.Context, args workoutArgs) (any, *ai.Source, error) {
			if args.ID == "" {
				return nil, nil, inputError("id is missing. Call list_workouts to get the ids.")
			}
			detail, err := t.metrics.activityDetailOf(ctx, args.ID)
			if err != nil {
				return nil, nil, err
			}
			if detail == nil {
				return nil, nil, inputError("No workout has this id. Call list_workouts to get the ids.")
			}
			out, day, err := workoutOf(detail, t.reader)
			if err != nil {
				return nil, nil, err
			}
			return out, &ai.Source{
				Kind: ai.SourceWorkout, Label: out.Sport + ", " + dayLabel(day, t.today()),
				From: out.Day, To: out.Day, ID: out.ID,
			}, nil
		})
}

func workoutOf(detail *activityDetailResponse, reader toolReader) (toolWorkout, time.Time, error) {
	start, err := time.Parse(time.RFC3339, detail.StartedAt)
	if err != nil {
		return toolWorkout{}, start, err
	}
	end, err := time.Parse(time.RFC3339, detail.EndedAt)
	if err != nil {
		return toolWorkout{}, start, err
	}
	out := toolWorkout{
		ID: detail.ID, Sport: sportLabel(detail.SportID, detail.SportName), Day: detail.DayKey,
		Start: istTime(start), End: istTime(end), Detected: detail.Kind == health.KindAuto,
		Steps:        detail.Steps,
		CaloriesKcal: detail.Calories, CaloriesGuessed: detail.CaloriesEstimated && detail.Calories != nil,
		AvgHrBpm: detail.AvgHr, MaxHrBpm: detail.MaxHr, MinHrBpm: detail.MinHr,
		TrainingLoad: detail.TrainingLoad, UsualLoad: detail.LoadUsual, TrainingEffect: detail.TrainingEffect,
		RecoveryHours: detail.RecoveryHours, HrDropBpm: detail.HrDropBpm,
	}
	out.DistanceKm = kilometres(intToFloat(detail.DistanceM))
	if reader == forMCP {
		out.workoutNumbers = workoutNumbersOf(detail)
	} else {
		out.workoutText = workoutTextOf(detail)
	}
	if last := detail.CompareToLast; last != nil {
		out.Previous = &toolWorkoutChange{
			PreviousID: last.ID, PreviousDay: last.DayKey, PreviousKm: kilometres(intToFloat(last.DistanceM)),
			AvgHrChangeBpm: last.AvgHrDelta,
		}
		if reader == forMCP {
			out.Previous.paceChangeSecs = &paceChangeSecs{last.PaceDeltaSec}
		} else {
			out.Previous.paceChangeText = &paceChangeText{secondsOf(last.PaceDeltaSec)}
		}
	}
	return out, health.DayOf(start), nil
}

func paceOf(detail *activityDetailResponse) *int {
	if detail.DistanceM == nil || *detail.DistanceM <= 0 {
		return nil
	}
	return new(health.RoundHalfUp(activitydetail.PaceSecPerKm(detail.DurationSec, *detail.DistanceM)))
}

func workoutNumbersOf(detail *activityDetailResponse) *workoutNumbers {
	out := &workoutNumbers{DurationMins: minutesOf(detail.DurationSec), PaceSecPerKm: paceOf(detail)}
	if len(detail.Zones) > 0 {
		out.ZoneMins = make(map[int]float64, len(detail.Zones))
		for _, zone := range detail.Zones {
			out.ZoneMins[zone.Zone] = minutesOf(zone.Sec)
		}
	}
	for _, split := range detail.Splits {
		out.SplitSecs = append(out.SplitSecs, split.Sec)
	}
	return out
}

// workoutTextOf writes the durations from the seconds, not from rounded minutes.
func workoutTextOf(detail *activityDetailResponse) *workoutText {
	out := &workoutText{Duration: health.SecondsText(detail.DurationSec), PacePerKm: secondsOf(paceOf(detail))}
	if len(detail.Zones) > 0 {
		out.ZoneTimes = make(map[int]string, len(detail.Zones))
		for _, zone := range detail.Zones {
			out.ZoneTimes[zone.Zone] = health.SecondsText(zone.Sec)
		}
	}
	for _, split := range detail.Splits {
		out.SplitTimes = append(out.SplitTimes, health.SecondsText(split.Sec))
	}
	return out
}

func secondsOf(secs *int) *string {
	if secs == nil {
		return nil
	}
	return new(health.SecondsText(*secs))
}
