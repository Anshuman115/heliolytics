package parse

import (
	"errors"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func TestParseCatalogRejectsMalformedJSON(t *testing.T) {
	tests := []struct{ name, raw string }{
		{name: "empty", raw: ""},
		{name: "whitespace only", raw: " \n\t"},
		{name: "truncated object", raw: `{"chunked":[`},
		{name: "wrong root type", raw: `[]`},
		{name: "null root", raw: `null`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseCatalog([]byte(test.raw), "")
			var parseErr *ParseError
			if !errors.As(err, &parseErr) {
				t.Fatalf("error = %v, want a *ParseError", err)
			}
			if parseErr.Code != ErrCodeInvalidCatalog {
				t.Fatalf("code = %s, want %s", parseErr.Code, ErrCodeInvalidCatalog)
			}
		})
	}
}

func TestParseCatalogIgnoresUnknownKeys(t *testing.T) {
	raw := `{"capturedAt":"2026-06-21T11:00:00.000","sessionId":"fixture","unsolicited":[],
		"chunked":[{"code":"0x01","status":"ok","samples":3,"bytes":24,
		"file":"0x01_raw.bin","errorByte":0,
		"roundStart":"2026-06-21T11:16:00.000",
		"roundSegments":[{"byteOffset":0,"roundStart":"2026-06-21T11:16:00.000"}]}]}`
	catalog, err := ParseCatalog([]byte(raw), "fixture")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	entry := findEntry(catalog, health.TypeActivity)
	if entry == nil {
		t.Fatal("0x01 entry is missing")
	}
	if entry.RoundStart != "2026-06-21T11:16:00.000" {
		t.Errorf("round start = %q", entry.RoundStart)
	}
	if len(entry.RoundSegments) != 1 || entry.RoundSegments[0].ByteOffset != 0 {
		t.Errorf("round segments = %+v", entry.RoundSegments)
	}
}

func TestParseCatalogRejectsSessionMismatchAndDuplicateCodes(t *testing.T) {
	tests := []struct{ name, raw string }{
		{name: "session mismatch", raw: `{"sessionId":"other","chunked":[]}`},
		{name: "duplicate code", raw: `{"sessionId":"s1","chunked":[{"code":"0x01"},{"code":"0x01"}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseCatalog([]byte(test.raw), "s1")
			var parseErr *ParseError
			if !errors.As(err, &parseErr) {
				t.Fatalf("error = %v, want a *ParseError", err)
			}
			if parseErr.Code != ErrCodeInvalidCatalog || parseErr.TypeCode != "" {
				t.Fatalf("error = %+v, want invalid_catalog without a type code", parseErr)
			}
		})
	}
}

func TestParseCatalogAcceptsPageAnchors(t *testing.T) {
	raw := `{"sessionId":"fixture","chunked":[{"code":"0x25",
		"cursor":"2026-06-22T11:00:00+05:30",
		"roundSegments":[{"byteOffset":0,"roundStart":"2026-06-22T11:16:00.000",
		"status":1,"size":64,"headerTime":"2026-06-22T11:16:00+05:30",
		"tzQuarterHours":-20,"expansionHex":"0102","compressed":true,"wireSize":71}]}]}`
	catalog, err := ParseCatalog([]byte(raw), "fixture")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	entry := findEntry(catalog, health.TypeSpO2)
	if entry == nil {
		t.Fatal("0x25 entry is missing")
	}
	if entry.Cursor != "2026-06-22T11:00:00+05:30" {
		t.Fatalf("cursor = %q", entry.Cursor)
	}
	if len(entry.RoundSegments) != 1 {
		t.Fatalf("segments = %d, want 1", len(entry.RoundSegments))
	}
	segment := entry.RoundSegments[0]
	if segment.Status == nil || *segment.Status != 1 {
		t.Fatalf("status = %v", segment.Status)
	}
	if segment.Size == nil || *segment.Size != 64 {
		t.Fatalf("size = %v", segment.Size)
	}
	if segment.TZQuarterHours == nil || *segment.TZQuarterHours != -20 {
		t.Fatalf("tzQuarterHours = %v", segment.TZQuarterHours)
	}
	if segment.HeaderTime != "2026-06-22T11:16:00+05:30" {
		t.Fatalf("headerTime = %q", segment.HeaderTime)
	}
	if segment.ExpansionHex != "0102" || !segment.Compressed {
		t.Fatalf("expansion/compressed = %q/%v", segment.ExpansionHex, segment.Compressed)
	}
	if segment.WireSize == nil || *segment.WireSize != 71 {
		t.Fatalf("wireSize = %v", segment.WireSize)
	}
}

func TestParseCatalogAcceptsAnAnchorWithoutAStride(t *testing.T) {
	catalog, err := ParseCatalog([]byte(`{"chunked":[{"code":"0x07",
		"roundSegments":[{"byteOffset":0,"status":1}]}]}`), "")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	entry := findEntry(catalog, "0x07")
	if entry == nil || len(entry.RoundSegments) != 1 {
		t.Fatalf("0x07 entry = %+v", entry)
	}
	if entry.RoundSegments[0].Status == nil || *entry.RoundSegments[0].Status != 1 {
		t.Fatalf("status = %v", entry.RoundSegments[0].Status)
	}
}

func TestParseCatalogRejectsInvalidPageAnchorFields(t *testing.T) {
	tests := []struct{ name, segment string }{
		{name: "timezone too large", segment: `{"byteOffset":0,"tzQuarterHours":200}`},
		{name: "negative size", segment: `{"byteOffset":0,"size":-1}`},
		{name: "negative wire size", segment: `{"byteOffset":0,"wireSize":-1}`},
		{name: "header time not RFC3339", segment: `{"byteOffset":0,"headerTime":"2026-06-22 11:16"}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := `{"chunked":[{"code":"0x07","roundSegments":[` + test.segment + `]}]}`
			_, err := ParseCatalog([]byte(raw), "")
			var parseErr *ParseError
			if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeInvalidCatalog {
				t.Fatalf("error = %v, want invalid_catalog", err)
			}
		})
	}
	if _, err := ParseCatalog([]byte(`{"chunked":[{"code":"0x07",
		"roundSegments":[{"byteOffset":0,"tzQuarterHours":-20}]}]}`), ""); err != nil {
		t.Fatalf("accepted int8 timezone: %v", err)
	}
}

func TestParseCatalogRejectsExplicitNulls(t *testing.T) {
	tests := []struct{ name, raw string }{
		{name: "null session", raw: `{"sessionId":null,"chunked":[]}`},
		{name: "null chunked", raw: `{"chunked":null}`},
		{name: "null entry element", raw: `{"chunked":[null]}`},
		{name: "null code", raw: `{"chunked":[{"code":null}]}`},
		{name: "null cursor", raw: `{"chunked":[{"code":"0x01","cursor":null}]}`},
		{name: "null entry round start", raw: `{"chunked":[{"code":"0x01","roundStart":null}]}`},
		{name: "null segments", raw: `{"chunked":[{"code":"0x01","roundSegments":null}]}`},
		{name: "null segment element", raw: `{"chunked":[{"code":"0x01","roundSegments":[null]}]}`},
		{name: "null byte offset", raw: `{"chunked":[{"code":"0x01","roundSegments":[{"byteOffset":null}]}]}`},
		{name: "null size", raw: `{"chunked":[{"code":"0x01","roundSegments":[{"size":null}]}]}`},
		{name: "null header time", raw: `{"chunked":[{"code":"0x01","roundSegments":[{"headerTime":null}]}]}`},
		{name: "null timezone", raw: `{"chunked":[{"code":"0x01","roundSegments":[{"tzQuarterHours":null}]}]}`},
		{name: "null compressed", raw: `{"chunked":[{"code":"0x01","roundSegments":[{"compressed":null}]}]}`},
		{name: "null workout track", raw: `{"chunked":[{"code":"0x55","roundSegments":[{"workoutTrackId":null}]}]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := ParseCatalog([]byte(test.raw), "")
			var parseErr *ParseError
			if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeInvalidCatalog {
				t.Fatalf("error = %v, want invalid_catalog", err)
			}
		})
	}
}

func TestParseCatalogStillAcceptsOmissionAndUnknownNulls(t *testing.T) {
	raws := []string{
		`{"chunked":[{"code":"0x01","roundSegments":[{"byteOffset":0}]}]}`,
		`{"chunked":[{"code":"0x01","unsolicited":null,"roundSegments":[{"byteOffset":0,"extra":null}]}]}`,
		`{"unknown":null,"chunked":[]}`,
	}
	for _, raw := range raws {
		if _, err := ParseCatalog([]byte(raw), ""); err != nil {
			t.Fatalf("parse %s: %v", raw, err)
		}
	}
}

func TestParseCatalogAcceptsEmptySessionIDAndBlankCodes(t *testing.T) {
	catalog, err := ParseCatalog([]byte(`{"chunked":[{"code":""},{"code":""},{"code":"0x01"}]}`), "s1")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if len(catalog.Chunked) != 3 {
		t.Fatalf("entries = %d, want 3", len(catalog.Chunked))
	}
}
