package parse

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
)

type roundSegment struct {
	ByteOffset     int     `json:"byteOffset"`
	RoundStart     string  `json:"roundStart"`
	Status         *int    `json:"status"`
	Size           *int    `json:"size"`
	HeaderTime     string  `json:"headerTime"`
	TZQuarterHours *int    `json:"tzQuarterHours"`
	ExpansionHex   string  `json:"expansionHex"`
	Compressed     bool    `json:"compressed"`
	WireSize       *int    `json:"wireSize"`
	WorkoutTrackID *uint32 `json:"workoutTrackId"`
}

type catalogEntry struct {
	Code          string         `json:"code"`
	Status        string         `json:"status"`
	RoundStart    string         `json:"roundStart"`
	RoundSegments []roundSegment `json:"roundSegments"`
	Cursor        string         `json:"cursor"`
}

type Catalog struct {
	SessionID string         `json:"sessionId"`
	Chunked   []catalogEntry `json:"chunked"`
}

func ParseCatalog(data []byte, sessionID string) (Catalog, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return Catalog{}, newError(ErrCodeInvalidCatalog, "", 0, "catalog is empty")
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return Catalog{}, newError(ErrCodeInvalidCatalog, "", 0, "catalog must be a JSON object")
	}
	var catalog Catalog
	if err := json.Unmarshal(trimmed, &catalog); err != nil {
		return Catalog{}, newError(ErrCodeInvalidCatalog, "", 0, "malformed catalog JSON: %v", err)
	}
	if bytes.Contains(trimmed, []byte("null")) {
		if err := validateCatalogNulls(trimmed, 0); err != nil {
			return Catalog{}, err
		}
	}
	if catalog.SessionID != "" && catalog.SessionID != sessionID {
		return Catalog{}, newError(ErrCodeInvalidCatalog, "", 0, "catalog session does not match the upload session")
	}
	seen := make(map[string]struct{}, len(catalog.Chunked))
	for _, entry := range catalog.Chunked {
		if err := validateCatalogEntry(entry); err != nil {
			return Catalog{}, err
		}
		if entry.Code == "" {
			continue
		}
		if _, dup := seen[entry.Code]; dup {
			return Catalog{}, newError(ErrCodeInvalidCatalog, "", 0, "catalog repeats code %s", entry.Code)
		}
		seen[entry.Code] = struct{}{}
	}
	return catalog, nil
}

// encoding/json otherwise treats explicit null as an omitted field.
// Match the same case-insensitive field names and ignore unknown extensions.
var catalogFields = [...][]string{
	{"sessionId", "chunked"},
	{"code", "status", "roundStart", "cursor", "roundSegments"},
	{"byteOffset", "roundStart", "status", "size", "headerTime", "tzQuarterHours", "expansionHex", "compressed", "wireSize", "workoutTrackId"},
}

func validateCatalogNulls(raw json.RawMessage, level int) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return newError(ErrCodeInvalidCatalog, "", 0, "expected catalog object")
	}
	for name, value := range fields {
		for _, field := range catalogFields[level] {
			if !strings.EqualFold(name, field) {
				continue
			}
			if bytes.Equal(value, []byte("null")) {
				return newError(ErrCodeInvalidCatalog, "", 0, "%s is null", field)
			}
			if field == "chunked" || field == "roundSegments" {
				var items []json.RawMessage
				if err := json.Unmarshal(value, &items); err != nil {
					return newError(ErrCodeInvalidCatalog, "", 0, "invalid %s", field)
				}
				for _, item := range items {
					if err := validateCatalogNulls(item, level+1); err != nil {
						return err
					}
				}
			}
			break
		}
	}
	return nil
}

var expansionPattern = regexp.MustCompile(`^(?:[0-9a-f]{2})*$`)

func validateCatalogEntry(entry catalogEntry) error {
	if entry.Cursor != "" {
		if _, err := time.Parse(time.RFC3339, entry.Cursor); err != nil {
			return newError(ErrCodeInvalidCatalog, entry.Code, 0, "cursor is not RFC3339")
		}
	}
	for _, segment := range entry.RoundSegments {
		if segment.WorkoutTrackID != nil && entry.Code != health.TypeWorkoutDetail {
			return newError(ErrCodeInvalidCatalog, entry.Code, segment.ByteOffset, "workoutTrackId requires a workout detail page")
		}
		if segment.ExpansionHex != "" && !expansionPattern.MatchString(segment.ExpansionHex) {
			return newError(ErrCodeInvalidCatalog, entry.Code, segment.ByteOffset, "invalid expansion hex")
		}
		if segment.HeaderTime != "" {
			if _, err := time.Parse(time.RFC3339, segment.HeaderTime); err != nil {
				return newError(ErrCodeInvalidCatalog, entry.Code, segment.ByteOffset,
					"header time is not RFC3339")
			}
		}
		if segment.TZQuarterHours != nil &&
			(*segment.TZQuarterHours < -128 || *segment.TZQuarterHours > 127) {
			return newError(ErrCodeInvalidCatalog, entry.Code, segment.ByteOffset,
				"timezone quarter-hours do not fit int8")
		}
		if segment.Size != nil && *segment.Size < 0 {
			return newError(ErrCodeInvalidCatalog, entry.Code, segment.ByteOffset,
				"page size is negative")
		}
		if segment.WireSize != nil && *segment.WireSize < 0 {
			return newError(ErrCodeInvalidCatalog, entry.Code, segment.ByteOffset,
				"wire size is negative")
		}
	}
	return nil
}

func (catalog Catalog) validatePages(blobs map[string][]byte) error {
	for _, entry := range catalog.Chunked {
		if entry.RoundStart != "" {
			if _, _, ok := parseRoundStart(entry.RoundStart); !ok {
				return newError(ErrCodeInvalidCatalog, entry.Code, 0, "round start is not an offsetless IST wall clock")
			}
		}
		raw := blobs[entry.Code]
		previous := -1
		for i, segment := range entry.RoundSegments {
			off := segment.ByteOffset
			if off < 0 {
				return newError(ErrCodeInvalidCatalog, entry.Code, off, "round offset is negative")
			}
			if len(raw) > 0 && off >= len(raw) {
				return newError(ErrCodeInvalidCatalog, entry.Code, off, "round offset is outside the %d-byte payload", len(raw))
			}
			if err := checkSegmentOrder(entry.Code, i, off, previous); err != nil {
				return err
			}
			if segment.RoundStart != "" {
				if _, _, ok := parseRoundStart(segment.RoundStart); !ok {
					return newError(ErrCodeInvalidCatalog, entry.Code, off, "round start is not an offsetless IST wall clock")
				}
			}
			previous = off
		}
	}
	return nil
}

func findEntry(catalog Catalog, code string) *catalogEntry {
	for i := range catalog.Chunked {
		if catalog.Chunked[i].Code == code {
			return &catalog.Chunked[i]
		}
	}
	return nil
}
