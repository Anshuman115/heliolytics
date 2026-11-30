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

func TestParseCatalogAcceptsEmptySessionIDAndBlankCodes(t *testing.T) {
	catalog, err := ParseCatalog([]byte(`{"chunked":[{"code":""},{"code":""},{"code":"0x01"}]}`), "s1")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	if len(catalog.Chunked) != 3 {
		t.Fatalf("entries = %d, want 3", len(catalog.Chunked))
	}
}
