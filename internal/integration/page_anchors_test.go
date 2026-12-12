package integration

import (
	"net/http"
	"testing"
	"time"
)

func TestPageMetadataBeforeCommit(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	session := sessionPart(t, "pages", at, at)
	blobs := map[string][]byte{"0x01": activityMinute(76, 20), "0x07": {1, 2}}
	for _, entry := range []string{
		`{"code":"0x07","roundSegments":[{"byteOffset":0},{"byteOffset":2}]}`,
		`{"code":"0x07","roundSegments":[{"byteOffset":0,"expansionHex":"abg0"}]}`,
		`{"code":"0x07","roundSegments":[{"byteOffset":0,"workoutTrackId":123}]}`,
		`{"code":"0x06","roundSegments":[{"byteOffset":0,"workoutTrackId":4294967296}]}`,
	} {
		catalog := []byte(`{"chunked":[{"code":"0x01","roundStart":"2026-06-22T11:30:00"},` + entry + `]}`)
		resp := s.upload(t, phoneKid, session, catalog, blobs)
		if resp.Code != http.StatusUnprocessableEntity || errorCode(t, resp) != "invalid_catalog" || s.count(t, "sync_sessions") != 0 {
			t.Fatalf("%s: %d %s", entry, resp.Code, resp.Body)
		}
	}
	catalog := []byte(`{"chunked":[{"code":"0x01","roundSegments":[{"byteOffset":0,"roundStart":"2026-06-22T10:30:00","headerTime":"2026-06-22T06:00:00Z"}]},{"code":"0x06","status":"empty"},{"code":"0x05","status":"rejected"}]}`)
	result := s.uploadOK(t, session, catalog, blobs)
	if through := result.Types["0x01"].DataThrough; through == nil || !through.Equal(at) || len(result.Types) != 2 {
		t.Fatalf("unexpected activity time or absent parts reported: %+v", result)
	}
}
