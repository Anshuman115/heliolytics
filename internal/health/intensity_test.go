package health

import "testing"

func TestMinuteIntensityBoundaries(t *testing.T) {
	cases := []struct {
		name  string
		hr    *int
		steps int
		rest  *float64
		max   *float64
		want  Intensity
	}{
		{"hr 60 percent vigorous", new(120), 0, new(60.0), new(160.0), IntensityVigorous},
		{"hr 40 percent moderate", new(100), 0, new(60.0), new(160.0), IntensityModerate},
		{"hr below 40 percent light", new(99), 0, new(60.0), new(160.0), IntensityLight},
		{"hr at rest light", new(60), 0, new(60.0), new(160.0), IntensityLight},
		{"hr below rest light", new(50), 0, new(60.0), new(160.0), IntensityLight},
		{"hr wins over high steps", new(99), 130, new(60.0), new(160.0), IntensityLight},
		{"hr wins over lower steps", new(100), 99, new(60.0), new(160.0), IntensityModerate},
		{"no hr 130 steps vigorous", nil, 130, new(60.0), new(160.0), IntensityVigorous},
		{"no hr 100 steps moderate", nil, 100, new(60.0), new(160.0), IntensityModerate},
		{"no hr 99 steps light", nil, 99, new(60.0), new(160.0), IntensityLight},
		{"missing rest falls back to steps", new(120), 130, nil, new(160.0), IntensityVigorous},
		{"missing max falls back to steps", new(120), 100, new(60.0), nil, IntensityModerate},
		{"max not above rest falls back to steps", new(120), 99, new(60.0), new(60.0), IntensityLight},
		{"no reserve zero steps light", nil, 0, nil, nil, IntensityLight},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MinuteIntensity(tc.hr, tc.steps, tc.rest, tc.max); got != tc.want {
				t.Fatalf("MinuteIntensity = %v, want %v", got, tc.want)
			}
		})
	}
}
