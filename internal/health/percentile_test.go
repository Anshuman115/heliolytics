package health

import "testing"

func TestPercentileBand(t *testing.T) {
	values1to20 := make([]float64, 20)
	values1to14 := make([]float64, 14)
	for i := range values1to20 {
		values1to20[i] = float64(i + 1)
	}
	for i := range values1to14 {
		values1to14[i] = float64(i + 1)
	}
	cases := []struct {
		name   string
		values []float64
		low    *float64
		high   *float64
	}{
		{
			name:   "20 values interpolate p25 and p75",
			values: values1to20,
			low:    new(5.75),
			high:   new(15.25),
		},
		{
			name:   "14 values form a band",
			values: values1to14,
			low:    new(4.25),
			high:   new(10.75),
		},
		{
			name:   "13 values have no band",
			values: values1to14[:13],
		},
		{
			name:   "empty has no band",
			values: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := append([]float64(nil), tc.values...)
			low, high := PercentileBand(input)
			assertFloatPtr(t, "low", low, tc.low)
			assertFloatPtr(t, "high", high, tc.high)
			for i := range input {
				if tc.values != nil && input[i] != tc.values[i] {
					t.Fatalf("input changed at %d: %v != %v", i, input[i], tc.values[i])
				}
			}
		})
	}
}

func TestPercentileBandMin(t *testing.T) {
	values := []float64{10, 20, 30, 40, 50}
	wantLow, wantHigh := 20.0, 40.0
	low, high := PercentileBandMin(values, 5)
	assertFloatPtr(t, "low", low, &wantLow)
	assertFloatPtr(t, "high", high, &wantHigh)
	low, high = PercentileBandMin(values[:4], 5)
	assertFloatPtr(t, "low", low, nil)
	assertFloatPtr(t, "high", high, nil)
}

func assertFloatPtr(t *testing.T, name string, got, want *float64) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Fatalf("%s = %v, want nil", name, *got)
		}
		return
	}
	if got == nil || *got != *want {
		t.Fatalf("%s = %v, want %v", name, got, *want)
	}
}
