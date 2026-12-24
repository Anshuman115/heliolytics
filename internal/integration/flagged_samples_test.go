package integration

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"
)

func TestFlaggedBackfillPreservesEligibleReadings(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	catalog := catalogPart(t, catalogEntry{Code: "0x49"})
	reading := func(instant time.Time, value byte) []byte {
		return append(binary.LittleEndian.AppendUint32(nil, uint32(instant.Unix())), 22, value)
	}
	last := append(reading(at, 0), reading(at.Add(24*time.Hour), 0)...)
	for _, item := range []struct {
		id      string
		end     time.Time
		data    []byte
		flagged int
	}{
		{"bad-first", at.Add(time.Hour), reading(at, 0), 1},
		{"good", at, reading(at, 42), 0},
		{"bad-last", at.Add(2 * time.Hour), last, 2},
	} {
		result := s.uploadOK(t, sessionPart(t, item.id, at, item.end), catalog, map[string][]byte{"0x49": item.data})
		part := result.Types["0x49"]
		if part.Flagged != item.flagged || part.Dropped != 0 || !result.Complete || (part.DataThrough != nil) != (item.flagged == 0) {
			t.Fatalf("%s: %+v", item.id, result)
		}
	}
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		if db.countWhere(t, "hrv_samples", "out_of_range") != 3 || db.countWhere(t, "hrv_samples", "NOT out_of_range AND rmssd_ms = 42") != 1 {
			t.Fatal("expected all three flagged observations and one eligible winner")
		}
		if days := db.dailyKeys(t); len(days) != 1 || days[0] != "2026-06-22" {
			t.Fatalf("daily keys: %v", days)
		}
		response := db.get(t, appClient, "/api/metrics/coverage", "")
		var coverage struct {
			Types map[string]*string `json:"types"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &coverage); err != nil {
			t.Fatal(err)
		}
		if through := coverage.Types["0x49"]; through == nil || *through != "2026-06-22T06:00:00Z" {
			t.Fatalf("HRV measurement coverage: %s", response.Body)
		}
	}
	stored := s.queryText(t, "SELECT encode(payload, 'hex') FROM raw_blobs WHERE session_id = $1 AND type_code = '0x49'", "bad-last")
	if stored != hex.EncodeToString(last) {
		t.Fatal("flagged bytes are not retained exactly")
	}
}
