package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func probeRawSHA(t *testing.T, db *stack, sessionID string) string {
	t.Helper()
	return db.queryText(t, `SELECT encode(sha256, 'hex') FROM raw_blobs
		WHERE session_id = $1 AND type_code = 'probe'`, sessionID)
}

func assertProbeRawKept(t *testing.T, db *stack, sessionID string, payload []byte) {
	t.Helper()
	wantSHA := fmt.Sprintf("%x", sha256.Sum256(payload))
	if got := probeRawSHA(t, db, sessionID); got != wantSHA {
		t.Fatalf("probe raw sha256 = %s, want %s", got, wantSHA)
	}
	if got := db.rawHex(t, sessionID)["probe"]; got != hex.EncodeToString(payload) {
		t.Fatalf("probe raw payload changed for %s", sessionID)
	}
}

func probeCoverageSnap(t *testing.T, db *stack) string {
	t.Helper()
	recorder := db.get(t, appClient, "/api/metrics/coverage", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("coverage status %d: %s", recorder.Code, recorder.Body.String())
	}
	var cov struct {
		HasData     bool               `json:"hasData"`
		DataThrough *string            `json:"dataThrough"`
		Types       map[string]*string `json:"types"`
		Cursors     map[string]string  `json:"cursors"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &cov); err != nil {
		t.Fatalf("decode coverage: %v", err)
	}
	encoded, err := json.Marshal(cov)
	if err != nil {
		t.Fatalf("encode coverage: %v", err)
	}
	return string(encoded)
}

func probeTableDumps(t *testing.T, db *stack) map[string]string {
	t.Helper()
	return map[string]string{
		"battery_readings": db.queryText(t, `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'session', session_id, 'index', entry_index, 'at', received_at, 'source', source,
			'flags', flags, 'level', level, 'state', charge_state, 'last_full', last_full_charge_at,
			'last_charge', last_charge_at, 'last_level', last_charge_level, 'life', battery_life_min,
			'charge_time', charge_time_min, 'raw', encode(raw, 'hex'), 'flagged', out_of_range
		) ORDER BY received_at, session_id, entry_index), '[]')::text FROM battery_readings`),
		"battery_module_info": db.queryText(t, `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'session', session_id, 'index', entry_index, 'at', received_at, 'version', version,
			'trickle', trickle_charge, 'solar', solar_charge, 'raw', encode(raw, 'hex')
		) ORDER BY received_at, session_id, entry_index), '[]')::text FROM battery_module_info`),
		"live_activity_snapshots": db.liveActivityRows(t),
		"strap_auth_info":         deviceRows(t, db, "strap_auth_info"),
		"strap_connection_size":   deviceRows(t, db, "strap_connection_size"),
		"coverage": db.queryText(t, `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'type', type_code, 'through', data_through
		) ORDER BY type_code), '[]')::text FROM coverage`),
		"transfer_cursors": db.queryText(t, `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'part', part_key, 'next', next_start
		) ORDER BY part_key), '[]')::text FROM transfer_cursors`),
		"raw_blobs": db.queryText(t, `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'session', session_id, 'type', type_code, 'sha', encode(sha256, 'hex'),
			'payload', encode(payload, 'hex')
		) ORDER BY session_id, type_code), '[]')::text FROM raw_blobs`),
	}
}

func mixedProbePart(t *testing.T) []byte {
	t.Helper()
	return probePart(t,
		`{"kind":"battery","receivedAt":"2026-06-21T05:46:39Z","hex":"040f2800b2070101051e0016ea0706150b1027163e"}`,
		`{"kind":"battery_version","receivedAt":"2026-06-21T05:46:40Z","hex":"020301"}`,
		`{"kind":"live_activity","receivedAt":"2026-06-21T05:47:00Z","hex":"04010c7c0e0000090a0000e8020000"}`,
		`{"kind":"live_activity","receivedAt":"2026-06-21T05:48:00Z","hex":"070ced000000b10000000e000000"}`,
		`{"kind":"feature_blob","receivedAt":"2026-06-21T05:49:00Z","hex":"0201010101"}`,
		`{"kind":"auth_info","receivedAt":"2026-06-21T05:49:01Z","hex":"1000010102000001010001"}`,
		`{"kind":"connection_size","receivedAt":"2026-06-21T05:49:02Z","hex":"02f400"}`,
		`{"kind":"sport_list","receivedAt":"2026-06-21T05:50:00Z","hex":"0a0102030405","endpoint":77}`,
		`{"kind":"future_reply","receivedAt":"2026-06-21T05:50:01Z","hex":"ff","endpoint":41}`,
		`{"kind":"battery","receivedAt":"2026-06-21T05:50:02Z","hex":""}`,
	)
}

func probeCursorCatalog(t *testing.T, probeCursor, activityCursor string, roundStart string) []byte {
	t.Helper()
	payload := struct {
		Chunked []struct {
			Code       string `json:"code"`
			Status     string `json:"status"`
			RoundStart string `json:"roundStart,omitempty"`
			Cursor     string `json:"cursor"`
		} `json:"chunked"`
	}{Chunked: []struct {
		Code       string `json:"code"`
		Status     string `json:"status"`
		RoundStart string `json:"roundStart,omitempty"`
		Cursor     string `json:"cursor"`
	}{
		{Code: "probe", Status: "ok", Cursor: probeCursor},
		{Code: "0x01", Status: "ok", RoundStart: roundStart, Cursor: activityCursor},
	}}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode catalog: %v", err)
	}
	return encoded
}

func TestProbeSportListRawOnly(t *testing.T) {
	s := newStack(t)
	probe := probePart(t,
		`{"kind":"sport_list","receivedAt":"2026-06-21T05:50:00Z","hex":"0a0102030405","endpoint":77}`)
	at := time.Date(2026, 6, 21, 5, 0, 0, 0, time.UTC)
	result := s.uploadOK(t, sessionPart(t, "sport-list", at, at.Add(time.Hour)),
		catalogPart(t, catalogEntry{Code: "probe"}), map[string][]byte{"probe": probe})
	p := result.Types["probe"]
	if !result.Complete || p.Status != "accepted" || p.Rows != 1 || len(p.Warnings) != 0 {
		t.Fatalf("sport_list probe: %+v", result)
	}
	for _, table := range []string{"battery_readings", "battery_module_info", "live_activity_snapshots", "strap_auth_info", "strap_connection_size"} {
		if n := s.count(t, table); n != 0 {
			t.Fatalf("%s = %d, want 0 for a raw-only sport_list", table, n)
		}
	}
	assertProbeRawKept(t, s, "sport-list", probe)
}

func TestProbeMixedPartRawKeptLive(t *testing.T) {
	s := newStack(t)
	probe := mixedProbePart(t)
	at := time.Date(2026, 6, 21, 5, 0, 0, 0, time.UTC)
	result := s.uploadOK(t, sessionPart(t, "probe-mixed", at, at.Add(time.Hour)),
		catalogPart(t, catalogEntry{Code: "probe"}), map[string][]byte{"probe": probe})
	p := result.Types["probe"]
	if !result.Complete || p.Status != "accepted" || p.Rows != 10 || len(p.Warnings) != 0 {
		t.Fatalf("mixed probe: %+v", result)
	}
	counts := map[string]int{
		"battery_readings":        1,
		"battery_module_info":     1,
		"live_activity_snapshots": 2,
		"strap_auth_info":         1,
		"strap_connection_size":   1,
	}
	for table, want := range counts {
		if n := s.count(t, table); n != want {
			t.Fatalf("%s = %d, want %d", table, n, want)
		}
	}
	body := s.batteryHistory(t, "from=2026-06-21&to=2026-06-21")
	if len(body.Points) != 1 || body.Points[0].Level != 40 ||
		body.Points[0].ChargeState == nil || *body.Points[0].ChargeState != 0 {
		t.Fatalf("battery history points = %+v, want the June reply at level 40", body.Points)
	}
	assertProbeRawKept(t, s, "probe-mixed", probe)
}

func TestProbeMixedPartReplayMatchesLive(t *testing.T) {
	s := newStack(t)
	probe := mixedProbePart(t)
	at := time.Date(2026, 6, 21, 5, 0, 0, 0, time.UTC)
	catalog := probeCursorCatalog(t, "2026-06-22T06:00:00Z", "2026-06-22T06:00:00Z", istWallClock(at))
	blobs := map[string][]byte{
		"probe": probe, "0x01": activityMinute(83, 17), "0x5A": {0x5a, 0x01},
		"ch0049_0c": {9, 1, 0},
	}
	sibling := s.uploadOK(t, sessionPart(t, "probe-mixed", at, at.Add(time.Hour)), catalog, blobs)
	if p := sibling.Types["probe"]; !sibling.Complete || p.Status != "accepted" || p.Rows != 10 || len(p.Warnings) != 0 {
		t.Fatalf("mixed probe with sibling: %+v", sibling)
	}
	if extra := sibling.Types["0x5A"]; extra.Status != "raw_only" {
		t.Fatalf("unknown part: %+v", extra)
	}
	if channel := sibling.Types["ch0049_0c"]; channel.Status != "raw_only" {
		t.Fatalf("channel part: %+v", channel)
	}

	liveDumps := probeTableDumps(t, s)
	liveCoverage := probeCoverageSnap(t, s)
	liveHistory := s.batteryHistory(t, "from=2026-06-21&to=2026-06-21")
	liveHistoryBody := s.get(t, appClient, "/api/battery-history", "from=2026-06-21&to=2026-06-21").Body.String()

	replayed := replayIntoFreshDB(t, s)
	replayDumps := probeTableDumps(t, replayed)
	for table, live := range liveDumps {
		if live == "[]" {
			t.Fatalf("%s dump is empty on live; replay comparison would be vacuous", table)
		}
		if replayDumps[table] != live {
			t.Errorf("%s differs after replay:\nlive:   %s\nreplay: %s", table, live, replayDumps[table])
		}
	}
	if got := probeCoverageSnap(t, replayed); got != liveCoverage {
		t.Errorf("coverage differs after replay:\nlive:   %s\nreplay: %s", liveCoverage, got)
	}
	if got := replayed.batteryHistory(t, "from=2026-06-21&to=2026-06-21"); !reflect.DeepEqual(got, liveHistory) {
		t.Errorf("battery history differs after replay: %+v, want %+v", got, liveHistory)
	}
	if got := replayed.get(t, appClient, "/api/battery-history", "from=2026-06-21&to=2026-06-21").Body.String(); got != liveHistoryBody {
		t.Errorf("battery history body differs after replay:\nlive:   %s\nreplay: %s", liveHistoryBody, got)
	}
	for _, db := range []*stack{s, replayed} {
		if n := db.countWhere(t, "transfer_cursors", "part_key = 'probe'"); n != 1 {
			t.Fatalf("probe cursor rows = %d, want 1", n)
		}
		if n := db.countWhere(t, "transfer_cursors", "part_key = '0x01'"); n != 1 {
			t.Fatalf("0x01 cursor rows = %d, want 1", n)
		}
	}
	assertProbeRawKept(t, replayed, "probe-mixed", probe)
	for _, db := range []*stack{s, replayed} {
		raw := db.rawHex(t, "probe-mixed")
		for code, payload := range blobs {
			if raw[code] != hex.EncodeToString(payload) {
				t.Fatalf("%s raw changed after replay", code)
			}
		}
		if got := db.queryText(t, `SELECT encode(sha256, 'hex') FROM raw_blobs
			WHERE session_id = $1 AND type_code = $2`, "probe-mixed", "0x5A"); got != fmt.Sprintf("%x", sha256.Sum256(blobs["0x5A"])) {
			t.Fatalf("0x5A sha256 changed after replay: %s", got)
		}
	}
}

func TestProbeInvalidAndTruncatedRawKeptLiveAndReplay(t *testing.T) {
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	probeCursor := "2026-06-23T06:00:00Z"
	activityCursor := "2026-06-23T06:00:00Z"
	truncated := probePart(t,
		`{"kind":"battery","receivedAt":"2026-06-22T06:00:00Z","hex":"040f2800b2"}`,
		`{"kind":"battery","receivedAt":"2026-06-22T06:00:01Z","hex":"04012800"}`,
		`{"kind":"battery_version","receivedAt":"2026-06-22T06:00:02Z","hex":"020301"}`)
	tests := []struct {
		name       string
		sessionID  string
		probe      []byte
		wantReason string
	}{
		{name: "invalid json", sessionID: "probe-invalid-json", probe: []byte(`{"kind":`), wantReason: "malformed_probe"},
		{name: "truncated recognized payload", sessionID: "probe-truncated", probe: truncated, wantReason: "battery_entry_malformed"},
	}
	s := newStack(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			catalog := probeCursorCatalog(t, probeCursor, activityCursor, istWallClock(at))
			blobs := map[string][]byte{"probe": tt.probe, "0x01": activityMinute(83, 17)}
			recorder := s.upload(t, appClient, sessionPart(t, tt.sessionID, at, at), catalog, blobs)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			result := decodeResult(t, recorder)
			p := result.Types["probe"]
			if result.Complete || p.Status != "partial" || p.Rows != 0 || p.DataThrough != nil ||
				len(p.Warnings) != 1 || !strings.HasPrefix(p.Warnings[0], "type_rejected key=probe reason="+tt.wantReason+" offset=") {
				t.Fatalf("rejected probe: %+v", result)
			}
			if sibling := result.Types["0x01"]; sibling.Status != "accepted" || sibling.DataThrough == nil {
				t.Fatalf("healthy sibling: %+v", sibling)
			}
		})
	}
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		for _, tt := range tests {
			assertProbeRawKept(t, db, tt.sessionID, tt.probe)
			if raw := db.rawHex(t, tt.sessionID); raw["0x01"] == "" {
				t.Fatalf("healthy sibling raw lost for %s", tt.sessionID)
			}
			if day := db.daily(t, "2026-06-22"); day.Steps == nil || *day.Steps != 17 {
				t.Fatalf("healthy sibling minutes lost for %s", tt.sessionID)
			}
		}
		for _, table := range []string{"battery_readings", "battery_module_info", "live_activity_snapshots", "strap_auth_info", "strap_connection_size"} {
			if n := db.count(t, table); n != 0 {
				t.Fatalf("%s = %d, want 0 for rejected probe parts", table, n)
			}
		}
		if n := db.countWhere(t, "transfer_cursors", "part_key = 'probe'"); n != 0 {
			t.Fatalf("probe cursor advanced by %d, want 0", n)
		}
		recorder := db.get(t, appClient, "/api/metrics/coverage", "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("coverage status %d: %s", recorder.Code, recorder.Body.String())
		}
		var cov struct {
			Types   map[string]*string `json:"types"`
			Cursors map[string]string  `json:"cursors"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &cov); err != nil {
			t.Fatalf("decode coverage: %v", err)
		}
		if _, advanced := cov.Cursors["probe"]; advanced {
			t.Fatalf("coverage cursors advanced probe: %v", cov.Cursors)
		}
		if want := time.Date(2026, 6, 23, 6, 0, 0, 0, time.UTC).Format(time.RFC3339Nano); cov.Cursors["0x01"] != want {
			t.Fatalf("0x01 cursor = %q, want %q", cov.Cursors["0x01"], want)
		}
		if through := cov.Types["0x01"]; through == nil || *through != "2026-06-22T06:00:00Z" {
			t.Fatalf("0x01 coverage = %v, want the healthy sibling watermark", through)
		}
	}
}
