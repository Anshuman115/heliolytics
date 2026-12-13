package parse

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

const probeTestTime = "2026-06-22T11:16:39+05:30"

func TestParseProbeReturnsEntriesInOrder(t *testing.T) {
	raw := `[
		{"kind":"battery","receivedAt":"` + probeTestTime + `","hex":"040f28"},
		{"kind":"live_activity","receivedAt":"` + probeTestTime + `","hex":"04010c7c"},
		{"kind":"auth_info","receivedAt":"` + probeTestTime + `","hex":"10000101020000"},
		{"kind":"connection_size","receivedAt":"` + probeTestTime + `","hex":"02f400"},
		{"kind":"sport_list","receivedAt":"` + probeTestTime + `","hex":"0a01"},
		{"kind":"battery_version","receivedAt":"` + probeTestTime + `","hex":"01"},
		{"kind":"future_reply","receivedAt":"` + probeTestTime + `","hex":"ff","endpoint":41}]`
	entries, result, err := parseProbe([]byte(raw))
	if err != nil {
		t.Fatalf("parse probe: %v", err)
	}
	wantKinds := []string{
		"battery", "live_activity", "auth_info", "connection_size",
		"sport_list", "battery_version", "future_reply",
	}
	wantBytes := [][]byte{
		{0x04, 0x0f, 0x28},
		{0x04, 0x01, 0x0c, 0x7c},
		{0x10, 0x00, 0x01, 0x01, 0x02, 0x00, 0x00},
		{0x02, 0xf4, 0x00},
		{0x0a, 0x01},
		{0x01},
		{0xff},
	}
	if len(entries) != len(wantKinds) {
		t.Fatalf("entries = %d, want %d", len(entries), len(wantKinds))
	}
	wantTime, err := time.Parse(time.RFC3339, probeTestTime)
	if err != nil {
		t.Fatalf("parse test time: %v", err)
	}
	for i, entry := range entries {
		if entry.Kind != wantKinds[i] {
			t.Errorf("entry %d kind = %q, want %q", i, entry.Kind, wantKinds[i])
		}
		if !entry.ReceivedAt.Equal(wantTime) {
			t.Errorf("entry %d time = %s, want %s", i, entry.ReceivedAt, wantTime)
		}
		if !bytes.Equal(entry.Bytes, wantBytes[i]) {
			t.Errorf("entry %d bytes = %x, want %x", i, entry.Bytes, wantBytes[i])
		}
	}
	if entries[6].Endpoint == nil || *entries[6].Endpoint != 41 {
		t.Fatalf("entry 6 endpoint = %v, want 41", entries[6].Endpoint)
	}
	if entries[0].Endpoint != nil {
		t.Fatalf("entry 0 endpoint = %v, want absent", *entries[0].Endpoint)
	}
	if result.Status != statusAccepted || result.Rows != len(wantKinds) || len(result.Warnings) != 0 {
		t.Fatalf("result = %+v, want accepted with %d rows and no warnings", result, len(wantKinds))
	}
}

func TestParseProbeKeepsAnEmptyHex(t *testing.T) {
	raw := `[{"kind":"battery","receivedAt":"` + probeTestTime + `","hex":""}]`
	entries, result, err := parseProbe([]byte(raw))
	if err != nil {
		t.Fatalf("parse probe: %v", err)
	}
	if len(entries) != 1 || len(entries[0].Bytes) != 0 {
		t.Fatalf("entries = %+v, want one entry with no bytes", entries)
	}
	if result.Rows != 1 || result.Status != statusAccepted {
		t.Fatalf("result = %+v, want one accepted row", result)
	}
}

func TestParseProbeAcceptsAnEmptyArray(t *testing.T) {
	entries, result, err := parseProbe([]byte(`[]`))
	if err != nil {
		t.Fatalf("parse probe: %v", err)
	}
	if len(entries) != 0 || result.Rows != 0 || result.Status != statusAccepted {
		t.Fatalf("entries = %v result = %+v, want an accepted empty result", entries, result)
	}
}

func TestParseProbeRejectsInvalidHex(t *testing.T) {
	for _, payload := range []string{"abc", "zz", "0g"} {
		t.Run(payload, func(t *testing.T) {
			raw := `[{"kind":"battery","receivedAt":"` + probeTestTime + `","hex":"` + payload + `"}]`
			_, _, err := parseProbe([]byte(raw))
			var parseErr *ParseError
			if !errors.As(err, &parseErr) {
				t.Fatalf("error = %v, want a *ParseError", err)
			}
			if parseErr.Code != ErrCodeMalformedProbe {
				t.Fatalf("code = %s, want %s", parseErr.Code, ErrCodeMalformedProbe)
			}
		})
	}
}

func TestBadProbeFailsOnlyTheProbeType(t *testing.T) {
	for _, payload := range []string{"abc", "zz"} {
		t.Run(payload, func(t *testing.T) {
			raw := make([]byte, 8)
			raw[2], raw[3] = 5, 70
			catalog := Catalog{Chunked: []catalogEntry{{
				Code:       health.TypeActivity,
				RoundStart: "2026-07-25T23:59:00",
			}}}
			batch, err := ParseBlobs(catalog, map[string][]byte{
				health.TypeActivity: raw,
				health.TypeProbe: []byte(`[{"kind":"battery","receivedAt":"2026-06-22T11:16:39Z","hex":"` +
					payload + `"}]`),
			}, catalogWindow())
			if err != nil {
				t.Fatalf("parse blobs: %v", err)
			}
			probe := batch.Types[health.TypeProbe]
			if probe.Status != StatusRejected || len(probe.Warnings) != 1 ||
				probe.Warnings[0].Code != warningTypeRejected || probe.Warnings[0].Reason != ErrCodeMalformedProbe {
				t.Fatalf("probe result = %+v, want rejected with malformed_probe", probe)
			}
			if len(batch.Probe) != 0 {
				t.Fatalf("rejected probe returned %d entries", len(batch.Probe))
			}
			activity, ok := batch.Types[health.TypeActivity]
			if !ok || activity.Status != statusAccepted || activity.Rows != 2 {
				t.Fatalf("activity result = %+v, want one accepted minute", activity)
			}
			if len(batch.Observations.Steps) != 1 || len(batch.Observations.HeartRate) != 1 {
				t.Fatalf("activity observations = %d steps / %d bpm, want one each",
					len(batch.Observations.Steps), len(batch.Observations.HeartRate))
			}
		})
	}
}
