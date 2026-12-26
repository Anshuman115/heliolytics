package briefs

import (
	"encoding/json"
	"strings"
	"testing"
)

func testInput(t *testing.T) []byte {
	t.Helper()
	input, err := json.Marshal(map[string]any{
		"morning": MorningInput{
			Readiness: Readiness{Score: new(71), Verdict: new("Easy")},
			LastNight: Night{FellAsleep: "23:40", WokeUp: "07:10", AsleepMin: new(440), NeedMin: new(480), ShortByMin: new(40)},
			Signals:   []Signal{{Name: "HRV", Unit: "ms", Value: 45.6, UsualLow: new(48.2)}},
			Yesterday: Yesterday{TrainingLoad: new(83.4), Steps: new(8432), JournalTags: []string{"3 beers"}},
		},
		"sleep": Average{Unit: "min", Days: 6, Average: 401.4, WeekBefore: new(423.7), Change: new(-22.3)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return input
}

func TestRefusal(t *testing.T) {
	input := testInput(t)
	cases := []struct {
		text string
		want string
	}{
		{"A fair night. Take it easy today.", ""},
		{"Readiness is 71, and HRV was 45.6 ms, or about 46, under 48.", ""},
		{"You slept 7 h 20 min, 7h20, 7h 20m, 7:20 or 440 minutes.", ""},
		{"You slept 7 hours and 20 minutes, 40 minutes short of 8 hours.", ""},
		{"You slept 7.3 hours.", ""},
		{"Asleep at 23:40, 11:40 pm or 11:40, and up at 7:10 a.m.", ""},
		{"You took 8,432 steps, about 8,430 or 8,400.", ""},
		{"Sleep fell by 22 minutes to 6 h 41 min.", ""},
		{"Two things stand out after 3 beers.", ""},
		{"Readiness is seventy-one after forty minutes less sleep.", ""},

		{"Readiness is 72.", "number"},
		{"HRV was 45.7 ms.", "number"},
		{"You slept 7 h 30 min.", "number"},
		{"You slept 6 hours.", "number"},
		{"You were asleep at 11:40 am.", "number"},
		{"You were up at 8 am.", "number"},
		{"You took 8,000 steps.", "number"},
		{"HRV fell 6%.", "number"},
		{"Readiness is seventy-two.", "number"},
		{"You slept five hours.", "number"},
		{"You took thousands of steps.", "number"},
		{"HRV was ४५.", "number"},
		{"You took twice as many steps.", "number"},
		{"Training load doubled.", "number"},
		{"Sleep halved.", "number"},
		{"Rest\x00 today.", "character"},
		{"", "empty"},
		{"See https://example.test for more.", "link"},
		{"See www.example.test for more.", "link"},
		{"See [this](page).", "link"},
		{"See example.com for more.", "link"},
		{strings.Repeat("rest ", 90), ""},
		{strings.Repeat("rest ", 91), "long"},
	}
	for _, tc := range cases {
		got := refusal(strings.TrimSpace(tc.text), morningWords, input)
		if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
			t.Errorf("%.60q: refused = %q, want %q", tc.text, got, tc.want)
		}
	}
}
