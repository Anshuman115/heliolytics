package parse

import (
	"encoding/hex"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestLiveActivitySnapshots(t *testing.T) {
	at := time.Date(2026, 6, 21, 5, 46, 39, 0, time.UTC)
	tests := []struct {
		name, raw string
		want      health.LiveActivitySnapshot
	}{
		{"captured reply", "04010c7c0e0000090a0000e8020000", health.LiveActivitySnapshot{
			Source: "reply", Status: new(1), Flags: 0x0c, Steps: 3708,
			DistanceM: new(int64(2569)), CaloriesKcal: new(int64(744)),
		}},
		{"captured push", "070ced000000b10000000e000000", health.LiveActivitySnapshot{
			Source: "push", Flags: 0x0c, Steps: 237,
			DistanceM: new(int64(177)), CaloriesKcal: new(int64(14)),
		}},
		{"running and walking", "0703010000000200000003000000", health.LiveActivitySnapshot{
			Source: "push", Flags: 0x03, Steps: 1, Running: new(int64(2)), Walking: new(int64(3)),
		}},
		{"gait bytes kept raw", "071005000000aabbcc", health.LiveActivitySnapshot{
			Source: "push", Flags: 0x10, Steps: 5, GaitRaw: []byte{0xaa, 0xbb, 0xcc},
		}},
		{"partial pair", "071405000000aabbcc", health.LiveActivitySnapshot{
			Source: "push", Flags: 0x14, Steps: 5, PartialPair: true,
		}},
		{"steps only", "070005000000", health.LiveActivitySnapshot{Source: "push", Steps: 5}},
		{"status zero", "04000c7c0e0000090a0000e8020000", health.LiveActivitySnapshot{
			Source: "reply", Status: new(0), Flags: 0x0c, Steps: 3708,
			DistanceM: new(int64(2569)), CaloriesKcal: new(int64(744)),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := hex.DecodeString(tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			got, err := parseLiveActivity([]probeEntry{{Kind: "unknown"}, {Kind: "live_activity", ReceivedAt: at, Bytes: raw}})
			tt.want.EntryIndex, tt.want.ReceivedAt, tt.want.Raw = 1, at, raw
			if err != nil || !reflect.DeepEqual(got, []health.LiveActivitySnapshot{tt.want}) {
				t.Fatalf("decoded %+v, want %+v; err: %v", got, tt.want, err)
			}
		})
	}
}

func TestLiveActivityRawOnlyAndTruncation(t *testing.T) {
	entries := []probeEntry{
		{Kind: "live_activity"},
		{Kind: "live_activity", Bytes: []byte{5, 0}},
		{Kind: "battery", Bytes: []byte{4, 1, 0x0c}},
	}
	if got, err := parseLiveActivity(entries); err != nil || len(got) != 0 {
		t.Fatalf("empty and unknown markers: %+v err=%v", got, err)
	}
	for _, truncated := range [][]byte{
		{4},
		{7},
		{4, 1},
		{7, 0},
		{7, 0, 1, 0},
		{7, 1, 1, 0, 0, 0},
		{7, 0x0c, 1, 0, 0, 0, 2, 0},
	} {
		got, err := parseLiveActivity([]probeEntry{{Kind: "live_activity", Bytes: truncated}})
		var failure *ParseError
		if !errors.As(err, &failure) || failure.Code != errCodeLiveActivityMalformed || *failure.entryIndex != 0 || len(got) != 0 {
			t.Fatalf("truncated %x: got=%+v err=%v", truncated, got, err)
		}
	}
}
