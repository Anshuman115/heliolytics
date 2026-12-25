package habitage

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type Withheld struct {
	Reason Reason `json:"reason"`
	Have   *int   `json:"have"`
	Need   *int   `json:"need"`
}

type HabitReply struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	EffectYears *float64 `json:"effectYears"`
	Input       *string  `json:"input"`
	Typical     string   `json:"typical"`
	Reason      *string  `json:"reason"`
}

// Reply is the served and saved form of one Sunday.
type Reply struct {
	AsOf               string       `json:"asOf"`
	NextUpdate         string       `json:"nextUpdate"`
	ChronologicalAge   *int         `json:"chronologicalAge"`
	Age                *int         `json:"age"`
	Low                *int         `json:"low"`
	High               *int         `json:"high"`
	OffsetYears        *float64     `json:"offsetYears"`
	Early              bool         `json:"early"`
	Capped             bool         `json:"capped"`
	ChangeFromLastWeek *int         `json:"changeFromLastWeek"`
	Pace               *float64     `json:"pace"`
	Habits             []HabitReply `json:"habits"`
	Withheld           *Withheld    `json:"withheld"`
	Coverage           Coverage     `json:"coverage"`
}

var habitNames = [habitCount]struct{ key, label string }{
	RestingHR:  {"resting_hr", "Resting heart rate"},
	Steps:      {"steps", "Steps"},
	VO2Max:     {"vo2max", "VO2 max"},
	Regularity: {"regularity", "Sleep regularity"},
	Sleep:      {"sleep", "Time asleep"},
	Strength:   {"strength", "Strength"},
}

func (r Result) Reply(age *int) Reply {
	out := Reply{
		AsOf:             r.AsOf.Format(health.DateLayout),
		NextUpdate:       r.NextUpdate.Format(health.DateLayout),
		ChronologicalAge: age,
		Early:            r.Early,
		Pace:             r.Pace,
		Habits:           []HabitReply{},
		Coverage:         r.Coverage,
	}
	if r.Score == nil {
		out.Withheld = &Withheld{Reason: r.Withheld, Have: r.Have, Need: r.Need}
		return out
	}
	out.Age = new(health.RoundHalfUp(float64(*age) + r.Score.Offset))
	out.Low, out.High = &r.Score.Low, &r.Score.High
	out.OffsetYears = new(hundredths(r.Score.Offset))
	out.Capped = r.Score.Capped
	effects := slices.Clone(r.Score.Effects[:])
	slices.SortStableFunc(effects, func(a, b Effect) int { return cmp.Compare(size(b), size(a)) })
	for _, effect := range effects {
		out.Habits = append(out.Habits, effect.reply())
	}
	return out
}

// size orders effects by strength, with unknown ones last.
func size(e Effect) float64 {
	if e.Years == nil {
		return -1
	}
	return math.Abs(*e.Years)
}

func (e Effect) reply() HabitReply {
	out := HabitReply{Key: habitNames[e.Habit].key, Label: habitNames[e.Habit].label, Typical: shown(e.Habit, e.Typical)}
	if e.Observed == nil {
		out.Reason = new("not_enough_workouts")
		return out
	}
	out.EffectYears = new(hundredths(*e.Years))
	out.Input = new(shown(e.Habit, *e.Observed))
	return out
}

func hundredths(x float64) float64 {
	return float64(health.RoundHalfUp(x*100)) / 100
}

func shown(habit Habit, value float64) string {
	whole := health.RoundHalfUp(value)
	switch habit {
	case RestingHR:
		return strconv.Itoa(whole) + " bpm"
	case Steps:
		if whole < 1000 {
			return strconv.Itoa(whole) + " a day"
		}
		return strconv.Itoa(whole/1000) + "," + strconv.Itoa(whole%1000 + 1000)[1:] + " a day"
	case VO2Max:
		return strconv.FormatFloat(float64(health.RoundHalfUp(value*10))/10, 'f', 1, 64)
	case Sleep:
		return strconv.Itoa(whole/60) + "h " + strconv.Itoa(whole%60) + "m"
	case Strength:
		return strconv.Itoa(whole) + " min a week"
	default:
		return strconv.Itoa(whole)
	}
}

// ChangeSince is the difference between the shown ages, nil without both.
func (r Reply) ChangeSince(earlier *Reply) *int {
	if earlier == nil || earlier.Age == nil || r.Age == nil {
		return nil
	}
	return new(*r.Age - *earlier.Age)
}

// StartOf is the start of the window a Sunday's estimate reads, with the days
// its first regularity week needs.
func StartOf(asOf time.Time) time.Time {
	return asOf.AddDate(0, 0, -(WindowDays + historyPadDays))
}
