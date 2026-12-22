package integration

import (
	"encoding/binary"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func hrFlatRecord(at time.Time, fields ...byte) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(at.Unix())), fields...)
}

func TestHRFlatSignedUploadAndReplay(t *testing.T) {
	s := newStack(t)
	at := time.Unix(1782020813, 0).UTC()
	minute := at.Truncate(time.Minute)
	cursor := at.Add(time.Hour).Format(time.RFC3339)
	cat := []byte(fmt.Sprintf(`{"chunked":[
		{"code":"0x01","roundStart":%q},
		{"code":"0x02","status":"ok","cursor":%q},
		{"code":"0x4C","status":"ok","cursor":%q},
		{"code":"0x55","status":"ok"},
		{"code":"0x57","status":"ok"}
	]}`, istWallClock(minute), cursor, cursor))
	plus := func(n int) time.Time { return at.Add(time.Duration(n) * time.Minute) }
	blobs := map[string][]byte{
		"0x01": slices.Concat(activityMinute(60, 0), activityMinute(61, 0), activityMinute(62, 0), activityMinute(63, 0)),
		// 0x02 keeps 25..250, but the shared storage range flags 29 for every source.
		"0x02": slices.Concat(hrFlatRecord(at, 0x16, 72), hrFlatRecord(at.Add(time.Second), 0xEC, 70), hrFlatRecord(plus(4), 0, 30)),
		"0x4C": slices.Concat(hrFlatRecord(at, 90), hrFlatRecord(plus(1), 91), hrFlatRecord(plus(2), 29)),
		"0x55": slices.Concat(hrFlatRecord(at, 76), hrFlatRecord(at.Add(time.Second), 76), hrFlatRecord(plus(1), 77), hrFlatRecord(plus(2), 78), hrFlatRecord(plus(3), 29)),
		"0x57": slices.Concat(hrBlockPayload(at, 2, 100, 101), hrBlockPayload(plus(1), 1, 29)),
	}
	res := s.uploadOK(t, sessionPart(t, "flat-valid", at, plus(5)), cat, blobs)
	if !res.Complete || res.Types["0x02"].Rows != 3 || res.Types["0x4C"].Flagged != 1 || res.Types["0x55"].Flagged != 1 {
		t.Fatalf("upload response: %+v", res)
	}

	badAt := at.Add(24 * time.Hour)
	badCursor := badAt.Add(time.Hour).Format(time.RFC3339)
	badCat := []byte(fmt.Sprintf(`{"chunked":[
		{"code":"0x02","status":"ok","cursor":%q},
		{"code":"0x4C","status":"ok","cursor":%q},
		{"code":"0x55","status":"ok","cursor":%q},
		{"code":"0x57","status":"ok","cursor":%q}
	]}`, badCursor, badCursor, badCursor, badCursor))
	bad := map[string][]byte{
		"0x02": slices.Concat(hrFlatRecord(badAt, 22, 80), hrFlatRecord(badAt.Add(time.Second), 22, 81), []byte{1}),
		"0x4C": slices.Concat(hrFlatRecord(badAt, 80), hrFlatRecord(badAt.Add(time.Second), 81), []byte{1}),
		"0x55": slices.Concat(hrFlatRecord(badAt, 80), hrFlatRecord(badAt.Add(time.Second), 81), []byte{1}),
		"0x57": hrBlockPayload(badAt, 1, 80),
	}
	res = s.uploadOK(t, sessionPart(t, "flat-malformed", badAt, badAt), badCat, bad)
	if res.Complete || res.Types["0x57"].Status != "accepted" {
		t.Fatalf("malformed response: %+v", res)
	}
	for _, source := range []string{"0x02", "0x4C", "0x55"} {
		r := res.Types[source]
		if r.Status != "partial" || r.Rows != 0 || r.DataThrough != nil ||
			!slices.Contains(r.Warnings, fmt.Sprintf("type_rejected key=%s reason=invalid_framing offset=%d", source, len(bad[source])-1)) {
			t.Fatalf("malformed %s: %+v", source, r)
		}
	}

	for _, db := range []*stack{s, replayIntoFreshDB(t, s)} {
		want := []store.HeartRateMinuteMean{
			{MinuteAt: minute, Source: "0x57", BPM: 100},
			{MinuteAt: minute.Add(time.Minute), Source: "0x4C", BPM: 91},
			{MinuteAt: minute.Add(2 * time.Minute), Source: "0x55", BPM: 78},
			{MinuteAt: minute.Add(3 * time.Minute), Source: "0x01", BPM: 63},
		}
		if rows, err := db.db.ListIntensityHeartRate(t.Context(), minute, plus(5)); err != nil || !slices.Equal(rows, want) {
			t.Fatalf("intensity minutes: %+v, %v; want %+v", rows, err, want)
		}
		wantHR := []health.HeartRateSample{
			{At: at, Source: "0x02", BPM: 72, TZQuarterHours: 22},
			{At: at, Source: "0x4C", BPM: 90},
			{At: at, Source: "0x55", BPM: 76},
			{At: at, Source: "0x57", BPM: 100},
			{At: at.Add(time.Second), Source: "0x02", BPM: 70, TZQuarterHours: -20},
			{At: at.Add(time.Second), Source: "0x55", BPM: 76},
			{At: at.Add(time.Second), Source: "0x57", BPM: 101},
		}
		if rows, err := db.db.ListHighResolutionHeartRate(t.Context(), at, at.Add(2*time.Second)); err != nil || !slices.Equal(rows, wantHR) {
			t.Fatalf("high resolution HR: %+v, %v; want %+v", rows, err, wantHR)
		}
		if got := db.countWhere(t, "heart_rate_samples", "session_id='flat-malformed'"); got != 1 {
			t.Fatalf("malformed upload saved %d HR rows, want 1 valid sibling", got)
		}
		raw := db.rawHex(t, "flat-malformed")
		for key, payload := range bad {
			if raw[key] != fmt.Sprintf("%x", payload) {
				t.Fatalf("%s raw bytes were not preserved", key)
			}
		}
		if got := db.queryText(t, `SELECT string_agg(part_key || '=' || to_char(next_start AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), ',' ORDER BY part_key) FROM transfer_cursors`); got != "0x02="+cursor+",0x4C="+cursor+",0x57="+badCursor {
			t.Fatalf("transfer cursors: %s", got)
		}
	}
}
