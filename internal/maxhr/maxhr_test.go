package maxhr

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func noon(day int) time.Time { return health.Day(2026, time.December, day).Add(12 * time.Hour) }

// pair is two readings a minute apart on one IST day.
func pair(day, first, second int) []Minute {
	return []Minute{{At: noon(day), BPM: first}, {At: noon(day).Add(time.Minute), BPM: second}}
}

func join(groups ...[]Minute) []Minute {
	var out []Minute
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

func TestResolve(t *testing.T) {
	tests := []struct {
		name       string
		in         Input
		wantBPM    int
		wantSource string
	}{
		{"no data", Input{}, 190, SourceFallback},
		{"manual wins over everything", Input{ManualBPM: new(185), Age: new(30), Observations: Observations{
			StrapMaxBPM: new(200), Minutes: join(pair(1, 205, 204), pair(2, 204, 203))}}, 185, SourceManual},
		{"manual lower bound", Input{ManualBPM: new(120)}, 120, SourceManual},
		{"manual upper bound", Input{ManualBPM: new(230)}, 230, SourceManual},
		{"age", Input{Age: new(40)}, 180, SourceAge},
		{"age beats strap", Input{Age: new(40), Observations: Observations{StrapMaxBPM: new(200)}}, 180, SourceAge},
		{"age 10 lower bound", Input{Age: new(10)}, 201, SourceAge},
		{"age 100 upper bound", Input{Age: new(100)}, 138, SourceAge},
		{"age 9 falls through to strap", Input{Age: new(9), Observations: Observations{StrapMaxBPM: new(200)}}, 200, SourceStrap},
		{"age 101 falls through to fallback", Input{Age: new(101)}, 190, SourceFallback},
		{"age rounds half up", Input{Age: new(35)}, 184, SourceAge},
		{"age rounds half up again", Input{Age: new(25)}, 191, SourceAge},
		{"strap", Input{Observations: Observations{StrapMaxBPM: new(200)}}, 200, SourceStrap},
		{"strap 140", Input{Observations: Observations{StrapMaxBPM: new(140)}}, 140, SourceStrap},
		{"strap 225", Input{Observations: Observations{StrapMaxBPM: new(225)}}, 225, SourceStrap},
		{"strap 139 falls through", Input{Observations: Observations{StrapMaxBPM: new(139)}}, 190, SourceFallback},
		{"strap 226 falls through", Input{Observations: Observations{StrapMaxBPM: new(226)}}, 190, SourceFallback},

		{"learned raises fallback", Input{Observations: Observations{
			Minutes: join(pair(1, 197, 196), pair(2, 195, 194))}}, 195, SourceLearned},
		{"learned pair is the lower of two adjacent maxima", Input{Observations: Observations{
			Minutes: join(pair(1, 200, 199), pair(2, 196, 195), pair(3, 195, 194))}}, 195, SourceLearned},
		{"learned raises age base", Input{Age: new(40), Observations: Observations{
			Minutes: join(pair(1, 188, 187), pair(2, 186, 185))}}, 186, SourceLearned},
		{"learned raises strap base", Input{Observations: Observations{StrapMaxBPM: new(192),
			Minutes: join(pair(1, 197, 196), pair(2, 195, 194))}}, 195, SourceLearned},
		{"isolated spike is ignored", Input{Observations: Observations{
			Minutes: join([]Minute{{At: noon(1), BPM: 197}}, pair(2, 195, 194))}}, 190, SourceFallback},
		{"readings 11 bpm apart do not support each other", Input{Observations: Observations{
			Minutes: join(pair(1, 197, 186), pair(2, 195, 194))}}, 190, SourceFallback},
		{"readings 61 seconds apart do not support each other", Input{Observations: Observations{
			Minutes: join([]Minute{{At: noon(1), BPM: 197}, {At: noon(1).Add(61 * time.Second), BPM: 196}}, pair(2, 195, 194))}}, 190, SourceFallback},
		{"readings exactly 60 seconds and 10 bpm apart support each other", Input{Observations: Observations{
			Minutes: join(pair(1, 200, 190), pair(2, 199, 198))}}, 199, SourceLearned},
		{"same day maxima do not form a pair", Input{Observations: Observations{
			Minutes: join(pair(1, 197, 196), []Minute{{At: noon(1).Add(time.Hour), BPM: 196}, {At: noon(1).Add(time.Hour + time.Minute), BPM: 195}})}}, 190, SourceFallback},
		{"daily maxima more than 3 bpm apart do not qualify", Input{Observations: Observations{
			Minutes: join(pair(1, 199, 198), pair(2, 195, 194))}}, 190, SourceFallback},
		{"raise is capped at 15 bpm", Input{Age: new(40), Observations: Observations{
			Minutes: join(pair(1, 210, 209), pair(2, 208, 207))}}, 195, SourceLearned},
		{"capped raise rounds half up", Input{Age: new(35), Observations: Observations{
			Minutes: join(pair(1, 210, 209), pair(2, 208, 207))}}, 199, SourceLearned},
		{"lower learned never lowers a fallback", Input{Observations: Observations{
			Minutes: join(pair(1, 186, 185), pair(2, 185, 184))}}, 190, SourceFallback},
		{"lower learned never lowers a strap", Input{Observations: Observations{StrapMaxBPM: new(200),
			Minutes: join(pair(1, 190, 189), pair(2, 189, 188))}}, 200, SourceStrap},
		{"learned equal to base keeps the base source", Input{Observations: Observations{StrapMaxBPM: new(195),
			Minutes: join(pair(1, 196, 195), pair(2, 195, 194))}}, 195, SourceStrap},
		{"learned above a fractional base raises it", Input{Age: new(25), Observations: Observations{
			Minutes: join(pair(1, 192, 191), pair(2, 191, 190))}}, 191, SourceLearned},
		{"learned below a fractional base keeps it", Input{Age: new(25), Observations: Observations{
			Minutes: join(pair(1, 191, 190), pair(2, 190, 189))}}, 191, SourceAge},
		{"manual is never raised", Input{ManualBPM: new(150), Observations: Observations{
			Minutes: join(pair(1, 197, 196), pair(2, 195, 194))}}, 150, SourceManual},

		{"strap daily max within 10 bpm of the minute maximum counts", Input{Observations: Observations{StrapMaxBPM: new(140),
			Minutes:  join(pair(1, 160, 159), pair(2, 172, 171)),
			DailyMax: []DailyMax{{Day: noon(1), BPM: 170}}}}, 155, SourceLearned},
		{"strap daily max more than 10 bpm above the minute maximum is ignored", Input{Observations: Observations{StrapMaxBPM: new(140),
			Minutes:  join(pair(1, 160, 159), pair(2, 172, 171)),
			DailyMax: []DailyMax{{Day: noon(1), BPM: 171}}}}, 140, SourceStrap},
		{"strap daily max below the minute maximum changes nothing", Input{Observations: Observations{StrapMaxBPM: new(140),
			Minutes:  join(pair(1, 160, 159), pair(2, 172, 171)),
			DailyMax: []DailyMax{{Day: noon(1), BPM: 155}}}}, 140, SourceStrap},
		{"strap daily max alone is not a day", Input{Observations: Observations{
			Minutes:  pair(1, 197, 196),
			DailyMax: []DailyMax{{Day: noon(2), BPM: 196}}}}, 190, SourceFallback},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotBPM, gotSource := Resolve(tc.in)
			if gotBPM != tc.wantBPM || gotSource != tc.wantSource {
				t.Fatalf("Resolve = (%d, %s), want (%d, %s)", gotBPM, gotSource, tc.wantBPM, tc.wantSource)
			}
		})
	}
}

func TestAgeBaseMatchesHalfUpRounding(t *testing.T) {
	for age := minAge; age <= maxAge; age++ {
		want := (2080 - 7*age + 5) / 10
		if got, source := Resolve(Input{Age: new(age)}); got != want || source != SourceAge {
			t.Fatalf("age %d = (%d, %s), want (%d, age)", age, got, source, want)
		}
	}
}
