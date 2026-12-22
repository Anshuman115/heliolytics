package integration

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestConfirmedEmptyDetailAndRejectedTransfer(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC)
	summary, err := hex.DecodeString("00800a03322e3112060880d3dcd1061a02085c3a0308d80400")
	if err != nil {
		t.Fatal(err)
	}
	catalog := []byte(`{"chunked":[
		{"code":"0x05","status":"ok","cursor":"2026-06-21T00:00:01Z"},
		{"code":"0x06","status":"empty","bytes":0,"samples":0,"cursor":"2026-06-21T00:00:01Z"},
		{"code":"0x57","status":"rejected","cursor":"2026-06-21T00:00:01Z"}]}`)
	s.uploadOK(t, sessionPart(t, "pair", at, at.Add(time.Hour)), catalog,
		map[string][]byte{"0x05": summary, "0x57": {0x78}})
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		resp := db.get(t, appClient, "/api/metrics/coverage", "")
		var coverage struct {
			Cursors map[string]time.Time `json:"cursors"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &coverage); err != nil {
			t.Fatal(err)
		}
		want := at.Add(time.Second)
		if len(coverage.Cursors) != 2 || !coverage.Cursors["0x05"].Equal(want) || !coverage.Cursors["0x06"].Equal(want) {
			t.Fatalf("expected only paired workout marks: %s", resp.Body)
		}
		if db.rawHex(t, "pair")["0x57"] != "78" {
			t.Fatal("rejected transfer lost its bytes")
		}
	}
}

func TestPageMetadataBeforeCommit(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	session := sessionPart(t, "pages", at, at)
	blobs := map[string][]byte{"0x01": activityMinute(76, 20), "0x07": {1, 2}}
	for _, entry := range []string{
		`{"code":"0x07","roundSegments":[{"byteOffset":null,"size":null}]}`,
		`{"code":"0x07","roundSegments":[{"byteOffset":0},{"byteOffset":2}]}`,
		`{"code":"0x07","roundSegments":[{"byteOffset":0,"expansionHex":"abg0"}]}`,
		`{"code":"0x07","roundSegments":[{"byteOffset":0,"workoutTrackId":123}]}`,
		`{"code":"0x06","roundSegments":[{"byteOffset":0,"workoutTrackId":4294967296}]}`,
	} {
		catalog := []byte(`{"chunked":[{"code":"0x01","roundStart":"2026-06-22T11:30:00"},` + entry + `]}`)
		resp := s.upload(t, appClient, session, catalog, blobs)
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
