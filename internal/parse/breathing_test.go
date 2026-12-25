package parse

import (
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func breathingRecord(belong uint32, eventCount byte) []byte {
	raw := make([]byte, breathingRecordSize)
	binary.LittleEndian.PutUint32(raw, belong)
	raw[15] = eventCount
	return raw
}

func TestBreathingRecordValues(t *testing.T) {
	now := time.Date(2026, 7, 26, 12, 0, 0, 0, time.UTC)
	raw := breathingRecord(1782066600, 4)
	nights, result, err := parseBreathing(raw, Catalog{}, Window{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(nights) != 1 {
		t.Fatalf("nights = %d, want 1", len(nights))
	}
	n := nights[0]
	if n.BelongTime.Unix() != 1782066600 || n.EventCount != 4 || n.OutOfRange {
		t.Fatalf("night = %+v", n)
	}
	if result.Status != statusAccepted || result.Rows != 1 || result.Flagged != 0 {
		t.Fatalf("result = %+v", result)
	}

	t.Run("S1 window flags belong time", func(t *testing.T) {
		early := breathingRecord(1704067199, 4)
		nights, result, err := parseBreathing(early, Catalog{}, Window{Now: now})
		if err != nil {
			t.Fatal(err)
		}
		if len(nights) != 1 || !nights[0].OutOfRange || result.Rows != 0 || result.Flagged != 1 {
			t.Fatalf("flagged result = %+v nights=%+v", result, nights)
		}
	})
}

func TestBreathingPageFragmentRejectsOnlyBreathing(t *testing.T) {
	at := time.Date(2026, 7, 26, 6, 0, 0, 0, time.UTC)
	raw := append(breathingRecord(uint32(at.Unix()), 4), 0x01, 0x02, 0x03, 0x04, 0x05)
	respiration := scalarRecord(at.Unix(), 22, 15, 8)
	batch, err := ParseBlobs(Catalog{}, map[string][]byte{
		health.TypeBreathing:   raw,
		health.TypeRespiration: respiration,
	}, Window{Now: at.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	result := batch.Types[health.TypeBreathing]
	want := fmt.Sprintf("type_rejected key=%s reason=invalid_framing offset=2896", health.TypeBreathing)
	if result.Status != StatusRejected || result.Rows != 0 || len(result.Warnings) != 1 ||
		result.Warnings[0].String() != want || len(batch.Observations.SleepOxygenNights) != 0 {
		t.Fatalf("fragment = %+v want %q with no rows", result, want)
	}
	sibling := batch.Types[health.TypeRespiration]
	if sibling.Status != statusAccepted || sibling.Rows != 1 || len(batch.Observations.Resp) != 1 {
		t.Fatalf("sibling = %+v rows=%d", sibling, len(batch.Observations.Resp))
	}
}
