package parse

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Anshuman115/heliolytics/internal/health"
)

// ErrCodeMalformedProbe marks a probe part whose JSON, time or hex is invalid.
const ErrCodeMalformedProbe = "malformed_probe"

// probeEntry is one received reply or push from the probe part.
type probeEntry struct {
	Kind       string
	ReceivedAt time.Time
	Bytes      []byte
	Endpoint   *int
	offset     int
}

// truncatedEntry is the rejection for a recognized reply too short for its
// known fields.
func truncatedEntry(code string, i int, entry probeEntry) *ParseError {
	err := newError(code, health.TypeProbe, entry.offset,
		"probe entry %d is a truncated %s reply", i, entry.Kind)
	err.entryIndex = new(i)
	return err
}

type probeWireEntry struct {
	Kind       string `json:"kind"`
	ReceivedAt string `json:"receivedAt"`
	Hex        string `json:"hex"`
	Endpoint   *int   `json:"endpoint"`
}

// parseProbe reads the probe JSON array in file order. A structural error
// fails this type only; the bytes stay in raw_blobs.
func parseProbe(raw []byte) ([]probeEntry, TypeResult, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' || !utf8.Valid(trimmed) {
		return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, 0,
			"probe part must be a UTF-8 JSON array")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	if _, err := decoder.Token(); err != nil {
		return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, 0,
			"probe part JSON is invalid: %v", err)
	}
	entries := []probeEntry{}
	for index := 0; decoder.More(); index++ {
		offset := int(decoder.InputOffset())
		var item probeWireEntry
		if err := decoder.Decode(&item); err != nil {
			return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, offset,
				"probe entry %d is invalid: %v", index, err)
		}
		if item.Kind == "" {
			return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, offset,
				"probe entry %d has no kind", index)
		}
		receivedAt, err := time.Parse(time.RFC3339, item.ReceivedAt)
		if err != nil {
			return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, offset,
				"probe entry %d receivedAt is not RFC3339 with a zone", index)
		}
		if strings.ToLower(item.Hex) != item.Hex {
			return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, offset,
				"probe entry %d hex is not lowercase", index)
		}
		payload, err := hex.DecodeString(item.Hex)
		if err != nil {
			return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, offset,
				"probe entry %d hex is not valid", index)
		}
		entries = append(entries, probeEntry{
			Kind:       item.Kind,
			ReceivedAt: receivedAt,
			Bytes:      payload,
			Endpoint:   item.Endpoint,
			offset:     offset,
		})
	}
	if _, err := decoder.Token(); err != nil {
		return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, int(decoder.InputOffset()),
			"probe part JSON is truncated: %v", err)
	}
	if rest := bytes.TrimSpace(trimmed[decoder.InputOffset():]); len(rest) != 0 {
		return nil, TypeResult{}, newError(ErrCodeMalformedProbe, health.TypeProbe, int(decoder.InputOffset()),
			"probe part has trailing content")
	}
	return entries, newResult(len(entries), 0, nil), nil
}
