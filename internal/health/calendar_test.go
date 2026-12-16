package health

import (
	"testing"
	"time"
)

func TestCompletedAgeAndLeapBirthday(t *testing.T) {
	leap := Day(2000, time.February, 29)
	cases := []struct {
		name string
		day  time.Time
		want int
	}{
		{"day before the anniversary", Day(2026, time.February, 28), 25},
		{"March 1 in a non-leap year", Day(2026, time.March, 1), 26},
		{"leap anniversary", Day(2024, time.February, 29), 24},
	}
	for _, tc := range cases {
		if got := CompletedAge(tc.day, leap); got != tc.want {
			t.Fatalf("%s = %d, want %d", tc.name, got, tc.want)
		}
	}
}
