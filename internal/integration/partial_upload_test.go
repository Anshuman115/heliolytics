package integration

import (
	"encoding/binary"
	"encoding/hex"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/rebuild"
	"github.com/Anshuman115/heliolytics/internal/testutil"
)

func replayIntoFreshDB(t *testing.T, source *stack) *stack {
	t.Helper()
	dsn := testutil.NewDB(t)
	target := stackOn(t, openStore(t, dsn), dsn)
	scope := rebuild.Scope{
		Source: scopeFor(t, source.sql.Config().ConnString()),
		Target: scopeFor(t, dsn),
	}
	if err := rebuild.All(t.Context(), source.db, target.db, scope, testLogger(t)); err != nil {
		t.Fatal(err)
	}
	return target
}

func TestRetryAfterOverlapReturnsOriginalResponse(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 17, 0, 0, 0, 0, time.UTC)
	session := sessionPart(t, "first", at, at)
	catalog := catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(at)})
	blobs := map[string][]byte{"0x01": activityMinute(75, 4)}
	first := s.uploadOK(t, session, catalog, blobs)
	if through := first.Types["0x01"].DataThrough; through == nil || !through.Equal(at) {
		t.Fatalf("original response: %+v", first)
	}
	s.uploadOK(t, sessionPart(t, "newer", at, at.Add(time.Hour)), catalog,
		map[string][]byte{"0x01": activityMinute(77, 10)})

	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		if retry := db.uploadOK(t, session, catalog, blobs); !reflect.DeepEqual(first, retry) {
			t.Fatalf("retry after overlap: %+v, want %+v", retry, first)
		}
		if day := db.daily(t, "2026-06-17"); day.Steps == nil || *day.Steps != 10 {
			t.Fatalf("retry displaced newer steps: %v", day.Steps)
		}
	}
}

func TestMixedUploadRejectsEntireTruncatedTypeOnly(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	var epoch [4]byte
	binary.LittleEndian.PutUint32(epoch[:], uint32(at.Unix()))
	blobs := map[string][]byte{
		"0x38": append(epoch[:], 0, 16, 0, 0),
		"0x49": append(epoch[:], 100, 50, 1),
	}
	session := sessionPart(t, "mixed", at, at)
	catalog := catalogPart(t, catalogEntry{Code: "0x38"}, catalogEntry{Code: "0x49"})
	first := s.uploadOK(t, session, catalog, blobs)
	bad := first.Types["0x49"]
	if first.Complete || bad.Status != "partial" || bad.Rows != 0 || bad.DataThrough != nil ||
		!slices.Contains(bad.Warnings, "type_rejected key=0x49 reason=invalid_framing offset=6") {
		t.Fatalf("truncated HRV: %+v", first)
	}
	if good := first.Types["0x38"]; good.Status != "accepted" || good.Rows != 1 || good.DataThrough == nil || !good.DataThrough.Equal(at) {
		t.Fatalf("respiration: %+v", good)
	}
	if retry := s.uploadOK(t, session, catalog, blobs); !reflect.DeepEqual(first, retry) {
		t.Fatalf("retry changed result: %+v vs %+v", first, retry)
	}
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		if db.count(t, "hrv_samples") != 0 || db.count(t, "resp_samples") != 1 {
			t.Fatal("a truncated type leaked its prefix or erased its sibling")
		}
		raw := db.rawHex(t, "mixed")
		for key, data := range blobs {
			if raw[key] != hex.EncodeToString(data) {
				t.Fatalf("stored bytes differ for %s", key)
			}
		}
	}
}
