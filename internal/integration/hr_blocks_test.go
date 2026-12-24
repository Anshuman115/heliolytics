package integration

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func hrBlockPayload(start time.Time, count uint16, samples ...byte) []byte {
	frame := make([]byte, 6+len(samples))
	binary.LittleEndian.PutUint32(frame[0:], uint32(start.Unix()))
	binary.LittleEndian.PutUint16(frame[4:], count)
	copy(frame[6:], samples)
	return frame
}

func TestHRBlocksUploadIsolationCursorsAndReplay(t *testing.T) {
	s := newStack(t)
	day1 := time.Date(2026, 6, 20, 6, 0, 0, 0, time.UTC) // 2026-06-20 IST (0x01 + 0x57)
	day2 := time.Date(2026, 6, 21, 6, 0, 0, 0, time.UTC) // 2026-06-21 IST (0x57 only)

	cursor1 := "2026-06-20T06:05:00Z"
	raw57 := hrBlockPayload(day1.Add(time.Second), 5, 80, 81, 82, 0xFF, 0xFF)
	raw57 = append(raw57, hrBlockPayload(day2.Add(2*time.Second), 2, 80, 81)...)
	catalog := []byte(`{"chunked":[
		{"code":"0x01","status":"ok","roundStart":"` + istWallClock(day1) + `"},
		{"code":"0x57","status":"ok","cursor":"` + cursor1 + `"}
	]}`)

	res := s.uploadOK(t, sessionPart(t, "s57-valid", day1, day2.Add(time.Hour)), catalog, map[string][]byte{
		"0x01": activityMinute(64, 15),
		"0x57": raw57,
	})
	if !res.Complete {
		t.Fatalf("complete = false: %+v", res)
	}
	if r57 := res.Types["0x57"]; r57.Status != "accepted" || r57.Rows != 5 || r57.Dropped != 2 || r57.DataThrough != nil {
		t.Fatalf("0x57 result = %+v, want accepted 5 rows, 2 dropped, nil dataThrough", r57)
	}

	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		covResp := db.get(t, dashboardClient, "/api/metrics/coverage", "")
		if covResp.Code != http.StatusOK {
			t.Fatalf("coverage status = %d: %s", covResp.Code, covResp.Body.String())
		}
		var cov struct {
			Types   map[string]*string `json:"types"`
			Cursors map[string]string  `json:"cursors"`
		}
		if err := json.Unmarshal(covResp.Body.Bytes(), &cov); err != nil {
			t.Fatal(err)
		}
		if len(cov.Types) != len(health.MeasuredTypes) {
			t.Fatalf("coverage types len = %d, want %d", len(cov.Types), len(health.MeasuredTypes))
		}
		if _, exists := cov.Types["0x57"]; exists {
			t.Fatalf("0x57 must not appear in measured coverage types: %v", cov.Types)
		}
		if cov.Cursors["0x57"] != cursor1 {
			t.Fatalf("0x57 cursor = %q, want %q", cov.Cursors["0x57"], cursor1)
		}

		// Legacy /api/metrics/hr reflects only 0x01.
		hrResp := db.get(t, dashboardClient, "/api/metrics/hr", "from=2026-06-20&to=2026-06-21")
		if hrResp.Code != http.StatusOK {
			t.Fatalf("hr status = %d: %s", hrResp.Code, hrResp.Body.String())
		}
		var hrBody struct {
			Days []struct {
				DayKey string    `json:"dayKey"`
				Values []float64 `json:"values"`
			} `json:"days"`
		}
		if err := json.Unmarshal(hrResp.Body.Bytes(), &hrBody); err != nil {
			t.Fatal(err)
		}
		if len(hrBody.Days) != 1 || hrBody.Days[0].DayKey != "2026-06-20" || len(hrBody.Days[0].Values) != 1 || hrBody.Days[0].Values[0] != 64 {
			t.Fatalf("legacy HR body = %+v, want only 2026-06-20 with [64]", hrBody)
		}

		// 0x57-only day (2026-06-21) must not create a daily_metrics row or appear in canonical_day_keys.
		if keys := db.dailyKeys(t); !slices.Equal(keys, []string{"2026-06-20"}) {
			t.Fatalf("daily_metrics keys = %v, want [2026-06-20]", keys)
		}
		if canon := db.queryStrings(t, `SELECT day_key::text FROM canonical_day_keys ORDER BY day_key`); !slices.Equal(canon, []string{"2026-06-20"}) {
			t.Fatalf("canonical_day_keys = %v, want [2026-06-20]", canon)
		}

		// Minute mean serves both minutes cleanly (day1 mean 81, day2 truncated mean 80).
		means, err := db.db.ListHeartRateMinuteMean(t.Context(), day1, day2.Add(time.Minute))
		if err != nil {
			t.Fatalf("ListHeartRateMinuteMean: %v", err)
		}
		if len(means) != 3 ||
			means[0].Source != "0x01" || means[0].BPM != 64 ||
			means[1].Source != "0x57" || means[1].BPM != 81 ||
			means[2].Source != "0x57" || means[2].BPM != 80 {
			t.Fatalf("minute means = %+v", means)
		}
	}
}

func TestHRBlocksBrokenFramingPreservesSiblingAndDoesNotAdvanceCursor(t *testing.T) {
	at := time.Date(2026, 6, 22, 6, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		raw57  []byte
		reason string
	}{
		{
			name:   "overflowing count",
			raw57:  hrBlockPayload(at, 10, 80, 81),
			reason: "type_rejected key=0x57 reason=count_overflow offset=0",
		},
		{
			name:   "three trailing header bytes",
			raw57:  append(hrBlockPayload(at, 1, 80), 0x01, 0x02, 0x03),
			reason: "type_rejected key=0x57 reason=invalid_framing offset=7",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newStack(t)
			catalog := []byte(`{"chunked":[
				{"code":"0x01","status":"ok","roundStart":"` + istWallClock(at) + `"},
				{"code":"0x57","status":"ok","cursor":"2026-06-22T06:05:00Z"}
			]}`)
			res := s.uploadOK(t, sessionPart(t, "bad-57", at, at.Add(time.Hour)), catalog, map[string][]byte{
				"0x01": activityMinute(72, 10),
				"0x57": tc.raw57,
			})
			if res.Complete {
				t.Fatalf("complete = true, want false: %+v", res)
			}
			bad := res.Types["0x57"]
			if bad.Status != "partial" || bad.Rows != 0 || !slices.Contains(bad.Warnings, tc.reason) {
				t.Fatalf("0x57 = %+v, want partial with %q", bad, tc.reason)
			}
			if good := res.Types["0x01"]; good.Status != "accepted" || good.Rows != 2 {
				t.Fatalf("0x01 sibling = %+v, want accepted", good)
			}
			if s.countWhere(t, "heart_rate_samples", "source = '0x57'") != 0 {
				t.Fatal("broken 0x57 leaked rows")
			}
			if s.countWhere(t, "heart_rate_samples", "source = '0x01'") != 1 {
				t.Fatal("valid 0x01 sibling lost")
			}
			if s.count(t, "transfer_cursors") != 0 {
				t.Fatalf("transfer_cursors = %d, want 0", s.count(t, "transfer_cursors"))
			}
			if raw := s.rawHex(t, "bad-57")["0x57"]; raw == "" {
				t.Fatal("broken 0x57 raw blob missing")
			}
		})
	}
}

func TestHRBlocksTwoSessionOverlapPrecedence(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 23, 6, 0, 0, 0, time.UTC)

	upload57 := func(id string, ended time.Time, bpms ...byte) {
		cat := []byte(`{"chunked":[{"code":"0x57","status":"ok","cursor":"` + ended.UTC().Format(time.RFC3339) + `"}]}`)
		res := s.uploadOK(t, sessionPart(t, id, at.Add(-time.Hour), ended), cat, map[string][]byte{
			"0x57": hrBlockPayload(at, uint16(len(bpms)), bpms...),
		})
		if !res.Complete {
			t.Fatalf("%s incomplete: %+v", id, res)
		}
	}

	// Session 1 writes eligible 75, 76.
	upload57("s1", at.Add(time.Hour), 75, 76)
	// Session 2 (later) writes flagged 29 on second 0, eligible 88 on second 1.
	upload57("s2", at.Add(2*time.Hour), 29, 88)

	// Eligible at+0s must still be 75 (not displaced by later flagged 29); at+1s must be 88.
	means, err := s.db.ListHeartRateMinuteMean(t.Context(), at, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// (75 + 88) / 2 = 163 / 2 = 81.
	if len(means) != 1 || means[0].BPM != 81 {
		t.Fatalf("minute mean = %+v, want 81 from (75+88)/2", means)
	}
	if n := s.countWhere(t, "heart_rate_samples", "source = '0x57' AND NOT out_of_range"); n != 2 {
		t.Fatalf("eligible 0x57 rows = %d, want 2", n)
	}
	if n := s.countWhere(t, "heart_rate_samples", "source = '0x57' AND out_of_range"); n != 1 {
		t.Fatalf("flagged 0x57 rows = %d, want 1", n)
	}
}
