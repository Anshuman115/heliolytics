package parse

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func probeEntryHex(t *testing.T, kind, hexBytes string) probeEntry {
	t.Helper()
	raw, err := hex.DecodeString(hexBytes)
	if err != nil {
		t.Fatalf("hex %q: %v", hexBytes, err)
	}
	return probeEntry{Kind: kind, ReceivedAt: time.Unix(1, 0).UTC(), Bytes: raw}
}

type authWant struct {
	status     int
	version    *int
	api        *int
	allow      *int
	prepare    *int
	ids        []int
	ready      *int
	newBinding *int
	unbind     *int
}

func TestParseDeviceInfoAuthTail(t *testing.T) {
	tests := []struct {
		name      string
		features  []string
		authHex   string
		wantRows  int
		want      authWant
		wantWarn  bool
		malformed bool
	}{
		{
			name: "captured with ids", features: []string{"0201010101"}, authHex: "1000010102000001010001", wantRows: 1,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1),
				ids: []int{0}, ready: new(1),
			},
		},
		{
			name: "known layout without ids", features: []string{"0201010100"}, authHex: "100001010200000101", wantRows: 1,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1), ready: new(1),
			},
		},
		{
			name: "known layout without ids keeps both optionals", features: []string{"0201010100"}, authHex: "100001010200000101010101", wantRows: 1,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1),
				ready: new(1), newBinding: new(1), unbind: new(1),
			},
		},
		{
			name: "known layout ignores a longer suffix", features: []string{"0201010101"}, authHex: "1000010102000001010001ffffff", wantRows: 1,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1),
				ids: []int{0}, ready: new(1), newBinding: new(255), unbind: new(255),
			},
		},
		{
			name: "unestablished bit keeps the tail raw", authHex: "100001010200000101010001", wantRows: 1, wantWarn: true,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1),
			},
		},
		{
			name: "unestablished bit with a short tail", authHex: "1000010102000001", wantRows: 1, wantWarn: true,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1),
			},
		},
		{
			name: "feature group 1 omitted", features: []string{"0201020102"}, authHex: "1000010102000001", wantRows: 1, wantWarn: true,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1),
			},
		},
		{
			name: "disagreeing features are unestablished", features: []string{"0201010101", "0201010100"},
			authHex: "1000010102000001", wantRows: 1, wantWarn: true,
			want: authWant{
				status: 1, version: new(1), api: new(2), allow: new(0), prepare: new(1),
			},
		},
		{
			name: "non-ok status keeps only status and raw", authHex: "1000000102", wantRows: 1,
			want: authWant{status: 0},
		},
		{
			name: "other marker stays raw", authHex: "100101",
		},
		{
			name: "empty hex stays raw", authHex: "",
		},
		{
			name: "truncated header", authHex: "10", malformed: true,
		},
		{
			name: "truncated status", authHex: "1000", malformed: true,
		},
		{
			name: "truncated fixed part", authHex: "10000101020000", malformed: true,
		},
		{
			name: "known layout missing required byte", features: []string{"0201010101"},
			authHex: "10000101020000010100", malformed: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var entries []probeEntry
			for _, feature := range tc.features {
				entries = append(entries, probeEntryHex(t, "feature_blob", feature))
			}
			entries = append(entries, probeEntryHex(t, "auth_info", tc.authHex))
			auth, _, warnings, err := parseDeviceInfo(entries)
			if tc.malformed {
				parseErr, ok := err.(*ParseError)
				if !ok || parseErr.Code != errCodeDeviceInfoMalformed || parseErr.entryIndex == nil {
					t.Fatalf("error = %v, want %s with an entry index", err, errCodeDeviceInfoMalformed)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(auth) != tc.wantRows {
				t.Fatalf("auth rows = %d, want %d", len(auth), tc.wantRows)
			}
			if tc.wantRows == 1 {
				assertAuth(t, auth[0], tc.want)
				if auth[0].EntryIndex != len(entries)-1 {
					t.Fatalf("entry index = %d, want %d", auth[0].EntryIndex, len(entries)-1)
				}
			}
			if got := len(warnings) == 1; got != tc.wantWarn {
				t.Fatalf("warnings = %+v, want warn=%v", warnings, tc.wantWarn)
			}
			if tc.wantWarn && warnings[0].Code != authInfoTailUnparsed {
				t.Fatalf("warning code = %s, want %s", warnings[0].Code, authInfoTailUnparsed)
			}
		})
	}
}

func assertAuth(t *testing.T, row health.StrapAuthInfo, want authWant) {
	t.Helper()
	if row.Status != want.status {
		t.Fatalf("status = %d, want %d", row.Status, want.status)
	}
	fields := []struct {
		name string
		got  *int
		want *int
	}{
		{"version", row.Version, want.version},
		{"api", row.APILevel, want.api},
		{"allow", row.AllowLocalBinding, want.allow},
		{"prepare", row.SupportsPrepareBind, want.prepare},
		{"ready", row.SupportsDeviceReady, want.ready},
		{"new binding", row.NewBindingProcedure, want.newBinding},
		{"unbind", row.UnbindToSystemCleanPage, want.unbind},
	}
	for _, field := range fields {
		if (field.got == nil) != (field.want == nil) {
			t.Fatalf("%s = %v, want %v", field.name, deref(field.got), deref(field.want))
		}
		if field.got != nil && *field.got != *field.want {
			t.Fatalf("%s = %d, want %d", field.name, *field.got, *field.want)
		}
	}
	if len(row.BoundAppIDs) != len(want.ids) {
		t.Fatalf("ids = %v, want %v", row.BoundAppIDs, want.ids)
	}
	for i := range want.ids {
		if row.BoundAppIDs[i] != want.ids[i] {
			t.Fatalf("ids = %v, want %v", row.BoundAppIDs, want.ids)
		}
	}
}

func deref(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func TestParseDeviceInfoConnectionSize(t *testing.T) {
	tests := []struct {
		hex   string
		wantN int
		rows  int
		bad   bool
	}{
		{hex: "02f400", wantN: 244, rows: 1},
		{hex: "021400", wantN: 20, rows: 1},
		{hex: "02ffff", wantN: 65535, rows: 1},
		{hex: "02f4", bad: true},
		{hex: "02", bad: true},
		{hex: "01f400"},
	}
	for _, tc := range tests {
		t.Run(tc.hex, func(t *testing.T) {
			_, sizes, _, err := parseDeviceInfo([]probeEntry{probeEntryHex(t, "connection_size", tc.hex)})
			if tc.bad {
				parseErr, ok := err.(*ParseError)
				if !ok || parseErr.Code != errCodeDeviceInfoMalformed {
					t.Fatalf("error = %v, want %s", err, errCodeDeviceInfoMalformed)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(sizes) != tc.rows {
				t.Fatalf("sizes = %+v, want %d rows", sizes, tc.rows)
			}
			if tc.rows == 1 && sizes[0].N != tc.wantN {
				t.Fatalf("n = %d, want %d", sizes[0].N, tc.wantN)
			}
		})
	}
}
