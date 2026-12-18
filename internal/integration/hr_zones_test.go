package integration

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func putProfileOK(t *testing.T, s *stack, body string, want int) {
	t.Helper()
	resp := putProfileReq(t, s, phoneKid, body)
	resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("PUT %s status = %d, want %d", body, resp.StatusCode, want)
	}
}

func TestHRZonesRevisionAndMaxHrBounds(t *testing.T) {
	s := newStack(t)

	before := time.Now().UTC().Truncate(time.Second)
	zones := getJSONMap(t, s, webKid, "/api/hr-zones")
	resolved, err := time.Parse(time.RFC3339, zones["resolvedAt"].(string))
	if err != nil || resolved.Before(before) || resolved.After(time.Now().UTC()) {
		t.Fatalf("resolvedAt = %v (%v), want server time", zones["resolvedAt"], err)
	}
	if zones["zoneStartsPct"] == nil || len(zones["zoneStartsPct"].([]any)) != 5 || zones["zoneStartsPct"].([]any)[4] != 90.0 {
		t.Fatalf("zoneStartsPct = %v", zones["zoneStartsPct"])
	}

	for _, tc := range []struct {
		body     string
		status   int
		revision float64
	}{
		{`{"maxHr":119}`, http.StatusUnprocessableEntity, 0},
		{`{"maxHr":120}`, http.StatusNoContent, 1},
		{`{"maxHr":231}`, http.StatusUnprocessableEntity, 1},
		{`{"maxHr":230}`, http.StatusNoContent, 2},
		{`{"units":"metric"}`, http.StatusNoContent, 3},
	} {
		putProfileOK(t, s, tc.body, tc.status)
		for range 2 {
			zones = getJSONMap(t, s, webKid, "/api/hr-zones")
			if zones["profileRevision"] != tc.revision {
				t.Fatalf("after %s profileRevision = %v, want %v", tc.body, zones["profileRevision"], tc.revision)
			}
		}
	}
	if zones["maxHrBpm"] != 230.0 || zones["source"] != "manual" {
		t.Fatalf("hr-zones = %v, want (230, manual)", zones)
	}
}

func TestHRZonesLearnedRaiseFromStoredReadings(t *testing.T) {
	s := newStack(t)
	ctx := t.Context()
	exec := func(statement string) {
		t.Helper()
		if _, err := s.sql.Exec(ctx, statement); err != nil {
			t.Fatalf("seed %q: %v", statement, err)
		}
	}
	exec(`INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, catalog)
	      VALUES ('hrz', 'AA:BB:CC:DD:EE:FF', now(), now(), '{}')`)

	noon := func(daysAgo int) string {
		return fmt.Sprintf(`((date_trunc('day', now() AT TIME ZONE 'Asia/Kolkata') - interval '%d days' + interval '12 hours') AT TIME ZONE 'Asia/Kolkata')`, daysAgo)
	}
	// Two days peak at 197 and 195 (within 3 bpm); a lone 225 has no neighbour.
	exec(`INSERT INTO heart_rate_samples (sampled_at, source, bpm, session_id, observed_at) VALUES
	  (` + noon(3) + `, '0x01', 197, 'hrz', now()),
	  (` + noon(3) + ` + interval '1 minute', '0x01', 196, 'hrz', now()),
	  (` + noon(5) + `, '0x01', 195, 'hrz', now()),
	  (` + noon(5) + ` + interval '1 minute', '0x01', 194, 'hrz', now()),
	  (` + noon(2) + `, '0x01', 225, 'hrz', now())`)

	assertZones := func(label string, bpm float64, source string) {
		t.Helper()
		zones := getJSONMap(t, s, webKid, "/api/hr-zones")
		if zones["maxHrBpm"] != bpm || zones["source"] != source {
			t.Fatalf("%s: hr-zones = %v, want (%v, %s)", label, zones, bpm, source)
		}
	}

	assertZones("fallback raised", 195, "learned")

	exec(`INSERT INTO pai_records (sampled_at, version, timezone, activity_scores, zone_pai, zone_minutes,
	        daily_pai, total_pai, resting_hr, max_hr, record_index, record_type, sources, session_id, observed_at)
	      VALUES (now(), 1, 0, '{0,0,0,0,0,0,0}', '{0,0,0}', '{0,0,0}', 0, 0, 60, 192, 0, 0, '{0x0D}', 'hrz', now())`)
	assertZones("strap raised", 195, "learned")

	exec(`UPDATE pai_records SET max_hr = 200`)
	assertZones("strap above learned", 200, "strap")

	putProfileOK(t, s, `{"maxHr":185}`, http.StatusNoContent)
	assertZones("manual never raised", 185, "manual")
}
