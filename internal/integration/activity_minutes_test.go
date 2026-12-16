package integration

import (
	"context"
	"encoding/hex"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/api"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/store"
)

func TestActivityMinutesSignedUploadAndReplay(t *testing.T) {
	s := newStack(t)
	now := time.Date(2026, 6, 25, 18, 30, 0, 0, time.UTC)
	s.handler = api.NewMux(s.db, testConfig(s.keys),
		func(ctx context.Context, meta store.SessionMeta, catalog []byte, blobs map[string][]byte) (ingest.Result, error) {
			meta.ReceivedAt = now
			return ingest.Run(ctx, s.db, meta, catalog, blobs)
		}, func(ctx context.Context, patch store.ProfilePatch) error {
			return ingest.UpdateProfile(ctx, s.db, patch)
		})

	raw, err := hex.DecodeString("7306000005000000" + "70020a4807000000" +
		"7e0301180d010203" + "7600004600000000" + "6000004600000000" +
		"5000004600000000" + "4000004600000000" + "ffffffffffffffff")
	if err != nil {
		t.Fatal(err)
	}
	start := now.Add(-8 * time.Minute)
	catalog := catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(start)})
	session := sessionPart(t, "initial", start, now)
	blobs := map[string][]byte{"0x01": raw}
	first := s.uploadOK(t, session, catalog, blobs)
	if !first.Complete {
		t.Fatalf("initial upload incomplete: %+v", first)
	}
	wantInitial := []string{
		"7306000005000000:3:true:false", "70020a4807000000:0:false:false",
		"7e0301180d010203:14:true:false", "7600004600000000:6:true:false",
		"6000004600000000:0:false:false", "5000004600000000:0:false:false",
		"4000004600000000:0:false:false", "ffffffffffffffff:15:false:true",
	}
	if got := s.queryStrings(t, `SELECT concat_ws(':', encode(raw_record,'hex'), mode, off_wrist::text, blank::text)
		FROM activity_minutes ORDER BY sampled_at`); !slices.Equal(got, wantInitial) {
		t.Fatalf("decoded minutes = %v, want %v", got, wantInitial)
	}
	if got := s.queryStrings(t, `SELECT concat_ws(':', steps, bpm) FROM step_samples JOIN heart_rate_samples USING(sampled_at)
		WHERE sampled_at = $1 AND NOT step_samples.out_of_range AND NOT heart_rate_samples.out_of_range`, start.Add(time.Minute)); !slices.Equal(got, []string{"10:72"}) {
		t.Fatalf("initial canonical HR and steps = %v", got)
	}

	catalog = fmt.Appendf(nil, `{"chunked":[{"code":"0x01","roundSegments":[
		{"byteOffset":0,"headerTime":"2023-12-31T23:59:00Z"},
		{"byteOffset":8,"headerTime":%q}, {"byteOffset":16,"headerTime":%q},
		{"byteOffset":32,"headerTime":%q}, {"byteOffset":40,"headerTime":%q},
		{"byteOffset":48,"headerTime":%q}]}]}`,
		start.Add(time.Minute).Format(time.RFC3339), now.Add(time.Minute).Format(time.RFC3339),
		now.Add(3*time.Minute).Format(time.RFC3339), start.Add(time.Minute).Format(time.RFC3339), start.Format(time.RFC3339))
	blank := bytesFFMinute()
	correction := slices.Concat(activityMinute(80, 9), activityMinute(74, 12),
		activityMinute(71, 7), blank, activityMinute(99, 90), activityMinute(99, 90), blank)
	res := s.uploadOK(t, sessionPart(t, "correction", start, now.Add(time.Hour)), catalog, map[string][]byte{"0x01": correction})
	if through := res.Types["0x01"].DataThrough; !res.Complete || through == nil || !through.Equal(now.Add(time.Minute)) {
		t.Fatalf("correction coverage = %+v", res)
	}
	if retry := s.uploadOK(t, session, catalogPart(t, catalogEntry{Code: "0x01", RoundStart: istWallClock(start)}), blobs); !reflect.DeepEqual(retry, first) {
		t.Fatalf("retry changed the original result: %+v", retry)
	}
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		want := []string{
			"0000095000000000:false:true", "ffffffffffffffff:true:true",
			"00000c4a00000000:false:false", "00005a6300000000:false:true",
			"0000074700000000:false:false", "ffffffffffffffff:true:true",
			"00005a6300000000:false:true",
		}
		if got := target.queryStrings(t, `SELECT concat_ws(':', encode(raw_record,'hex'), blank::text, out_of_range::text)
			FROM activity_minutes WHERE session_id = 'correction' ORDER BY sampled_at, out_of_range`); !slices.Equal(got, want) {
			t.Fatalf("stored corrections = %v, want %v", got, want)
		}
		if got := target.queryStrings(t, `SELECT concat_ws(':', bpm, out_of_range::text) FROM heart_rate_samples WHERE sampled_at = $1`, start.Add(2*time.Minute)); !slices.Equal(got, []string{"24:true"}) {
			t.Fatalf("isolated invalid HR = %v", got)
		}
		if n := target.countWhere(t, "activity_minutes", "NOT blank AND NOT out_of_range"); n != 8 {
			t.Fatalf("usable wear minutes = %d, want 8", n)
		}
		if n := target.count(t, "heart_rate_samples"); n != 10 {
			t.Fatalf("HR rows = %d, want 10 (no blank or missing HR rows)", n)
		}
		steps, err := target.db.ListStepMinutes(t.Context(), start.AddDate(-3, 0, 0), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		var gotSteps []int
		for _, row := range steps {
			gotSteps = append(gotSteps, row.Steps)
		}
		if !slices.Equal(gotSteps, []int{0, 12, 1, 0, 0, 0, 0, 7}) || !steps[len(steps)-1].At.Equal(now.Add(time.Minute)) {
			t.Fatalf("eligible step minutes = %+v", steps)
		}
	}
}

func bytesFFMinute() []byte { return []byte{255, 255, 255, 255, 255, 255, 255, 255} }

func TestActivityMinutesSignedTruncationRejectsOnlyActivity(t *testing.T) {
	s := newStack(t)
	at := time.Date(2026, 6, 25, 6, 0, 0, 0, time.UTC)
	catalog := fmt.Appendf(nil, `{"chunked":[{"code":"0x01","status":"ok","roundStart":%q,"cursor":"2026-06-25T06:05:00Z"},
		{"code":"0x13","roundStart":%q}]}`, istWallClock(at), istWallClock(at))
	raw := append(activityMinute(75, 10), 0x70, 0x02, 0x01)
	res := s.uploadOK(t, sessionPart(t, "truncated-01", at, at), catalog, map[string][]byte{"0x01": raw, "0x13": {42}})
	bad := res.Types["0x01"]
	if res.Complete || bad.Status != "partial" || bad.Rows != 0 || bad.DataThrough != nil ||
		!slices.Contains(bad.Warnings, "type_rejected key=0x01 reason=invalid_framing offset=8") || res.Types["0x13"].Rows != 1 {
		t.Fatalf("mixed upload result = %+v", res)
	}
	for _, target := range []*stack{s, replayIntoFreshDB(t, s)} {
		for _, table := range []string{"activity_minutes", "heart_rate_samples", "step_samples", "transfer_cursors"} {
			if n := target.count(t, table); n != 0 {
				t.Fatalf("truncated 0x01 left %d rows in %s", n, table)
			}
		}
		if target.count(t, "stress_samples") != 1 || target.rawHex(t, "truncated-01")["0x01"] != hex.EncodeToString(raw) {
			t.Fatal("valid sibling or exact truncated bytes lost")
		}
	}
}
