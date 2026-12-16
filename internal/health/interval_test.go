package health

import (
	"slices"
	"testing"
	"time"
)

func TestMergeIntervals(t *testing.T) {
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	iv := func(from, to int) InstantInterval {
		return InstantInterval{From: base.Add(time.Duration(from) * time.Minute), To: base.Add(time.Duration(to) * time.Minute)}
	}
	cases := []struct {
		name string
		in   []InstantInterval
		want []InstantInterval
	}{
		{"nil", nil, []InstantInterval{}},
		{"unsorted disjoint", []InstantInterval{iv(30, 40), iv(0, 10)}, []InstantInterval{iv(0, 10), iv(30, 40)}},
		{"overlap", []InstantInterval{iv(0, 30), iv(20, 40)}, []InstantInterval{iv(0, 40)}},
		{"touching", []InstantInterval{iv(10, 20), iv(0, 10)}, []InstantInterval{iv(0, 20)}},
		{"contained", []InstantInterval{iv(0, 40), iv(10, 20)}, []InstantInterval{iv(0, 40)}},
		{"same start long first", []InstantInterval{iv(0, 30), iv(0, 10)}, []InstantInterval{iv(0, 30)}},
		{"same start short first", []InstantInterval{iv(0, 10), iv(0, 30)}, []InstantInterval{iv(0, 30)}},
		{"isolated zero length dropped", []InstantInterval{iv(0, 10), iv(20, 20), iv(30, 40)}, []InstantInterval{iv(0, 10), iv(30, 40)}},
		{"zero length inside kept span", []InstantInterval{iv(0, 30), iv(10, 10)}, []InstantInterval{iv(0, 30)}},
		{"only zero length", []InstantInterval{iv(5, 5)}, []InstantInterval{}},
		{"inverted dropped", []InstantInterval{iv(20, 10), iv(0, 5)}, []InstantInterval{iv(0, 5)}},
		{"chain", []InstantInterval{iv(20, 30), iv(0, 10), iv(10, 20)}, []InstantInterval{iv(0, 30)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.in)
			got := MergeIntervals(tc.in)
			if !slices.EqualFunc(got, tc.want, func(a, b InstantInterval) bool {
				return a.From.Equal(b.From) && a.To.Equal(b.To)
			}) {
				t.Fatalf("MergeIntervals = %v, want %v", got, tc.want)
			}
			if !slices.Equal(tc.in, before) {
				t.Fatal("MergeIntervals changed its input")
			}
		})
	}
}

func TestMedian(t *testing.T) {
	cases := []struct {
		name string
		in   []float64
		want float64
	}{
		{"empty", nil, 0},
		{"one", []float64{7}, 7},
		{"odd unsorted", []float64{9, 1, 5}, 5},
		{"even averages the middle", []float64{4, 1, 3, 2}, 2.5},
	}
	for _, tc := range cases {
		before := slices.Clone(tc.in)
		if got := Median(tc.in); got != tc.want {
			t.Fatalf("%s: Median = %v, want %v", tc.name, got, tc.want)
		}
		if !slices.Equal(tc.in, before) {
			t.Fatalf("%s: Median changed its input", tc.name)
		}
	}
}
