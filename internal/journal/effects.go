package journal

import (
	"cmp"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const (
	// NeedNights is the fewest nights on each side of a comparison.
	NeedNights = 5
	// WindowDays is the longest span compared.
	WindowDays = 180
)

// Metric is one value per sleep day, by day key. A missing night has no entry.
type Metric struct {
	ID     string
	Unit   string
	Nights map[string]float64
}

// Difference compares the averages of both sides, unrounded.
type Difference struct {
	Metric string
	Unit   string
	With   float64
	Other  float64
}

type Effect struct {
	Tag         string
	WithNights  int
	OtherNights int
	Metrics     []Difference
}

// Waiting is a tag without a comparison yet. Nights counts the side that is
// still short.
type Waiting struct {
	Tag    string
	Nights int
}

// Window returns the days to compare: from the first journal day, but at most
// WindowDays ending today.
func Window(firstDay, today time.Time) (time.Time, time.Time) {
	from := today.AddDate(0, 0, -(WindowDays - 1))
	if firstDay.After(from) {
		from = firstDay
	}
	return from, today
}

type side struct {
	sum    float64
	nights int
}

func (s *side) add(value float64) { s.sum += value; s.nights++ }

func (s side) average() float64 { return s.sum / float64(s.nights) }

// Effects compares, for each tag, the nights that follow a tagged day with the
// nights that follow every other day from from to to. The night after day D is
// sleep day D+1. A night counts when it has at least one of the metrics.
func Effects(from, to time.Time, tagsByDay map[string][]string, metrics []Metric) ([]Effect, []Waiting) {
	type night struct {
		key  string
		tags []string
	}
	var nights []night
	tags := map[string]struct{}{}
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		dayTags := tagsByDay[day.Format(health.DateLayout)]
		for _, tag := range dayTags {
			tags[tag] = struct{}{}
		}
		key := day.AddDate(0, 0, 1).Format(health.DateLayout)
		if slices.ContainsFunc(metrics, func(m Metric) bool { _, ok := m.Nights[key]; return ok }) {
			nights = append(nights, night{key: key, tags: dayTags})
		}
	}

	effects, waiting := []Effect{}, []Waiting{}
	for tag := range tags {
		effect := Effect{Tag: tag}
		for _, n := range nights {
			if slices.Contains(n.tags, tag) {
				effect.WithNights++
			} else {
				effect.OtherNights++
			}
		}
		best := 0
		for _, metric := range metrics {
			var with, other side
			for _, n := range nights {
				value, ok := metric.Nights[n.key]
				switch {
				case !ok:
				case slices.Contains(n.tags, tag):
					with.add(value)
				default:
					other.add(value)
				}
			}
			switch {
			case with.nights < NeedNights:
				best = max(best, with.nights)
			case other.nights < NeedNights:
				best = max(best, other.nights)
			default:
				effect.Metrics = append(effect.Metrics, Difference{
					Metric: metric.ID, Unit: metric.Unit, With: with.average(), Other: other.average(),
				})
			}
		}
		if len(effect.Metrics) == 0 {
			waiting = append(waiting, Waiting{Tag: tag, Nights: best})
			continue
		}
		effects = append(effects, effect)
	}
	slices.SortFunc(effects, func(a, b Effect) int {
		return cmp.Or(cmp.Compare(b.WithNights, a.WithNights), cmp.Compare(a.Tag, b.Tag))
	})
	slices.SortFunc(waiting, func(a, b Waiting) int {
		return cmp.Or(cmp.Compare(b.Nights, a.Nights), cmp.Compare(a.Tag, b.Tag))
	})
	return effects, waiting
}
