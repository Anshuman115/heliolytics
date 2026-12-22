package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/auth"
)

func putProfileOK(t *testing.T, s *stack, body string, want int) {
	t.Helper()
	resp := putProfileReq(t, s, appClient, body)
	resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("PUT %s status = %d, want %d", body, resp.StatusCode, want)
	}
}

func TestHRZonesRevisionAndMaxHrBounds(t *testing.T) {
	s := newStack(t)

	before := time.Now().UTC().Truncate(time.Second)
	zones := getJSONMap(t, s, dashboardClient, "/api/hr-zones")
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
			zones = getJSONMap(t, s, dashboardClient, "/api/hr-zones")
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
		zones := getJSONMap(t, s, dashboardClient, "/api/hr-zones")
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

func putHRZonesRequest(t *testing.T, s *stack, client auth.Client, body string) int {
	t.Helper()
	rec := s.serve(s.newRequest(t, client, http.MethodPut, "/api/hr-zones", "", []byte(body), "application/json"))
	return rec.Code
}

func hrZonesStarts(t *testing.T, zones map[string]any) [5]int {
	t.Helper()
	raw, err := json.Marshal(zones["zoneStartsPct"])
	if err != nil {
		t.Fatalf("marshal zoneStartsPct: %v", err)
	}
	var starts [5]int
	if err := json.Unmarshal(raw, &starts); err != nil {
		t.Fatalf("decode zoneStartsPct %s: %v", raw, err)
	}
	return starts
}

func TestHRZonesPutStoresStartsAndManualMax(t *testing.T) {
	s := newStack(t)
	custom := [5]int{40, 55, 65, 78, 92}

	zones := getJSONMap(t, s, dashboardClient, "/api/hr-zones")
	if zones["maxHrBpm"] != 190.0 || zones["source"] != "fallback" || zones["profileRevision"] != 0.0 ||
		hrZonesStarts(t, zones) != [5]int{50, 60, 70, 80, 90} {
		t.Fatalf("initial hr-zones = %v", zones)
	}

	body := `{"maxHrBpm":185,"zoneStartsPct":[40,55,65,78,92]}`
	rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/hr-zones", "", []byte(body), "application/json"))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT hr-zones status %d: %s", rec.Code, rec.Body.String())
	}
	var reply map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatalf("decode PUT reply: %v", err)
	}
	if reply["maxHrBpm"] != 185.0 || reply["source"] != "manual" || reply["profileRevision"] != 1.0 ||
		hrZonesStarts(t, reply) != custom {
		t.Fatalf("PUT hr-zones reply = %+v", reply)
	}
	zones = getJSONMap(t, s, dashboardClient, "/api/hr-zones")
	if zones["maxHrBpm"] != 185.0 || zones["source"] != "manual" || zones["profileRevision"] != 1.0 ||
		hrZonesStarts(t, zones) != custom {
		t.Fatalf("GET after PUT hr-zones = %v", zones)
	}

	forbidden := s.serve(s.newRequest(t, dashboardClient, http.MethodPut, "/api/hr-zones", "", []byte(body), "application/json"))
	if forbidden.Code != http.StatusForbidden || errorCode(t, forbidden) != "forbidden" {
		t.Fatalf("web PUT hr-zones status=%d code=%q", forbidden.Code, errorCode(t, forbidden))
	}

	invalid := []string{
		`{"maxHrBpm":185,"zoneStartsPct":[50,60,60,80,90]}`,
		`{"maxHrBpm":185,"zoneStartsPct":[29,50,60,70,90]}`,
		`{"maxHrBpm":185,"zoneStartsPct":[40,55,65,78,100]}`,
		`{"maxHrBpm":119,"zoneStartsPct":[40,55,65,78,92]}`,
		`{"maxHrBpm":231,"zoneStartsPct":[40,55,65,78,92]}`,
	}
	for _, invalidBody := range invalid {
		rec := s.serve(s.newRequest(t, appClient, http.MethodPut, "/api/hr-zones", "", []byte(invalidBody), "application/json"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PUT %s status %d: %s", invalidBody, rec.Code, rec.Body.String())
		}
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("decode error %q: %v", rec.Body.String(), err)
		}
		if envelope.Error.Code == "" || envelope.Error.Message == "" {
			t.Fatalf("PUT %s error = %+v, want code and message", invalidBody, envelope.Error)
		}
		zones = getJSONMap(t, s, dashboardClient, "/api/hr-zones")
		if zones["maxHrBpm"] != 185.0 || zones["source"] != "manual" || zones["profileRevision"] != 1.0 ||
			hrZonesStarts(t, zones) != custom {
			t.Fatalf("after invalid %s hr-zones = %v", invalidBody, zones)
		}
	}

	if status := putHRZonesRequest(t, s, appClient, `{"maxHrBpm":null,"zoneStartsPct":[40,55,65,78,92]}`); status != http.StatusOK {
		t.Fatalf("clear maxHr status = %d", status)
	}
	zones = getJSONMap(t, s, dashboardClient, "/api/hr-zones")
	if zones["maxHrBpm"] != 190.0 || zones["source"] != "fallback" || zones["profileRevision"] != 2.0 ||
		hrZonesStarts(t, zones) != custom {
		t.Fatalf("cleared maxHr hr-zones = %v", zones)
	}

	rebuilt := replayIntoFreshDB(t, s)
	rebuiltZones := getJSONMap(t, rebuilt, dashboardClient, "/api/hr-zones")
	if rebuiltZones["maxHrBpm"] != zones["maxHrBpm"] || rebuiltZones["source"] != zones["source"] ||
		rebuiltZones["profileRevision"] != zones["profileRevision"] || hrZonesStarts(t, rebuiltZones) != custom {
		t.Fatalf("replayed hr-zones = %v, want %v", rebuiltZones, zones)
	}

	if status := putHRZonesRequest(t, s, appClient, `{"maxHrBpm":null,"zoneStartsPct":null}`); status != http.StatusOK {
		t.Fatalf("clear starts status = %d", status)
	}
	zones = getJSONMap(t, s, dashboardClient, "/api/hr-zones")
	if zones["maxHrBpm"] != 190.0 || zones["source"] != "fallback" || zones["profileRevision"] != 3.0 ||
		hrZonesStarts(t, zones) != [5]int{50, 60, 70, 80, 90} {
		t.Fatalf("cleared starts hr-zones = %v", zones)
	}
}
