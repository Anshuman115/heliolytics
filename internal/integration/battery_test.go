package integration

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

type batteryHistoryBody struct {
	Points []struct {
		At             string `json:"at"`
		Level          int    `json:"level"`
		ChargeState    *int   `json:"chargeState"`
		BatteryLifeMin *int64 `json:"batteryLifeMin"`
		ChargeTimeMin  *int   `json:"chargeTimeMin"`
	} `json:"points"`
	DrainPerDayPct   *float64 `json:"drainPerDayPct"`
	Charges14        *int     `json:"charges14"`
	LastFullChargeAt *string  `json:"lastFullChargeAt"`
}

func (s *stack) batteryHistory(t *testing.T, query string) batteryHistoryBody {
	t.Helper()
	recorder := s.get(t, appClient, "/api/battery-history", query)
	if recorder.Code != http.StatusOK {
		t.Fatalf("battery history status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body batteryHistoryBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode battery history %q: %v", recorder.Body.String(), err)
	}
	return body
}

func (s *stack) batteryRows(t *testing.T) string {
	t.Helper()
	var out string
	ctx := t.Context()
	if err := pgx.BeginFunc(ctx, s.sql, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT coalesce(jsonb_agg(jsonb_build_object(
			'session', session_id, 'index', entry_index, 'at', received_at,
			'state', charge_state, 'level', level, 'flagged', out_of_range
		) ORDER BY received_at, session_id, entry_index), '[]')::text FROM battery_readings`).Scan(&out)
	}); err != nil {
		t.Fatalf("battery rows: %v", err)
	}
	return out
}

func probePart(t *testing.T, entries ...string) []byte {
	t.Helper()
	var out []any
	for _, entry := range entries {
		var item map[string]any
		if err := json.Unmarshal([]byte(entry), &item); err != nil {
			t.Fatalf("probe entry %q: %v", entry, err)
		}
		out = append(out, item)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("encode probe: %v", err)
	}
	return encoded
}

func TestBatteryHistoryFromProbe(t *testing.T) {
	s := newStack(t)
	catalog := catalogPart(t, catalogEntry{Code: "probe"})
	discharge := `{"kind":"battery","receivedAt":"2026-06-21T06:00:00Z","hex":"04012800"}`
	charging := `{"kind":"battery","receivedAt":"2026-06-22T06:00:00Z","hex":"04012801"}`
	stillCharging := `{"kind":"battery","receivedAt":"2026-06-22T09:00:00Z","hex":"04012a02"}`
	next := `{"kind":"battery","receivedAt":"2026-06-23T06:00:00Z","hex":"04012600"}`
	module := `{"kind":"battery_version","receivedAt":"2026-06-23T06:00:01Z","hex":"020301"}`
	last := `{"kind":"battery","receivedAt":"2026-06-24T06:00:00Z","hex":"04012400"}`
	flagged := `{"kind":"battery","receivedAt":"2026-06-24T07:00:00Z","hex":"04016505"}`
	probe := probePart(t, discharge, charging, stillCharging, next, module, last, flagged)
	at := time.Date(2026, 6, 21, 6, 0, 0, 0, time.UTC)
	result := s.uploadOK(t, sessionPart(t, "battery", at, at.Add(72*time.Hour)), catalog, map[string][]byte{"probe": probe})
	if p := result.Types["probe"]; p.Rows != 7 || p.Flagged != 1 || p.Status != "accepted" {
		t.Fatalf("probe result: %+v", p)
	}

	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		if n := db.count(t, "battery_readings"); n != 6 {
			t.Fatalf("battery_readings = %d, want 6", n)
		}
		if n := db.count(t, "battery_module_info"); n != 1 {
			t.Fatalf("battery_module_info = %d, want 1", n)
		}
		if n := db.countWhere(t, "battery_readings", "out_of_range"); n != 1 {
			t.Fatalf("flagged battery readings = %d, want 1", n)
		}
		body := db.batteryHistory(t, "from=2026-06-21&to=2026-06-24")
		if len(body.Points) != 5 {
			t.Fatalf("points = %+v, want 5 served", body.Points)
		}
		if body.Points[0].At != "2026-06-21T06:00:00Z" || body.Points[0].Level != 40 ||
			body.Points[0].ChargeState == nil || *body.Points[0].ChargeState != 0 {
			t.Fatalf("first point = %+v", body.Points[0])
		}
		if body.Points[4].Level != 36 || body.Points[4].BatteryLifeMin != nil || body.Points[4].ChargeTimeMin != nil {
			t.Fatalf("last point = %+v", body.Points[4])
		}
		if body.Charges14 == nil || *body.Charges14 != 1 {
			t.Fatalf("charges14 = %v, want 1", body.Charges14)
		}
		if body.DrainPerDayPct == nil || *body.DrainPerDayPct != 2 {
			t.Fatalf("drainPerDayPct = %v, want 2 (2 pct over one day)", body.DrainPerDayPct)
		}
		if body.LastFullChargeAt != nil {
			t.Fatalf("lastFullChargeAt = %v, want null", *body.LastFullChargeAt)
		}
	}
}

func TestBatteryHistoryReuploadIsIdempotent(t *testing.T) {
	s := newStack(t)
	catalog := catalogPart(t, catalogEntry{Code: "probe"})
	probe := probePart(t,
		`{"kind":"battery","receivedAt":"2026-06-21T06:00:00Z","hex":"04012800"}`,
		`{"kind":"battery_version","receivedAt":"2026-06-21T06:00:01Z","hex":"020301"}`)
	at := time.Date(2026, 6, 21, 6, 0, 0, 0, time.UTC)
	session := sessionPart(t, "battery-retry", at, at)
	first := s.uploadOK(t, session, catalog, map[string][]byte{"probe": probe})
	rows := s.batteryRows(t)
	second := s.uploadOK(t, session, catalog, map[string][]byte{"probe": probe})
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("retry changed the response: %+v vs %+v", second, first)
	}
	if after := s.batteryRows(t); after != rows {
		t.Fatalf("retry changed battery rows: %s vs %s", after, rows)
	}
	if n := s.count(t, "battery_readings"); n != 1 {
		t.Fatalf("battery_readings = %d, want 1", n)
	}
}

func TestBatteryProbeTruncatedReplyIsPartial(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	catalog := catalogPart(t, catalogEntry{Code: "probe"}, catalogEntry{Code: "0x01", RoundStart: istWallClock(at)})
	probe := probePart(t,
		`{"kind":"battery","receivedAt":"2026-06-22T06:00:00Z","hex":"040f2800b2"}`,
		`{"kind":"battery","receivedAt":"2026-06-22T06:00:01Z","hex":"04012800"}`,
		`{"kind":"battery_version","receivedAt":"2026-06-22T06:00:02Z","hex":"020301"}`)
	blobs := map[string][]byte{"probe": probe, "0x01": activityMinute(83, 17)}
	session := sessionPart(t, "battery-truncated", at, at)
	recorder := s.upload(t, appClient, session, catalog, blobs)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	result := decodeResult(t, recorder)
	p := result.Types["probe"]
	if result.Complete || p.Status != "partial" || p.Rows != 0 || p.DataThrough != nil || len(p.Warnings) != 1 ||
		!strings.HasPrefix(p.Warnings[0], "type_rejected key=probe reason=battery_entry_malformed offset=") {
		t.Fatalf("truncated battery reply: %+v", result)
	}
	if sibling := result.Types["0x01"]; sibling.Status != "accepted" || sibling.DataThrough == nil {
		t.Fatalf("sibling type: %+v", sibling)
	}
	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		if n := db.count(t, "battery_readings") + db.count(t, "battery_module_info"); n != 0 {
			t.Fatalf("decoded battery rows = %d, want 0", n)
		}
		if raw := db.rawHex(t, "battery-truncated"); raw["probe"] != hex.EncodeToString(probe) || raw["0x01"] == "" {
			t.Fatalf("raw bytes changed: %v", raw)
		}
		if day := db.daily(t, "2026-06-22"); day.Steps == nil || *day.Steps != 17 {
			t.Fatal("truncated battery reply erased the sibling minutes")
		}
	}
}

func TestBatteryHistoryChargeBoundaryAndPredecessor(t *testing.T) {
	s := newStack(t)
	catalog := catalogPart(t, catalogEntry{Code: "probe"})
	// Discharged before the 14-day window, charged inside it, then discharged.
	probe := probePart(t,
		`{"kind":"battery","receivedAt":"2026-05-21T06:00:00Z","hex":"04014000"}`,
		`{"kind":"battery","receivedAt":"2026-06-04T06:00:00Z","hex":"04014101"}`,
		`{"kind":"battery","receivedAt":"2026-06-05T06:00:00Z","hex":"04014000"}`,
		`{"kind":"battery","receivedAt":"2026-06-06T06:00:00Z","hex":"04013f00"}`)
	at := time.Date(2026, 5, 21, 23, 0, 0, 0, time.UTC)
	s.uploadOK(t, sessionPart(t, "battery-window", at, at.Add(15*24*time.Hour)), catalog, map[string][]byte{"probe": probe})

	body := s.batteryHistory(t, "from=2026-06-03&to=2026-06-06")
	if body.Charges14 == nil || *body.Charges14 != 1 {
		t.Fatalf("charges14 = %v, want 1 across the window boundary", body.Charges14)
	}
	if body.DrainPerDayPct == nil || *body.DrainPerDayPct != 1 {
		t.Fatalf("drainPerDayPct = %v, want 1 (1 pct over one day after charging)", body.DrainPerDayPct)
	}
	if gap := s.batteryHistory(t, "from=2026-06-04&to=2026-06-05"); gap.DrainPerDayPct != nil {
		t.Fatalf("drainPerDayPct across charging = %v, want null", *gap.DrainPerDayPct)
	}
	empty := s.batteryHistory(t, "from=2025-01-01&to=2025-01-02")
	if empty.Points == nil || len(empty.Points) != 0 || empty.DrainPerDayPct != nil || empty.Charges14 != nil || empty.LastFullChargeAt != nil {
		t.Fatalf("empty range = %+v, want an empty body with null summaries", empty)
	}
}
