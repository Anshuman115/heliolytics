package ingest

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/parse"
)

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
