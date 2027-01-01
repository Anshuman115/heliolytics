package health

import "testing"

func TestSecondsText(t *testing.T) {
	for secs, want := range map[int]string{
		0: "0 min", 30: "30 s", 270: "4 min 30 s", 3600: "1 h", 3605: "1 h 5 s", -75: "-1 min 15 s",
	} {
		if got := SecondsText(secs); got != want {
			t.Errorf("SecondsText(%d) = %q, want %q", secs, got, want)
		}
	}
}

func TestRoundHalfUp(t *testing.T) {
	cases := []struct {
		name string
		in   float64
		want int
	}{
		{"half rounds up", 2.5, 3},
		{"below half rounds down", 2.49, 2},
		{"zero", 0, 0},
		{"above half rounds up", 2.51, 3},
		{"integer", 7, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RoundHalfUp(tc.in); got != tc.want {
				t.Fatalf("RoundHalfUp(%v) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}
