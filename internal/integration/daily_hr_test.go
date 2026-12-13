package integration

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func dailyHRBytes(at time.Time, tz, bpm byte) []byte {
	var raw [6]byte
	binary.LittleEndian.PutUint32(raw[:], uint32(at.Unix()))
	raw[4], raw[5] = tz, bpm
	return raw[:]
}

func TestDailyHRUploadAndReplay(t *testing.T) {
	s := newStack(t)
	at := time.Unix(1782020813, 0).UTC()
	day := health.DayOf(at)
	beforeMidnight := day.Add(-time.Second)
	next := day.AddDate(0, 0, 1)
	const cursor = "2026-06-22T06:05:00Z"
	catalog := []byte(`{"chunked":[{"code":"0x3A","status":"ok","cursor":"` + cursor + `"},{"code":"0x3D","status":"ok","cursor":"` + cursor + `"}]}`)
	res := s.uploadOK(t, sessionPart(t, "daily-hr", beforeMidnight, next.Add(time.Hour)), catalog, map[string][]byte{
		"0x3A": slices.Concat(
			dailyHRBytes(at, 22, 48), dailyHRBytes(at.Add(time.Second), 0xc8, 119), dailyHRBytes(at.Add(time.Second), 0xc8, 120),
			dailyHRBytes(at.Add(time.Second), 22, 121), dailyHRBytes(at.Add(2*time.Second), 22, 29),
			dailyHRBytes(beforeMidnight, 22, 30)),
		"0x3D": slices.Concat(dailyHRBytes(at, 22, 172), dailyHRBytes(at.Add(time.Second), 22, 160), dailyHRBytes(at.Add(2*time.Second), 22, 221)),
	})
	if !res.Complete || res.Types["0x3A"].Rows != 3 || res.Types["0x3A"].Flagged != 2 || res.Types["0x3D"].Rows != 2 || res.Types["0x3A"].DataThrough != nil || res.Types["0x3D"].DataThrough != nil {
		t.Fatalf("upload = %+v", res)
	}
	if capture := s.queryStrings(t, `SELECT extract(epoch FROM sampled_at)::bigint || ':' || tz_quarter_hours || ':' || bpm FROM daily_resting_hr WHERE bpm = 48`); !slices.Equal(capture, []string{"1782020813:22:48"}) {
		t.Fatalf("stored capture = %v", capture)
	}
	for _, tc := range []struct {
		id  string
		end time.Time
		bpm byte
	}{
		{"later-flagged", next.Add(3 * time.Hour), 121},
		{"later-eligible", next.Add(2 * time.Hour), 50},
		{"earlier-eligible", next, 49},
	} {
		s.uploadOK(t, sessionPart(t, tc.id, beforeMidnight, tc.end), []byte(`{}`), map[string][]byte{"0x3A": dailyHRBytes(at, 22, tc.bpm)})
	}

	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		rows := target.queryStrings(t, `SELECT extract(epoch FROM sampled_at)::bigint || ':' || tz_quarter_hours || ':' || bpm || ':' || out_of_range FROM daily_resting_hr ORDER BY sampled_at, out_of_range, bpm`)
		want := []string{fmt.Sprintf("%d:22:30:false", beforeMidnight.Unix()), "1782020813:22:50:false", "1782020813:22:121:true", "1782020814:-56:120:false", "1782020814:22:121:true", "1782020815:22:29:true"}
		if !slices.Equal(rows, want) {
			t.Fatalf("stored resting HR = %v, want %v", rows, want)
		}
		rest, err := target.db.DailyRestingHr(t.Context(), beforeMidnight, next)
		if err != nil || len(rest) != 2 || !rest[0].Day.Equal(health.DayOf(beforeMidnight)) || rest[0].BPM != 30 || !rest[1].Day.Equal(day) || rest[1].BPM != 120 {
			t.Fatalf("daily resting HR = %+v, %v", rest, err)
		}
		maxHR, err := target.db.DailyMaxHr(t.Context(), day, next)
		if err != nil || len(maxHR) != 1 || !maxHR[0].Day.Equal(day) || maxHR[0].BPM != 172 || target.count(t, "daily_max_hr") != 3 {
			t.Fatalf("daily max HR = %+v, %v", maxHR, err)
		}
		if target.count(t, "coverage") != 0 || target.count(t, "transfer_cursors") != 2 || target.count(t, "daily_metrics") != 0 {
			t.Fatal("daily HR did not keep only transfer cursors and independent observations")
		}
	}
}

func TestDailyHRPartialUploadKeepsRawAndValidSibling(t *testing.T) {
	s := newStack(t)
	at := time.Unix(1782020813, 0).UTC()
	const id = "partial-daily-hr"
	broken := append(dailyHRBytes(at, 22, 48), 0xff)
	valid := dailyHRBytes(at, 22, 172)
	catalog := []byte(`{"chunked":[{"code":"0x3A","status":"ok","cursor":"2026-06-21T06:05:00Z"},{"code":"0x3D","status":"ok","cursor":"2026-06-21T06:05:00Z"}]}`)
	res := s.uploadOK(t, sessionPart(t, id, at, at.Add(time.Hour)), catalog, map[string][]byte{"0x3A": broken, "0x3D": valid})
	bad, good := res.Types["0x3A"], res.Types["0x3D"]
	if res.Complete || bad.Status != "partial" || bad.Rows != 0 || !slices.Contains(bad.Warnings, "type_rejected key=0x3A reason=invalid_framing offset=6") || good.Status != "accepted" || good.Rows != 1 {
		t.Fatalf("partial upload = %+v", res)
	}
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		raw := target.rawHex(t, id)
		if raw["0x3A"] != hex.EncodeToString(broken) || raw["0x3D"] != hex.EncodeToString(valid) {
			t.Fatalf("raw parts = %v", raw)
		}
		if target.count(t, "daily_resting_hr") != 0 || target.count(t, "daily_max_hr") != 1 || target.count(t, "transfer_cursors") != 1 || target.countWhere(t, "transfer_cursors", "part_key = '0x3D'") != 1 {
			t.Fatal("rejected type left decoded rows or a cursor, or valid sibling was lost")
		}
	}
}
