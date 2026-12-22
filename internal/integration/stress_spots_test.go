package integration

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"
)

func stressSpot(at time.Time, value byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(at.Unix())), value)
}

func TestStressSpotsUploadAndReplay(t *testing.T) {
	s := newStack(t)
	at := time.Unix(1782020813, 0).UTC()
	minute := at.Truncate(time.Minute)
	nextDay := minute.Add(24 * time.Hour)
	cat13 := []byte(`{"chunked":[{"code":"0x13","status":"ok","roundStart":"` + istWallClock(minute) + `"}]}`)
	cat12 := []byte(`{"chunked":[{"code":"0x12","status":"ok","cursor":"2026-06-22T07:00:00Z"}]}`)
	assertAverage := func(db *stack) {
		t.Helper()
		resp := db.get(t, dashboardClient, "/api/daily-metrics", "from=2026-06-21&to=2026-06-22")
		var body struct {
			Days []struct {
				DayKey    string   `json:"dayKey"`
				StressAvg *float64 `json:"stressAvg"`
			} `json:"days"`
		}
		if resp.Code != http.StatusOK {
			t.Fatalf("daily status = %d: %s", resp.Code, resp.Body)
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Days) != 1 || body.Days[0].DayKey != "2026-06-21" || body.Days[0].StressAvg == nil || *body.Days[0].StressAvg != 20 {
			t.Fatalf("daily response = %s, want only June 21 with stressAvg 20", resp.Body)
		}
	}
	s.uploadOK(t, sessionPart(t, "stress-minutes", minute, minute.Add(time.Hour)), cat13, map[string][]byte{"0x13": {40, 0}})
	assertAverage(s)

	raw := stressSpot(at, 37)
	raw = append(raw, stressSpot(at.Add(time.Minute), 254)...)
	raw = append(raw, stressSpot(minute, 0)...)
	raw = append(raw, stressSpot(nextDay, 88)...)
	res := s.uploadOK(t, sessionPart(t, "stress-spots", minute, nextDay.Add(time.Hour)), cat12, map[string][]byte{"0x12": raw})
	if r := res.Types["0x12"]; !res.Complete || r.Rows != 3 || r.DataThrough != nil {
		t.Fatalf("spot upload = %+v", res)
	}
	s.uploadOK(t, sessionPart(t, "stress-flagged", minute, nextDay.Add(2*time.Hour)), cat13, map[string][]byte{"0x13": {254}})

	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		assertAverage(db)
		want := []string{"1782020760:0x12:0:false", "1782020760:0x13:40:false", "1782020760:0x13:254:true", "1782020813:0x12:37:false", "1782020820:0x13:0:false", "1782020873:0x12:254:true", "1782107160:0x12:88:false"}
		got := db.queryStrings(t, `SELECT concat(EXTRACT(EPOCH FROM sampled_at)::bigint, ':', source, ':', stress, ':', out_of_range::text) FROM stress_samples ORDER BY sampled_at, source, out_of_range`)
		if !slices.Equal(got, want) {
			t.Fatalf("stored stress = %v, want %v", got, want)
		}
		spots, err := db.db.ListStressSpots(t.Context(), minute, nextDay)
		if err != nil || len(spots) != 2 || spots[0].Stress != 0 || spots[1].Stress != 37 {
			t.Fatalf("eligible spots = %+v, err %v", spots, err)
		}
		if keys := db.queryStrings(t, `SELECT day_key::text FROM canonical_day_keys ORDER BY day_key`); !slices.Equal(keys, []string{"2026-06-21"}) {
			t.Fatalf("canonical days = %v", keys)
		}
		cov, err := db.db.GetCoverage(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, measured := cov.Types["0x12"]; measured || !cov.Cursors["0x12"].Equal(time.Date(2026, 6, 22, 7, 0, 0, 0, time.UTC)) || cov.Types["0x13"] == nil || !cov.Types["0x13"].Equal(minute.Add(time.Minute)) {
			t.Fatalf("stress coverage = %+v", cov)
		}
	}
}

func TestMalformedStressSpotsPreserveMinuteSibling(t *testing.T) {
	s := newStack(t)
	at := time.Unix(1782020813, 0).UTC()
	raw := append(stressSpot(at, 37), stressSpot(at.Add(time.Minute), 52)...)
	raw = append(raw, 1, 2)
	catalog := []byte(`{"chunked":[{"code":"0x12","status":"ok","cursor":"2026-06-21T07:00:00Z"},{"code":"0x13","status":"ok","roundStart":"` + istWallClock(at.Truncate(time.Minute)) + `"}]}`)
	res := s.uploadOK(t, sessionPart(t, "stress-bad", at, at.Add(time.Hour)), catalog, map[string][]byte{"0x12": raw, "0x13": {42}})
	bad := res.Types["0x12"]
	if res.Complete || bad.Status != "partial" || bad.Rows != 0 || !slices.Contains(bad.Warnings, "type_rejected key=0x12 reason=invalid_framing offset=10") {
		t.Fatalf("malformed upload = %+v", res)
	}
	if got := s.rawHex(t, "stress-bad")["0x12"]; got != hex.EncodeToString(raw) {
		t.Fatalf("raw 0x12 = %q", got)
	}
	if got := s.queryStrings(t, `SELECT concat(source, ':', stress) FROM stress_samples`); !slices.Equal(got, []string{"0x13:42"}) {
		t.Fatalf("decoded stress = %v", got)
	}
	cov, err := s.db.GetCoverage(t.Context())
	if err != nil || !cov.Cursors["0x12"].IsZero() {
		t.Fatalf("malformed spot cursor = %v, err %v", cov.Cursors["0x12"], err)
	}
}
