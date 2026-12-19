package ingest

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/parse"
)

// WarningWorkoutMarkMismatch reports 0x05 and 0x06 cursors that disagree, so
// the shared mark stops advancing until both name the same instant.
const WarningWorkoutMarkMismatch = "workout_mark_mismatch"

// markMismatch reports whether the two workout cursors disagree. One cursor
// alone counts as a mismatch; two equal instants never do, whatever withheld
// them, and neither does a pair of old clients that carries no cursor at all.
func markMismatch(catalog parse.Catalog) bool {
	var summary, detail string
	for _, entry := range catalog.Chunked {
		switch entry.Code {
		case health.TypeWorkout:
			summary = entry.Cursor
		case health.TypeWorkoutDetail:
			detail = entry.Cursor
		}
	}
	if summary == "" || detail == "" {
		return summary != detail
	}
	a, _ := time.Parse(time.RFC3339, summary) // ParseCatalog rejected a bad cursor
	b, _ := time.Parse(time.RFC3339, detail)
	return !a.Equal(b)
}

// markMismatchWarnings attaches the per-type warning to the workout types this
// upload carried; an empty detail without a file has no receipt entry.
func markMismatchWarnings(batch *parse.ParsedBatch, catalog parse.Catalog,
	payloads map[string][]byte) {
	if !markMismatch(catalog) {
		return
	}
	for _, code := range []string{health.TypeWorkout, health.TypeWorkoutDetail} {
		if _, present := payloads[code]; !present {
			continue
		}
		result, ok := batch.Types[code]
		if !ok {
			continue
		}
		result.Warnings = append(result.Warnings, parse.Warning{
			Code: WarningWorkoutMarkMismatch, Count: 1,
		})
		sortWarnings(result.Warnings)
		batch.Types[code] = result
	}
}

// Workout summaries and details share a mark, even when a successful
// detail transfer was explicitly empty and has no file.
func confirmedCursors(catalog parse.Catalog, types map[string]parse.TypeResult,
	payloads map[string][]byte) map[string]time.Time {
	out := make(map[string]time.Time)
	for _, entry := range catalog.Chunked {
		if entry.Cursor == "" || !health.PartKeyPattern.MatchString(entry.Code) {
			continue
		}
		if status := types[entry.Code].Status; status == parse.StatusPartial || status == parse.StatusRejected {
			continue
		}
		_, present := payloads[entry.Code]
		switch entry.Status {
		case "", "ok":
			if !present {
				continue
			}
		case "empty":
			if entry.Code != health.TypeWorkoutDetail || present {
				continue
			}
		default:
			continue
		}
		at, _ := time.Parse(time.RFC3339, entry.Cursor) // ParseCatalog rejected a bad cursor
		out[entry.Code] = at
	}
	summary, hasSummary := out[health.TypeWorkout]
	detail, hasDetail := out[health.TypeWorkoutDetail]
	if !hasSummary || !hasDetail || !summary.Equal(detail) {
		delete(out, health.TypeWorkout)
		delete(out, health.TypeWorkoutDetail)
	}
	return out
}
