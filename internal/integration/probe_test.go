package integration

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestProbeOrderAndMalformedSiblingSurviveReplay(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	catalog := catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(at)})
	data := []byte(`[
		{"kind":"battery","receivedAt":"2026-06-22T06:00:00Z","hex":"040028"},
		{"kind":"connection_size","receivedAt":"2026-06-22T06:00:01Z","hex":""},
		{"kind":"unknown","receivedAt":"2026-06-22T06:00:02Z","hex":"ff"},
		{"kind":"battery","receivedAt":"2026-06-22T06:00:03Z","hex":"040027"}]`)
	bad := bytes.Replace(data, []byte("040027"), []byte("04002"), 1)
	first := s.uploadOK(t, sessionPart(t, "ordered", at, at), catalog, map[string][]byte{"probe": data})
	if p := first.Types["probe"]; !first.Complete || p.Rows != 4 || p.Status != "accepted" || len(p.Warnings) != 0 {
		t.Fatalf("ordered probe: %+v", first)
	}
	second := s.uploadOK(t, sessionPart(t, "corrupt", at, at), catalog, map[string][]byte{"probe": bad, "0x01": activityMinute(83, 17)})
	p := second.Types["probe"]
	if second.Complete || p.Status != "partial" || p.Rows != 0 || len(p.Warnings) != 1 ||
		!strings.HasPrefix(p.Warnings[0], "type_rejected key=probe reason=malformed_probe offset=") {
		t.Fatalf("bad probe: %+v", second)
	}
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		stored := db.queryText(t, "SELECT encode(payload, 'hex') FROM raw_blobs WHERE session_id = $1 AND type_code = 'probe'", "ordered")
		corrupt := db.queryText(t, "SELECT encode(payload, 'hex') FROM raw_blobs WHERE session_id = $1 AND type_code = 'probe'", "corrupt")
		if stored != hex.EncodeToString(data) || corrupt != hex.EncodeToString(bad) {
			t.Fatal("probe order or bytes changed")
		}
		if day := db.daily(t, "2026-06-22"); day.Steps == nil || *day.Steps != 17 {
			t.Fatal("malformed probe erased activity minutes")
		}
	}
}
