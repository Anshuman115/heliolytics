package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBatteryHistoryOrdersPointsAndExcludesFlagged(t *testing.T) {
	st := testStore(t)
	for _, id := range []string{"battery-a", "battery-b", "battery-c"} {
		seed(t, st, `INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
			VALUES ($1, '02:00:00:00:00:01', '2026-10-01T00:00:00Z', '2026-10-10T00:00:00Z', '{"chunked":[]}'::jsonb)`, id)
	}
	seed(t, st, `INSERT INTO battery_readings
		(session_id, entry_index, received_at, source, flags, level, charge_state,
		 last_full_charge_at, battery_life_min, charge_time_min, raw, observed_at)
		VALUES
		('battery-a', 0, '2026-10-05T02:00:00Z', 'reply', 5, 93, 0,
		 '2026-10-05T01:00:00Z', 600, 40, '\x040500', '2026-10-05T03:00:00Z'),
		('battery-b', 0, '2026-10-06T02:00:00Z', 'push', 1, 84, 0,
		 NULL, NULL, NULL, '\x050184', '2026-10-06T03:00:00Z'),
		('battery-c', 0, '2026-10-08T02:00:00Z', 'reply', 1, 120, 0,
		 NULL, NULL, NULL, '\x040178', '2026-10-08T03:00:00Z')`)

	keys := testKeys()
	mux := newMux(st, testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	req := httptest.NewRequest(http.MethodGet, "/api/battery-history?from=2026-10-04&to=2026-10-10", nil)
	signRequest(t, keys, "web", req, nil)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}

	var body struct {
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
	decodeJSON(t, recorder, &body)
	if len(body.Points) != 2 {
		t.Fatalf("points = %+v, want 2 served", body.Points)
	}
	first, second := body.Points[0], body.Points[1]
	if first.At != "2026-10-05T02:00:00Z" || first.Level != 93 || first.ChargeState == nil || *first.ChargeState != 0 ||
		first.BatteryLifeMin == nil || *first.BatteryLifeMin != 600 || first.ChargeTimeMin == nil || *first.ChargeTimeMin != 40 {
		t.Fatalf("first point = %+v", first)
	}
	if second.At != "2026-10-06T02:00:00Z" || second.Level != 84 || second.ChargeState == nil || *second.ChargeState != 0 ||
		second.BatteryLifeMin != nil || second.ChargeTimeMin != nil {
		t.Fatalf("second point = %+v, want null optionals", second)
	}
	if body.DrainPerDayPct == nil || *body.DrainPerDayPct != 9 {
		t.Fatalf("drainPerDayPct = %v, want 9", body.DrainPerDayPct)
	}
	if body.Charges14 == nil || *body.Charges14 != 0 {
		t.Fatalf("charges14 = %v, want 0", body.Charges14)
	}
	if body.LastFullChargeAt == nil || *body.LastFullChargeAt != "2026-10-05T01:00:00Z" {
		t.Fatalf("lastFullChargeAt = %v", body.LastFullChargeAt)
	}
}

func TestBatteryHistoryEmptyBody(t *testing.T) {
	keys := testKeys()
	mux := newMux(testStore(t), testConfig(keys), (&stubIngest{}).run, (&stubProfile{}).update, newFakeNonces())
	req := httptest.NewRequest(http.MethodGet, "/api/battery-history?from=2026-10-01&to=2026-10-02", nil)
	signRequest(t, keys, "phone", req, nil)
	recorder := serve(mux, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	if got, want := recorder.Body.String(), `{"points":[],"drainPerDayPct":null,"charges14":null,"lastFullChargeAt":null}`+"\n"; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
}
