package parse

import (
	"bytes"
	"encoding/json"
)

type roundSegment struct {
	ByteOffset int    `json:"byteOffset"`
	RoundStart string `json:"roundStart"`
}

type catalogEntry struct {
	Code          string         `json:"code"`
	RoundStart    string         `json:"roundStart"`
	RoundSegments []roundSegment `json:"roundSegments"`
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
	if catalog.SessionID != "" && catalog.SessionID != sessionID {
		return Catalog{}, newError(ErrCodeInvalidCatalog, "", 0, "catalog session does not match the upload session")
	}
	seen := make(map[string]struct{}, len(catalog.Chunked))
	for _, entry := range catalog.Chunked {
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

func findEntry(catalog Catalog, code string) *catalogEntry {
	for i := range catalog.Chunked {
		if catalog.Chunked[i].Code == code {
			return &catalog.Chunked[i]
		}
	}
	return nil
}
