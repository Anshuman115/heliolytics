package parse

import (
	"bytes"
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

func TestParseRecoveryHRCountsBlocks(t *testing.T) {
	start := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name          string
		raw           []byte
		rows, flagged int
	}{
		{"two tracks", append(recoveryFrame(start.Unix(), 80, 78, 75), recoveryFrame(start.Add(time.Hour).Unix(), 90, 88)...), 2, 0},
		{"repeated track", append(recoveryFrame(start.Unix(), 70), recoveryFrame(start.Unix(), 90)...), 1, 0},
		{"outside window", recoveryFrame(1704067199, 70), 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := parseRecoveryHR(tc.raw, hrWindow(start))
			if err != nil || result.Status != statusAccepted || result.Rows != tc.rows || result.Flagged != tc.flagged || result.Dropped != 0 {
				t.Fatalf("result = %+v err = %v", result, err)
			}
		})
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
			result, err := parseRecoveryHR(test.raw, hrWindow(start))
			var parseErr *ParseError
			if !errors.As(err, &parseErr) || parseErr.Code != test.code || parseErr.ByteOffset != test.offset {
				t.Fatalf("error = %v, want %s at %d", err, test.code, test.offset)
			}
			if result.Rows != 0 {
				t.Fatalf("broken framing returned %+v", result)
			}
		})
	}
}

func TestRecoveryHRBlockOfAWorkout(t *testing.T) {
	start := time.Date(2026, 7, 26, 0, 0, 0, 0, time.UTC)
	other := recoveryFrame(start.Add(time.Hour).Unix(), 90)
	mine := append(recoveryFrame(start.Unix(), 80), recoveryFrame(start.Unix(), 81, 82)...)
	for _, tc := range []struct {
		name string
		raw  []byte
		want []byte
	}{
		{"last block of the track", append(append([]byte{}, other...), mine...), []byte{81, 82}},
		{"no block of the track", other, nil},
		{"broken bytes", append(append([]byte{}, mine...), 1, 2), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := RecoveryHR(tc.raw, start)
			if !bytes.Equal(got, tc.want) || ok != (tc.want != nil) {
				t.Fatalf("RecoveryHR = %v %v, want %v", got, ok, tc.want)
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
	if len(batch.Observations.HeartRate) != 0 {
		t.Fatalf("observations = %+v", batch.Observations)
	}
}
