package briefs

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// refusal says why a text is not saved. It goes back to the model, so it never
// repeats the text.
func refusal(text string, words int, input []byte) string {
	switch {
	case text == "":
		return "it was empty"
	case 2*len(strings.Fields(text)) > 3*words:
		return "it was too long"
	case linkPattern.MatchString(text):
		return "it had a link"
	case strings.ContainsRune(text, 0):
		// PostgreSQL cannot store it.
		return "it had a control character"
	case !numbersIn(input).cover(text):
		return "it had a number that is not in the JSON"
	}
	return ""
}

var (
	linkPattern = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://|\bwww\.|\]\(|\b[a-z0-9-]+\.(?:com|net|org|io|app|dev|ai|co)\b`)

	clockPattern    = regexp.MustCompile(`(?i)\b(\d{1,2}):(\d{2})(?:\s*([ap])\.?m\b)?`)
	hourPattern     = regexp.MustCompile(`(?i)\b(\d{1,2})\s*([ap])\.?m\b`)
	durationPattern = regexp.MustCompile(`(?i)\b(\d+)[\s-]*(?:h|hrs?|hours?)(?:,?\s*(?:and\s+)?(\d+)[\s-]*(?:m|mins?|minutes?)\b|(\d{2})\b)`)
	hoursPattern    = regexp.MustCompile(`(?i)\b(\d+(?:\.\d+)?)[\s-]*(?:h|hrs?|hours?)\b`)
	numberPattern   = regexp.MustCompile(`\d+(?:,\d{3})*(?:\.\d+)?`)

	smallWord     = `one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve`
	wordPattern   = regexp.MustCompile(`(?i)\b(?:(twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety)(?:[\s-](one|two|three|four|five|six|seven|eight|nine))?|(thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen))\b`)
	countPattern  = regexp.MustCompile(`(?i)\b(` + smallWord + `)([\s-]+(?:hours?|hrs?|minutes?|mins?|points?|steps?|bpm|ms|percent|degrees?|beats?|milliseconds?)\b)`)
	barredPattern = regexp.MustCompile(`(?i)\b(?:hundreds?|thousands?|millions?|dozens?|percent|twice|thrice|doubled?|tripled?|halved)\b|%`)
	numberByWord  = wordValues()
)

func wordValues() map[string]int {
	out := make(map[string]int)
	for i, word := range strings.Split(smallWord+"|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen", "|") {
		out[word] = i + 1
	}
	for i, word := range []string{"twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"} {
		out[word] = (i + 2) * 10
	}
	return out
}

// numbers are the values one input allows. clocks are minutes of the day.
type numbers struct {
	values  []float64
	minutes []float64
	clocks  map[int]bool
}

func numbersIn(input []byte) numbers {
	out := numbers{clocks: map[int]bool{}}
	var root any
	// The input was marshalled by this package.
	_ = json.Unmarshal(input, &root)
	out.collect(root, false)
	return out
}

func (n *numbers) collect(value any, minutes bool) {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			n.collect(item, key != "days" && (v["unit"] == "min" || strings.HasSuffix(key, "Min")))
		}
	case []any:
		for _, item := range v {
			n.collect(item, minutes)
		}
	case float64:
		// "Down 12" and "12 lower" both leave out the sign.
		v = math.Abs(v)
		n.values = append(n.values, v)
		if minutes {
			n.minutes = append(n.minutes, v)
		}
	case string:
		rest := clockPattern.ReplaceAllStringFunc(v, func(match string) string {
			part := clockPattern.FindStringSubmatch(match)
			n.clocks[atoi(part[1])*60+atoi(part[2])] = true
			return " "
		})
		// An own journal tag may hold a digit.
		for _, match := range numberPattern.FindAllString(rest, -1) {
			n.values = append(n.values, parseNumber(match))
		}
	}
}

// cover reports whether every number in text is an allowed value, as it is or
// rounded. Counting words up to twelve pass unless a unit follows them. No
// input holds a percentage.
func (n numbers) cover(text string) bool {
	if barredPattern.MatchString(text) ||
		strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII && unicode.IsNumber(r) }) {
		return false
	}
	text = countPattern.ReplaceAllStringFunc(text, func(match string) string {
		part := countPattern.FindStringSubmatch(match)
		return strconv.Itoa(numberByWord[strings.ToLower(part[1])]) + part[2]
	})
	text = wordPattern.ReplaceAllStringFunc(text, func(match string) string {
		part := wordPattern.FindStringSubmatch(match)
		value := 0
		for _, word := range part[1:] {
			value += numberByWord[strings.ToLower(word)]
		}
		return strconv.Itoa(value)
	})

	ok := true
	// Each pass removes what it checked, so the next one sees only the rest.
	check := func(pattern *regexp.Regexp, allowed func(part []string) bool) {
		text = pattern.ReplaceAllStringFunc(text, func(match string) string {
			ok = ok && allowed(pattern.FindStringSubmatch(match))
			return " "
		})
	}
	check(clockPattern, func(part []string) bool {
		hour, minute := atoi(part[1]), atoi(part[2])
		return n.hasClock(hour, minute, part[3]) || part[3] == "" && n.hasMinutes(hour*60+minute)
	})
	check(hourPattern, func(part []string) bool { return n.hasClock(atoi(part[1]), 0, part[2]) })
	check(durationPattern, func(part []string) bool {
		return n.hasMinutes(atoi(part[1])*60 + atoi(part[2]+part[3]))
	})
	check(hoursPattern, func(part []string) bool {
		for _, minutes := range n.minutes {
			if roundsTo(minutes/60, part[1]) {
				return true
			}
		}
		return false
	})
	check(numberPattern, func(part []string) bool {
		for _, value := range n.values {
			if roundsTo(value, part[0]) {
				return true
			}
		}
		return false
	})
	return ok
}

// hasClock accepts a time with a or p, and a 12-hour time without either on both
// halves of the day.
func (n numbers) hasClock(hour, minute int, half string) bool {
	morning, evening := n.clocks[hour%12*60+minute], n.clocks[(hour%12+12)*60+minute]
	switch strings.ToLower(half) {
	case "a":
		return morning
	case "p":
		return evening
	}
	if hour >= 1 && hour <= 12 {
		return morning || evening
	}
	return n.clocks[hour*60+minute]
}

func (n numbers) hasMinutes(minutes int) bool {
	for _, value := range n.minutes {
		if math.Round(value) == float64(minutes) {
			return true
		}
	}
	return false
}

// roundsTo reports whether text is value, or value rounded to the decimals of
// text. A value of 100 or more may also be rounded to tens, and one of 1000 or
// more to hundreds.
func roundsTo(value float64, text string) bool {
	written := parseNumber(text)
	_, decimals, _ := strings.Cut(text, ".")
	scales := []float64{math.Pow10(len(decimals))}
	if value >= 100 {
		scales = append(scales, 0.1)
	}
	if value >= 1000 {
		scales = append(scales, 0.01)
	}
	for _, scale := range scales {
		if math.Abs(math.Round(value*scale)/scale-written) < 1e-9 {
			return true
		}
	}
	return false
}

func parseNumber(text string) float64 {
	value, _ := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 64)
	return value
}

func atoi(text string) int {
	value, _ := strconv.Atoi(text)
	return value
}
