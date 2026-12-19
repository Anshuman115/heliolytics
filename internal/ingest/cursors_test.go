package ingest

import (
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/parse"
)

func TestConfirmedCursors(t *testing.T) {
	const mark = "2026-06-01T00:01:00Z"
	complete := parse.TypeResult{Status: "accepted"}
	partial := parse.TypeResult{Status: parse.StatusPartial}
	rejected := parse.TypeResult{Status: parse.StatusRejected}
	rawOnly := parse.TypeResult{Status: parse.StatusRawOnly}
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	both := func(code string) map[string][]byte { return map[string][]byte{code: {1}} }
	pair := map[string][]byte{"0x05": {1}, "0x06": {1}}
	// A successful empty workout detail has no file: only its 05 summary
	// arrives as a payload, and both marks come from the catalog.
	emptyDetail := map[string][]byte{"0x05": {1}}

	tests := []struct {
		name     string
		catalog  string
		types    map[string]parse.TypeResult
		payloads map[string][]byte
		want     map[string]string
	}{
		{"raw only part with a verified mark",
			`{"chunked":[{"code":"0x57","cursor":"` + mark + `"}]}`,
			nil, both("0x57"), map[string]string{"0x57": mark}},
		{"unparsed measured part completes",
			`{"chunked":[{"code":"0x01","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x01": complete}, both("0x01"), map[string]string{"0x01": mark}},
		{"raw only status keeps its mark",
			`{"chunked":[{"code":"0x0D","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x0D": rawOnly}, both("0x0D"), map[string]string{"0x0D": mark}},
		{"offset mark normalised by instant",
			`{"chunked":[{"code":"0x57","cursor":"2026-06-01T05:31:00+05:30"}]}`,
			nil, both("0x57"), map[string]string{"0x57": mark}},
		{"part without a mark",
			`{"chunked":[{"code":"0x57","roundStart":"2026-06-01 00:00:00"}]}`,
			nil, both("0x57"), map[string]string{}},
		{"partial part",
			`{"chunked":[{"code":"0x0D","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x0D": partial}, both("0x0D"), map[string]string{}},
		{"rejected part",
			`{"chunked":[{"code":"0x01","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x01": rejected}, both("0x01"), map[string]string{}},
		{"mark for a part not in the upload",
			`{"chunked":[{"code":"0x57","cursor":"` + mark + `"}]}`,
			nil, both("0x01"), map[string]string{}},
		{"unknown key",
			`{"chunked":[{"code":"0x5","cursor":"` + mark + `"},{"code":"bogus","cursor":"` + mark + `"}]}`,
			nil, map[string][]byte{"0x5": {1}, "bogus": {1}}, map[string]string{}},
		{"pair with equal marks",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","cursor":"2026-06-01T05:31:00+05:30"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": complete}, pair,
			map[string]string{"0x05": mark, "0x06": mark}},
		{"pair with an empty successful detail",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": {Status: "accepted", Rows: 0}}, pair,
			map[string]string{"0x05": mark, "0x06": mark}},
		{"pair with mismatched marks",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","cursor":"2026-06-01T00:02:00Z"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": complete}, pair, map[string]string{}},
		{"pair with a missing detail mark",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": complete}, pair, map[string]string{}},
		{"summary mark without a detail part",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": complete}, both("0x05"), map[string]string{}},
		{"pair with a refused detail",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": rejected}, pair, map[string]string{}},
		{"pair with a partial summary",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": partial, "0x06": complete}, pair, map[string]string{}},
		{"rejected status with bytes",
			`{"chunked":[{"code":"0x57","status":"rejected","cursor":"` + mark + `"}]}`,
			nil, both("0x57"), map[string]string{}},
		{"unknown status with bytes",
			`{"chunked":[{"code":"0x57","status":"maybe","cursor":"` + mark + `"}]}`,
			nil, both("0x57"), map[string]string{}},
		{"ok status with bytes",
			`{"chunked":[{"code":"0x57","status":"ok","cursor":"` + mark + `"}]}`,
			nil, both("0x57"), map[string]string{"0x57": mark}},
		{"ok status without bytes",
			`{"chunked":[{"code":"0x57","status":"ok","cursor":"` + mark + `"}]}`,
			nil, map[string][]byte{}, map[string]string{}},
		{"empty status without bytes is not a general mark",
			`{"chunked":[{"code":"0x57","status":"empty","cursor":"` + mark + `"}]}`,
			nil, map[string][]byte{}, map[string]string{}},
		{"empty status with bytes",
			`{"chunked":[{"code":"0x57","status":"empty","cursor":"` + mark + `"}]}`,
			nil, both("0x57"), map[string]string{}},
		{"pair with an empty successful detail and no file",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","status":"empty","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": {Status: "accepted", Rows: 0}}, emptyDetail,
			map[string]string{"0x05": mark, "0x06": mark}},
		{"pair with an empty detail but mismatched marks",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","status":"empty","cursor":"2026-06-01T00:02:00Z"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": {Status: "accepted", Rows: 0}}, emptyDetail,
			map[string]string{}},
		{"pair with an empty detail and no summary",
			`{"chunked":[{"code":"0x06","status":"empty","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x06": {Status: "accepted", Rows: 0}}, map[string][]byte{}, map[string]string{}},
		{"pair with an empty detail and a partial summary",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","status":"empty","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": partial, "0x06": {Status: "accepted", Rows: 0}}, emptyDetail,
			map[string]string{}},
		{"pair with an empty rejected detail",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","status":"empty","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": rejected}, emptyDetail, map[string]string{}},
		{"pair with an empty detail that also has a file",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","status":"empty","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": complete}, pair, map[string]string{}},
		{"pair failure leaves other marks",
			`{"chunked":[{"code":"0x05","cursor":"` + mark + `"},{"code":"0x06","cursor":"` + mark + `"},{"code":"0x57","cursor":"` + mark + `"}]}`,
			map[string]parse.TypeResult{"0x05": complete, "0x06": rejected},
			map[string][]byte{"0x05": {1}, "0x06": {1}, "0x57": {1}}, map[string]string{"0x57": mark}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			catalog, err := parse.ParseCatalog([]byte(tc.catalog), "s")
			if err != nil {
				t.Fatalf("ParseCatalog: %v", err)
			}
			got := confirmedCursors(catalog, tc.types, tc.payloads)
			if len(got) != len(tc.want) {
				t.Fatalf("cursors = %v, want %v", got, tc.want)
			}
			for key, want := range tc.want {
				if !got[key].Equal(at(want)) {
					t.Fatalf("cursors[%s] = %v, want %s", key, got[key], want)
				}
			}
		})
	}
}

func TestMarkMismatchWarnings(t *testing.T) {
	const five, six = health.TypeWorkout, health.TypeWorkoutDetail
	const want = "workout_mark_mismatch offset=0 count=1"
	pair := map[string][]byte{five: {1}, six: {1}}
	summaryOnly := map[string][]byte{five: {1}}
	accepted := parse.TypeResult{Status: "accepted"}

	tests := []struct {
		name     string
		catalog  string
		types    map[string]parse.TypeResult
		payloads map[string][]byte
		want     map[string]bool
	}{
		{"equal marks",
			`{"chunked":[{"code":"0x05","cursor":"2026-12-15T15:32:47Z"},{"code":"0x06","cursor":"2026-12-15T15:32:47Z"}]}`,
			nil, pair, map[string]bool{}},
		{"equal instants at different offsets",
			`{"chunked":[{"code":"0x05","cursor":"2026-12-15T15:32:47Z"},{"code":"0x06","cursor":"2026-12-15T21:02:47+05:30"}]}`,
			nil, pair, map[string]bool{}},
		{"unequal marks",
			`{"chunked":[{"code":"0x05","cursor":"2026-12-15T15:32:47Z"},{"code":"0x06","cursor":"2026-12-15T16:33:17.960Z"}]}`,
			nil, pair, map[string]bool{five: true, six: true}},
		{"summary cursor only",
			`{"chunked":[{"code":"0x05","cursor":"2026-12-15T15:32:47Z"},{"code":"0x06"}]}`,
			nil, pair, map[string]bool{five: true, six: true}},
		{"detail cursor only",
			`{"chunked":[{"code":"0x05"},{"code":"0x06","cursor":"2026-12-15T15:32:47Z"}]}`,
			nil, pair, map[string]bool{five: true, six: true}},
		{"neither cursor",
			`{"chunked":[{"code":"0x05"},{"code":"0x06"}]}`,
			nil, pair, map[string]bool{}},
		{"equal marks with a rejected detail",
			`{"chunked":[{"code":"0x05","cursor":"2026-12-15T15:32:47Z"},{"code":"0x06","cursor":"2026-12-15T15:32:47Z"}]}`,
			map[string]parse.TypeResult{six: {Status: parse.StatusRejected}},
			pair, map[string]bool{}},
		{"empty detail with an unequal cursor",
			`{"chunked":[{"code":"0x05","cursor":"2026-12-15T15:32:47Z"},{"code":"0x06","status":"empty","cursor":"2026-12-15T16:33:17.960Z"}]}`,
			map[string]parse.TypeResult{six: {Status: "accepted", Rows: 0}},
			summaryOnly, map[string]bool{five: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			catalog, err := parse.ParseCatalog([]byte(tc.catalog), "s")
			if err != nil {
				t.Fatalf("ParseCatalog: %v", err)
			}
			batch := parse.ParsedBatch{Types: make(map[string]parse.TypeResult, len(tc.payloads))}
			for code := range tc.payloads {
				batch.Types[code] = accepted
			}
			for code, result := range tc.types {
				batch.Types[code] = result
			}
			markMismatchWarnings(&batch, catalog, tc.payloads)
			for _, code := range []string{five, six} {
				warnings := batch.Types[code].Warnings
				switch {
				case tc.want[code] && (len(warnings) != 1 || warnings[0].String() != want):
					t.Fatalf("%s warnings = %v, want %q", code, warnings, want)
				case !tc.want[code] && len(warnings) != 0:
					t.Fatalf("%s warnings = %v, want none", code, warnings)
				}
			}
		})
	}
}
