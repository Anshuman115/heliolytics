package parse

import (
	"encoding/binary"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestStressSpotRange(t *testing.T) {
	window := Window{Now: keptFloor().Add(time.Hour)}
	for _, tc := range []struct {
		name    string
		at      time.Time
		value   byte
		flagged bool
	}{
		{"before floor", window.low().Add(-time.Second), 50, true},
		{"floor and zero", window.low(), 0, false},
		{"grace and max", window.high(), 100, false},
		{"after grace", window.high().Add(time.Second), 50, true},
		{"above max", window.Now, 101, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := append(binary.LittleEndian.AppendUint32(nil, uint32(tc.at.Unix())), tc.value)
			rows, _, err := parseScalarRecords(stressSpotSpec, raw, window)
			want := health.StressSample{At: tc.at, Source: health.TypeStressSpot, Stress: int(tc.value), OutOfRange: tc.flagged}
			if err != nil || len(rows) != 1 || rows[0] != want {
				t.Fatalf("decoded %+v, err %v; want %+v", rows, err, want)
			}
		})
	}
}
