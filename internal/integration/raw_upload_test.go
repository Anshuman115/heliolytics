package integration

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestLargeDiagnosticLogRequiresDedicatedUpload(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	session := sessionPart(t, "log", at, at)
	catalog := catalogPart(t)
	log := make([]byte, 20969472)
	parts := map[string][]byte{"0x07": log, "0x08": {1}}
	mixed := s.upload(t, appClient, session, catalog, parts)
	if mixed.Code != http.StatusRequestEntityTooLarge || errorCode(t, mixed) != "payload_too_large" || s.count(t, "sync_sessions") != 0 {
		t.Fatalf("mixed upload: %d %s", mixed.Code, mixed.Body)
	}
	delete(parts, "0x08")
	s.uploadOK(t, session, catalog, parts)
	got := s.queryText(t, `SELECT encode(sha256,'hex') FROM raw_blobs WHERE session_id='log' AND type_code='0x07'`)
	if got != fmt.Sprintf("%x", sha256.Sum256(log)) {
		t.Fatal("diagnostic upload was truncated or changed")
	}
}

func TestRawUploadPreservesKnownAndUnknownParts(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	parts := map[string][]byte{
		"0x07": {0, 1, 255}, "0x39": {2}, "0x3F": {3}, "0x5A": {4},
		"ch0049_0c": {9, 1, 0}, "ch0022_0c": {13, 1, 0}, "probe": []byte(`[]`),
	}
	for _, id := range []string{"first", "second"} {
		result := s.uploadOK(t, sessionPart(t, id, at, at), []byte(`{"chunked":[]}`), parts)
		if !slices.Equal(result.Warnings, []string{"unknown_part 0x5A"}) {
			t.Fatalf("unknown part warnings: %v", result.Warnings)
		}
		for key, payload := range parts {
			if key != "probe" && key != "ch0022_0c" && result.Types[key].Status != "raw_only" {
				t.Fatalf("%s: %+v", key, result.Types[key])
			}
			got := s.queryText(t, `SELECT encode(sha256,'hex') || ':' || encode(payload,'hex')
				FROM raw_blobs WHERE session_id = $1 AND type_code = $2`, id, key)
			if got != fmt.Sprintf("%x:%x", sha256.Sum256(payload), payload) {
				t.Fatalf("%s: %s bytes or hash changed", id, key)
			}
		}
	}
	if s.count(t, "coverage") != 0 || len(s.dailyKeys(t)) != 0 {
		t.Fatal("raw uploads created measurements")
	}
}
