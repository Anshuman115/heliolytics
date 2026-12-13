package integration

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

type liveActivityPoint struct {
	ReceivedAt   string `json:"receivedAt"`
	SessionID    string `json:"sessionId"`
	EntryIndex   int    `json:"entryIndex"`
	Source       string `json:"source"`
	Status       *int   `json:"status"`
	Flags        int    `json:"flags"`
	Steps        int64  `json:"steps"`
	Running      *int64 `json:"running"`
	Walking      *int64 `json:"walking"`
	DistanceM    *int64 `json:"distanceM"`
	CaloriesKcal *int64 `json:"caloriesKcal"`
	GaitRaw      []byte `json:"gaitRaw"`
}

func (s *stack) liveActivityRows(t *testing.T) string {
	t.Helper()
	return s.queryText(t, `SELECT coalesce(jsonb_agg(jsonb_build_object(
		'session', session_id, 'index', entry_index, 'source', source, 'status', status,
		'flags', flags, 'steps', steps, 'running', running, 'walking', walking,
		'distance', distance_m, 'calories', calories_kcal, 'gait', encode(gait_raw, 'hex'),
		'raw', encode(raw, 'hex'), 'day', day_key
	) ORDER BY received_at, session_id, entry_index), '[]')::text FROM live_activity_snapshots`)
}

func TestLiveActivitySnapshotsFromProbe(t *testing.T) {
	s := newStack(t)
	catalog := catalogPart(t, catalogEntry{Code: "probe"})
	reply := `{"kind":"live_activity","receivedAt":"2026-06-21T05:46:39Z","hex":"04010c7c0e0000090a0000e8020000"}`
	push := `{"kind":"live_activity","receivedAt":"2026-06-21T06:00:00Z","hex":"070ced000000b10000000e000000"}`
	probe := probePart(t, reply, push)
	at := time.Date(2026, 6, 21, 5, 0, 0, 0, time.UTC)
	s.uploadOK(t, sessionPart(t, "live-activity", at, at.Add(time.Hour)), catalog, map[string][]byte{"probe": probe})

	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		rows, err := db.db.ListLiveActivity(t.Context(), "2026-06-21", "2026-06-21")
		if err != nil {
			t.Fatalf("list live activity: %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("rows = %d, want 2", len(rows))
		}
		first := rows[0]
		if first.Source != "reply" || first.Status == nil || *first.Status != 1 || first.Flags != 0x0c ||
			first.Steps != 3708 || first.Running != nil || first.Walking != nil ||
			first.DistanceM == nil || *first.DistanceM != 2569 ||
			first.CaloriesKcal == nil || *first.CaloriesKcal != 744 {
			t.Fatalf("reply row = %+v", first)
		}
		second := rows[1]
		if second.Source != "push" || second.Status != nil || second.Steps != 237 ||
			second.DistanceM == nil || *second.DistanceM != 177 ||
			second.CaloriesKcal == nil || *second.CaloriesKcal != 14 {
			t.Fatalf("push row = %+v", second)
		}
		latest, err := db.db.LatestLiveActivity(t.Context(), "2026-06-21")
		if err != nil || latest == nil || latest.Steps != 237 {
			t.Fatalf("latest = %+v err=%v, want the push", latest, err)
		}
		if none, err := db.db.LatestLiveActivity(t.Context(), "2026-06-20"); err != nil || none != nil {
			t.Fatalf("latest of an empty day = %+v err=%v, want nil", none, err)
		}
		// The served daily steps come from 0x01, never a snapshot total.
		recorder := db.get(t, phoneKid, "/api/daily-metrics", "from=2026-06-21&to=2026-06-21")
		if recorder.Code != http.StatusOK {
			t.Fatalf("daily metrics status %d: %s", recorder.Code, recorder.Body.String())
		}
		var body struct {
			Days []struct {
				Steps *int `json:"steps"`
			} `json:"days"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode daily metrics: %v", err)
		}
		for _, day := range body.Days {
			if day.Steps != nil {
				t.Fatalf("daily steps = %d, want null without 0x01", *day.Steps)
			}
		}
	}
}

func TestLiveActivityPartialPairKeepsRaw(t *testing.T) {
	s := newStack(t)
	probe := probePart(t,
		`{"kind":"live_activity","receivedAt":"2026-06-21T06:00:00Z","hex":"071405000000aabbcc"}`,
		`{"kind":"live_activity","receivedAt":"2026-06-21T06:00:01Z","hex":"071005000000ddee"}`)
	at := time.Date(2026, 6, 21, 6, 0, 0, 0, time.UTC)
	result := s.uploadOK(t, sessionPart(t, "live-partial", at, at), catalogPart(t, catalogEntry{Code: "probe"}),
		map[string][]byte{"probe": probe})
	p := result.Types["probe"]
	if p.Status != "accepted" || p.Rows != 2 || len(p.Warnings) != 1 || !strings.HasPrefix(p.Warnings[0], "live_activity_partial_pair offset=") {
		t.Fatalf("probe result = %+v", p)
	}
	rows, err := s.db.ListLiveActivity(t.Context(), "2026-06-21", "2026-06-21")
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %d err=%v, want 2", len(rows), err)
	}
	partial := rows[0]
	if partial.DistanceM != nil || partial.CaloriesKcal != nil || partial.GaitRaw != nil ||
		hex.EncodeToString(partial.Raw) != "071405000000aabbcc" {
		t.Fatalf("partial row = %+v raw=%x", partial, partial.Raw)
	}
	if gait := rows[1]; gait.GaitRaw == nil || hex.EncodeToString(gait.GaitRaw) != "ddee" || gait.DistanceM != nil {
		t.Fatalf("gait row = %+v", gait)
	}
}

func TestLiveActivityTruncatedIsPartial(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	catalog := catalogPart(t, catalogEntry{Code: "probe"}, catalogEntry{Code: "0x01", RoundStart: istWallClock(at)})
	probe := probePart(t,
		`{"kind":"live_activity","receivedAt":"2026-06-22T06:00:00Z","hex":"070c010000"}`,
		`{"kind":"live_activity","receivedAt":"2026-06-22T06:00:01Z","hex":"070001000000"}`)
	blobs := map[string][]byte{"probe": probe, "0x01": activityMinute(83, 17)}
	session := sessionPart(t, "live-truncated", at, at)
	recorder := s.upload(t, phoneKid, session, catalog, blobs)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	result := decodeResult(t, recorder)
	p := result.Types["probe"]
	if result.Complete || p.Status != "partial" || p.Rows != 0 || p.DataThrough != nil || len(p.Warnings) != 1 ||
		!strings.HasPrefix(p.Warnings[0], "type_rejected key=probe reason=live_activity_malformed offset=") {
		t.Fatalf("truncated live activity: %+v", result)
	}
	if sibling := result.Types["0x01"]; sibling.Status != "accepted" || sibling.DataThrough == nil {
		t.Fatalf("sibling type: %+v", sibling)
	}
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		if n := db.count(t, "live_activity_snapshots"); n != 0 {
			t.Fatalf("live activity rows = %d, want 0", n)
		}
		if n := db.countWhere(t, "transfer_cursors", "part_key = 'probe'"); n != 0 {
			t.Fatalf("probe cursor advanced by %d, want 0", n)
		}
		if raw := db.rawHex(t, "live-truncated"); raw["probe"] != hex.EncodeToString(probe) || raw["0x01"] == "" {
			t.Fatalf("raw bytes changed: %v", raw)
		}
		if day := db.daily(t, "2026-06-22"); day.Steps == nil || *day.Steps != 17 {
			t.Fatal("truncated live activity erased the sibling minutes")
		}
	}
}
