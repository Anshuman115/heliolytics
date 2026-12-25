package parse

import (
	"encoding/hex"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestBatteryReadings(t *testing.T) {
	lastCharge := time.Date(2026, 6, 21, 5, 46, 39, 0, time.UTC)
	tests := []struct {
		name, raw string
		want      health.BatteryReading
	}{
		{"capture", "040f2800b2070101051e0016ea0706150b1027163e", health.BatteryReading{
			Level: 40, ChargeState: new(0),
		}},
		{"39 percent", "040f2700b2070101051e0016ea0706150b1027163e", health.BatteryReading{
			Level: 39, ChargeState: new(0),
		}},
		{"38 percent", "040f2600b2070101051e0016ea0706150b1027163e", health.BatteryReading{
			Level: 38, ChargeState: new(0),
		}},
		{"state only", "04012800", health.BatteryReading{Level: 40, ChargeState: new(0)}},
		{"push", "05012801", health.BatteryReading{Level: 40, ChargeState: new(1)}},
		{"all fields", "043f2800ea0706150b102716ea0706150b1027163e000001000001", health.BatteryReading{
			Level: 40, ChargeState: new(0), LastFullChargeAt: &lastCharge,
			BatteryLifeMin: new(int64(65536)), ChargeTimeMin: new(256),
		}},
		{"level only", "040000", health.BatteryReading{Level: 0}},
		{"bad level", "04016500", health.BatteryReading{Level: 101, ChargeState: new(0), OutOfRange: true}},
		{"bad state", "04012803", health.BatteryReading{Level: 40, ChargeState: new(3), OutOfRange: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := hex.DecodeString(tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			at := lastCharge.Add(time.Hour)
			got, err := parseBattery([]probeEntry{{Kind: "unknown"}, {Kind: "battery", ReceivedAt: at, Bytes: raw}})
			tt.want.EntryIndex, tt.want.ReceivedAt = 1, at
			if err != nil || !reflect.DeepEqual(got, []health.BatteryReading{tt.want}) {
				t.Fatalf("decoded %+v, want %+v; err: %v", got, tt.want, err)
			}
		})
	}
}

func TestBatteryProbeRawOnlyAndTruncation(t *testing.T) {
	entries := []probeEntry{
		{Kind: "battery"},
		{Kind: "battery", Bytes: []byte{3}},
		{Kind: "battery", Bytes: []byte{4, 0x80, 20}},
		{Kind: "battery", Bytes: []byte{4, 0, 20, 0}},
		{Kind: "battery_version", Bytes: []byte{2, 3, 1, 0}},
	}
	readings, err := parseBattery(entries)
	if err != nil || len(readings) != 0 {
		t.Fatalf("readings=%+v err=%v", readings, err)
	}
	for _, truncated := range []probeEntry{
		{Kind: "battery", Bytes: []byte{4}},
		{Kind: "battery", Bytes: []byte{5, 0}},
		{Kind: "battery", Bytes: []byte{4, 15, 40, 0, 0xb2}},
	} {
		readings, err := parseBattery(append(entries, truncated))
		var failure *ParseError
		if !errors.As(err, &failure) || failure.Code != errCodeBatteryEntryMalformed || *failure.entryIndex != len(entries) || len(readings) != 0 {
			t.Fatalf("truncated %x: readings=%+v err=%v", truncated.Bytes, readings, err)
		}
	}
}
