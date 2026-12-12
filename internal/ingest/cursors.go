package ingest

import (
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/parse"
)

// confirmedCursors selects the catalog cursors that mark a complete transfer.
// A part qualifies only when it arrived in this upload and neither failed nor
// decoded partially. Workout summaries and details share one mark: both must
// qualify with the same next START or neither does.
func confirmedCursors(catalog parse.Catalog, types map[string]parse.TypeResult,
	payloads map[string][]byte) map[string]time.Time {
	out := make(map[string]time.Time)
	for _, entry := range catalog.Chunked {
		if entry.Cursor == "" || !health.PartKeyPattern.MatchString(entry.Code) {
			continue
		}
		if _, present := payloads[entry.Code]; !present {
			continue
		}
		if status := types[entry.Code].Status; status == parse.StatusPartial || status == parse.StatusRejected {
			continue
		}
		at, err := time.Parse(time.RFC3339, entry.Cursor)
		if err != nil {
			continue
		}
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
