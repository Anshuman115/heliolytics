package parse

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

func catalogWindow() Window {
	return Window{Now: time.Date(2026, 7, 26, 1, 0, 0, 0, time.UTC)}
}

func TestParseBlobsClassifiesRoundMetadataErrors(t *testing.T) {
	const validTime = "2026-07-25T23:59:00.000"
	tests := []struct {
		name     string
		code     string
		segments string
		wantText string
		rawLen   int
		wantCode string
	}{
		{name: "malformed timestamp", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"not-a-time"}]`, wantText: "offsetless IST"},
		{name: "Z suffix", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"2026-07-25T23:59:00Z"}]`, wantText: "offsetless IST"},
		{name: "explicit offset", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"2026-07-25T23:59:00+05:30"}]`, wantText: "offsetless IST"},
		{name: "second bearing anchor", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"2026-07-25T23:59:30"}]`, wantText: "whole minute"},
		{name: "fraction bearing anchor", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"2026-07-25T23:59:00.500"}]`, wantText: "whole minute"},
		{name: "anchor outside accepted range", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"1970-01-01T00:00:00"}]`, wantText: "whole minute"},
		{name: "negative offset", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":-8,"roundStart":"` + validTime + `"}]`, wantText: "round offset is negative"},
		{name: "offset at payload end", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":16,"roundStart":"` + validTime + `"}]`, wantText: "outside the 16-byte payload"},
		{name: "SpO2 offset outside payload", code: health.TypeSpO2, rawLen: 132,
			segments: `[{"byteOffset":0,"roundStart":"` + validTime + `"},{"byteOffset":132,"roundStart":"` + validTime + `"}]`,
			wantText: "outside the 132-byte payload"},
		{name: "first offset not zero", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":8,"roundStart":"` + validTime + `"}]`, wantText: "first round offset must be 0"},
		{name: "activity offset not aligned", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"` + validTime + `"},{"byteOffset":4,"roundStart":"` + validTime + `"}]`, wantText: "aligned to stride 8",
			wantCode: ErrCodeInvalidFraming},
		{name: "temperature offset not aligned", code: health.TypeTemperature, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"` + validTime + `"},{"byteOffset":4,"roundStart":"` + validTime + `"}]`, wantText: "aligned to stride 8",
			wantCode: ErrCodeInvalidFraming},
		{name: "descending offsets", code: health.TypeActivity, rawLen: 24,
			segments: `[{"byteOffset":0,"roundStart":"` + validTime + `"},{"byteOffset":16,"roundStart":"` + validTime + `"},{"byteOffset":8,"roundStart":"` + validTime + `"}]`,
			wantText: "not strictly after"},
		{name: "duplicate offsets", code: health.TypeActivity, rawLen: 16,
			segments: `[{"byteOffset":0,"roundStart":"` + validTime + `"},{"byteOffset":0,"roundStart":"` + validTime + `"}]`,
			wantText: "not strictly after"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := `{"chunked":[{"code":"` + test.code + `","roundSegments":` + test.segments + `}]}`
			catalog, err := ParseCatalog([]byte(raw), "")
			if err != nil {
				t.Fatalf("parse catalog: %v", err)
			}
			batch, err := ParseBlobs(catalog, map[string][]byte{test.code: make([]byte, test.rawLen)}, catalogWindow())
			wantCode := test.wantCode
			if wantCode == "" {
				wantCode = ErrCodeInvalidCatalog
			}
			if wantCode == ErrCodeInvalidFraming || wantCode == ErrCodeUnsupportedVersion {
				if err != nil {
					t.Fatalf("error = %v, want the failure confined to the type", err)
				}
				result := batch.Types[test.code]
				if result.Status != StatusRejected {
					t.Fatalf("%s status = %q, want rejected", test.code, result.Status)
				}
				if len(result.Warnings) != 1 || result.Warnings[0].Reason != wantCode {
					t.Fatalf("warnings = %v, want %s", result.Warnings, wantCode)
				}
				return
			}
			var parseErr *ParseError
			if !errors.As(err, &parseErr) || parseErr.Code != wantCode {
				t.Fatalf("error = %v, want %s", err, wantCode)
			}
			if !strings.Contains(parseErr.Reason, test.wantText) {
				t.Fatalf("reason = %q, want it to mention %q", parseErr.Reason, test.wantText)
			}
		})
	}
}

func TestParseBlobsRejectsATypeWithoutRoundEntry(t *testing.T) {
	for _, code := range []string{health.TypeActivity, health.TypeStress, health.TypeTemperature} {
		t.Run(code, func(t *testing.T) {
			batch, err := ParseBlobs(Catalog{}, map[string][]byte{code: make([]byte, 8)}, catalogWindow())
			if err != nil {
				t.Fatalf("parse blobs: %v, want the failure confined to the type", err)
			}
			result := batch.Types[code]
			if result.Status != StatusRejected {
				t.Fatalf("%s status = %q, want rejected", code, result.Status)
			}
			if len(result.Warnings) != 1 || result.Warnings[0].Reason != ErrCodeMissingAnchor {
				t.Fatalf("%s warnings = %v, want missing_anchor", code, result.Warnings)
			}
		})
	}
}

func TestParseBlobsUsesValidMultiSegmentAnchors(t *testing.T) {
	raw := make([]byte, 24)
	for i := range 3 {
		raw[i*8+2] = byte(2 + i)
		raw[i*8+3] = byte(70 + i)
	}
	catalog, err := ParseCatalog([]byte(`{"chunked":[{"code":"0x01","roundSegments":[
		{"byteOffset":0,"roundStart":"2026-07-25T23:59:00.000"},
		{"byteOffset":16,"roundStart":"2026-07-26T01:00:00.000"}]}]}`), "")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivity: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	if batch.Types[health.TypeActivity].Rows != 6 {
		t.Fatalf("rows = %d, want 6", batch.Types[health.TypeActivity].Rows)
	}
	wantTimes := []time.Time{
		time.Date(2026, 7, 25, 18, 29, 0, 0, time.UTC),
		time.Date(2026, 7, 25, 18, 30, 0, 0, time.UTC),
		time.Date(2026, 7, 25, 19, 30, 0, 0, time.UTC),
	}
	for i, want := range wantTimes {
		if !batch.Observations.Steps[i].At.Equal(want) || batch.Observations.Steps[i].Steps != i+2 {
			t.Errorf("step %d = %+v, want %s steps %d", i, batch.Observations.Steps[i], want, i+2)
		}
		if !batch.Observations.HeartRate[i].At.Equal(want) || batch.Observations.HeartRate[i].BPM != 70+i {
			t.Errorf("hr %d = %+v, want %s bpm %d", i, batch.Observations.HeartRate[i], want, 70+i)
		}
	}
}

func TestParseBlobsRejectsInvalidAnchorWithoutRows(t *testing.T) {
	raw := make([]byte, 8)
	raw[2], raw[3] = 5, 70
	catalog, err := ParseCatalog([]byte(`{"chunked":[{"code":"0x01","roundStart":"bad"}]}`), "")
	if err != nil {
		t.Fatalf("parse catalog: %v", err)
	}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivity: raw}, catalogWindow())
	var parseErr *ParseError
	if !errors.As(err, &parseErr) || parseErr.Code != ErrCodeInvalidCatalog {
		t.Fatalf("error = %v, want invalid_catalog", err)
	}
	if batch.Observations.Steps != nil || batch.Observations.HeartRate != nil || len(batch.Types) != 0 {
		t.Fatalf("invalid anchor produced a batch: %+v", batch)
	}
}

func TestSameBytesWithAnotherCatalogDecodeToOtherTimes(t *testing.T) {
	raw := make([]byte, 8)
	raw[2], raw[3] = 4, 70
	first := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeActivity, RoundStart: "2026-07-25T23:59:00",
	}}}
	second := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeActivity, RoundStart: "2026-07-25T23:00:00",
	}}}
	earlier, err := ParseBlobs(second, map[string][]byte{health.TypeActivity: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse with the early anchor: %v", err)
	}
	later, err := ParseBlobs(first, map[string][]byte{health.TypeActivity: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse with the late anchor: %v", err)
	}
	if len(earlier.Observations.Steps) != 1 || len(later.Observations.Steps) != 1 {
		t.Fatalf("step rows = %d/%d, want one each", len(earlier.Observations.Steps), len(later.Observations.Steps))
	}
	if !earlier.Observations.Steps[0].At.Before(later.Observations.Steps[0].At) {
		t.Fatalf("anchors produced %s and %s, want different minutes",
			formatFixtureTime(earlier.Observations.Steps[0].At), formatFixtureTime(later.Observations.Steps[0].At))
	}
}

func TestMinuteTypeRejectsInteriorTrailingBytes(t *testing.T) {
	raw := make([]byte, 28)
	catalog := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeActivity,
		RoundSegments: []roundSegment{
			{ByteOffset: 0, RoundStart: "2026-07-25T23:59:00"},
			{ByteOffset: 8, RoundStart: "2026-07-26T00:30:00"},
			{ByteOffset: 20, RoundStart: "2026-07-26T01:00:00"},
		},
	}}}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivity: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse blobs: %v, want the failure confined to the type", err)
	}
	result := batch.Types[health.TypeActivity]
	if result.Status != StatusRejected {
		t.Fatalf("status = %q, want rejected", result.Status)
	}
	if len(result.Warnings) != 1 || result.Warnings[0].Reason != ErrCodeInvalidFraming {
		t.Fatalf("warnings = %v, want invalid_framing", result.Warnings)
	}
}

func TestMinuteTypeRetainsCompleteFinalPrefix(t *testing.T) {
	raw := []byte{10, 20, 30, 40, 50}
	catalog := Catalog{Chunked: []catalogEntry{{
		Code:       health.TypeStress,
		RoundStart: "2026-07-25T23:59:00",
	}}}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeStress: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse stress: %v", err)
	}
	result := batch.Types[health.TypeStress]
	if len(batch.Observations.Stress) != 5 || result.Status != statusAccepted {
		t.Fatalf("stress rows=%d result=%+v", len(batch.Observations.Stress), result)
	}
}

func TestPagesSplitVersionPrefixedPages(t *testing.T) {
	first := []byte{0x01, 10, 11, 12, 13, 14}
	second := []byte{0x02, 20, 21, 22}
	raw := append(append([]byte{}, first...), second...)
	entry := &catalogEntry{Code: "0x27", RoundSegments: []roundSegment{
		{ByteOffset: 0},
		{ByteOffset: len(first)},
	}}
	slices, err := pages("0x27", raw, entry)
	if err != nil {
		t.Fatalf("pages: %v", err)
	}
	if len(slices) != 2 || len(slices[0]) != len(first) || len(slices[1]) != len(second) {
		t.Fatalf("page lengths = %v, want %d/%d", pageLengths(slices), len(first), len(second))
	}
	if slices[0][0] != 0x01 || slices[1][0] != 0x02 {
		t.Fatalf("page version bytes = %d/%d", slices[0][0], slices[1][0])
	}

	whole, err := pages("0x27", raw, &catalogEntry{Code: "0x27"})
	if err != nil {
		t.Fatalf("pages without anchors: %v", err)
	}
	if len(whole) != 1 || len(whole[0]) != len(raw) {
		t.Fatalf("un-anchored payload split into %v", pageLengths(whole))
	}
}

func pageLengths(pages [][]byte) []int {
	out := make([]int, 0, len(pages))
	for _, page := range pages {
		out = append(out, len(page))
	}
	return out
}

func TestMinuteTypeUsesHeaderTimeWithoutRoundStart(t *testing.T) {
	raw := make([]byte, 16)
	raw[2], raw[3] = 5, 70
	raw[10], raw[11] = 6, 71
	catalog := Catalog{Chunked: []catalogEntry{{
		Code: health.TypeActivity,
		RoundSegments: []roundSegment{{
			ByteOffset: 0,
			HeaderTime: "2026-07-25T23:59:00+05:30",
		}},
	}}}
	batch, err := ParseBlobs(catalog, map[string][]byte{health.TypeActivity: raw}, catalogWindow())
	if err != nil {
		t.Fatalf("parse blobs: %v", err)
	}
	wantTimes := []time.Time{
		time.Date(2026, 7, 25, 18, 29, 0, 0, time.UTC),
		time.Date(2026, 7, 25, 18, 30, 0, 0, time.UTC),
	}
	if len(batch.Observations.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(batch.Observations.Steps))
	}
	for i, want := range wantTimes {
		if !batch.Observations.Steps[i].At.Equal(want) {
			t.Errorf("step %d at %s, want %s", i, batch.Observations.Steps[i].At, want)
		}
		if !batch.Observations.HeartRate[i].At.Equal(want) {
			t.Errorf("hr %d at %s, want %s", i, batch.Observations.HeartRate[i].At, want)
		}
	}
}
