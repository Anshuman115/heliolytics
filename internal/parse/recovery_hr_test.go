package parse

import (
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func recoveryFrame(track int64, samples ...byte) []byte {
	frame := make([]byte, recoveryHRHeaderSize+len(samples))
	binary.LittleEndian.PutUint32(frame[0:], uint32(track))
	binary.LittleEndian.PutUint32(frame[4:], uint32(len(samples)))
	copy(frame[recoveryHRHeaderSize:], samples)
	return frame
}

func hrWindow(center time.Time) Window {
	return Window{Now: center.Add(time.Hour)}
}

func TestParseRecoveryHRKeepsBlocksByTrackID(t *testing.T) {
	start := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	raw := append(recoveryFrame(start.Unix(), 80, 78, 75), recoveryFrame(start.Add(time.Hour).Unix(), 90, 88)...)
	blocks, result, err := parseRecoveryHR(raw, hrWindow(start))
	if err != nil {
		t.Fatalf("parse 0x46: %v", err)
	}
	if len(blocks) != 2 || result.Rows != 2 || result.Dropped != 0 {
		t.Fatalf("blocks=%d result=%+v, want two blocks", len(blocks), result)
	}
	if first := blocks[0]; first.Count != 3 || string(first.BPM) != string([]byte{80, 78, 75}) || !first.TrackID.Equal(start) {
		t.Fatalf("first block = %+v", first)
	}
	if second := blocks[1]; second.Count != 2 || string(second.BPM) != string([]byte{90, 88}) {
		t.Fatalf("second block = %+v", second)
	}
}

func TestParseRecoveryHRRealFixture(t *testing.T) {
	start := time.Date(2026, 6, 22, 2, 20, 16, 0, time.UTC)
	blocks, result, err := parseRecoveryHR(fixtureBytes(t, health.TypeRecoveryHR), loadFixtureWindow(t))
	if err != nil {
		t.Fatalf("parse 0x46: %v", err)
	}
	if len(blocks) != 1 || result.Rows != 1 || blocks[0].Count != 180 || !blocks[0].TrackID.Equal(start) {
		t.Fatalf("blocks = %+v result = %+v", blocks, result)
	}
	if blocks[0].BPM[0] != 99 || blocks[0].BPM[179] != 104 {
		t.Fatalf("edge bpm = %d/%d, want 99/104", blocks[0].BPM[0], blocks[0].BPM[179])
	}
}

func TestParseRecoveryHRKeepsEveryBPMByte(t *testing.T) {
	start := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	blocks, _, err := parseRecoveryHR(recoveryFrame(start.Unix(), 0, 255), hrWindow(start))
	if err != nil {
		t.Fatalf("parse 0x46: %v", err)
	}
	if len(blocks) != 1 || string(blocks[0].BPM) != "\x00\xff" {
		t.Fatalf("bpm = %x, want the raw bytes", blocks[0].BPM)
	}
}

func TestParseRecoveryHRPrecedence(t *testing.T) {
	start := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	raw := append(recoveryFrame(start.Unix(), 70), recoveryFrame(start.Unix(), 90)...)
	blocks, _, err := parseRecoveryHR(raw, hrWindow(start))
	if err != nil {
		t.Fatalf("parse 0x46: %v", err)
	}
	if len(blocks) != 1 || blocks[0].BPM[0] != 90 {
		t.Fatalf("blocks = %+v, want the later block", blocks)
	}
}

func TestParseRecoveryHRRejectsBrokenFraming(t *testing.T) {
	start := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	overflow := recoveryFrame(start.Unix(), 80)
	overflow[4] = 9
	tests := []struct {
		name   string
		raw    []byte
		code   string
		offset int
	}{
		{name: "short header", raw: []byte{1, 2, 3}, code: ErrCodeInvalidFraming, offset: 0},
		{name: "count exceeds payload", raw: overflow, code: ErrCodeCountOverflow, offset: 0},
		{name: "second block header", raw: append(recoveryFrame(start.Unix(), 80), 1, 2), code: ErrCodeInvalidFraming, offset: 9},
		{name: "second block bpm", raw: append(recoveryFrame(start.Unix(), 80), recoveryFrame(start.Unix(), 80, 81, 82, 83)[:10]...), code: ErrCodeCountOverflow, offset: 9},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			blocks, result, err := parseRecoveryHR(test.raw, hrWindow(start))
			var parseErr *ParseError
			if !errors.As(err, &parseErr) || parseErr.Code != test.code || parseErr.ByteOffset != test.offset {
				t.Fatalf("error = %v, want %s at %d", err, test.code, test.offset)
			}
			if blocks != nil || result.Rows != 0 {
				t.Fatalf("broken framing returned %+v", blocks)
			}
		})
	}
}

func TestRecoveryHRProducesNoTimelineHeartRate(t *testing.T) {
	start := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{health.TypeRecoveryHR: recoveryFrame(start.Unix(), 80, 81)}, hrWindow(start))
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	if len(batch.Observations.HeartRate) != 0 || len(batch.Observations.RecoveryHR) != 1 {
		t.Fatalf("observations = %+v", batch.Observations)
	}
}
