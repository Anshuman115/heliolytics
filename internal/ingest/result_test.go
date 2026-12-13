package ingest

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Anshuman115/heliolytics/internal/parse"
)

func TestBuildResultServesARejectedTypeAsPartial(t *testing.T) {
	rejected := func(key string, offset int) parse.TypeResult {
		return parse.TypeResult{
			Status:   parse.StatusRejected,
			Warnings: []parse.Warning{{Code: "type_rejected", Key: key, Reason: "invalid_framing", ByteOffset: offset}},
		}
	}
	result := buildResult("session", parse.ParsedBatch{Types: map[string]parse.TypeResult{
		"0x49": rejected("0x49", 9),
		"0x38": {Status: "accepted", Rows: 3},
		"0x01": rejected("0x01", 16),
	}}, []string{"0x01", "0x38", "0x49"}, nil)

	if result.Complete {
		t.Fatal("complete = true with a rejected type")
	}
	wantWarnings := []string{
		"type_rejected key=0x01 reason=invalid_framing offset=16",
		"type_rejected key=0x49 reason=invalid_framing offset=9",
	}
	if !slices.Equal(result.Warnings, wantWarnings) {
		t.Fatalf("warnings = %v, want %v", result.Warnings, wantWarnings)
	}
	if got := result.Types["0x49"]; got.Status != "partial" || got.Rows != 0 || got.Dropped != 0 ||
		!slices.Equal(got.Warnings, wantWarnings[1:]) {
		t.Fatalf("0x49 = %+v, want partial with its own warning", got)
	}
	if got := result.Types["0x38"]; got.Status != "accepted" || got.Rows != 3 {
		t.Fatalf("0x38 = %+v, want it untouched", got)
	}

	body, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var wire struct {
		Types map[string]struct {
			Status string `json:"status"`
		} `json:"types"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for code, got := range wire.Types {
		if got.Status != "accepted" && got.Status != "partial" && got.Status != "raw_only" {
			t.Fatalf("%s wire status = %q, want accepted, partial or raw_only", code, got.Status)
		}
	}
}

func TestBuildResultKeepsRawOnlyComplete(t *testing.T) {
	result := buildResult("session", parse.ParsedBatch{Types: map[string]parse.TypeResult{
		"0x26": {Status: "raw_only"},
	}}, []string{"0x26"}, nil)
	if !result.Complete || len(result.Warnings) != 0 || result.Warnings == nil {
		t.Fatalf("result = %+v, want complete with an empty, non-nil warnings list", result)
	}
}

func TestBuildResultServesFlaggedSeparatelyFromRowsAndDropped(t *testing.T) {
	result := buildResult("session", parse.ParsedBatch{Types: map[string]parse.TypeResult{
		"0x13": {Status: "accepted", Rows: 4, Dropped: 1, Flagged: 3},
	}}, []string{"0x13"}, nil)
	got := result.Types["0x13"]
	if got.Rows != 4 || got.Dropped != 1 || got.Flagged != 3 {
		t.Fatalf("0x13 = %+v, want rows 4, dropped 1, flagged 3", got)
	}
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if wire["flagged"] != float64(3) {
		t.Fatalf("wire flagged = %v, want 3", wire["flagged"])
	}
}
