package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

// writePAIRecords stores each decoded record. The newer observation tuple wins,
// and a flagged copy never replaces an eligible one.
func writePAIRecords(ctx context.Context, q *db.Queries, rows []health.PAIRecord,
	sessionID string, observedAt time.Time) error {
	for _, r := range rows {
		at, err := sampleInstant(r.SampledAt, "pai_records")
		if err != nil {
			return err
		}
		if err := q.UpsertPaiRecord(ctx, db.UpsertPaiRecordParams{
			SampledAt:  tsAt(at),
			MaxHr:      int32(r.MaxHR),
			OutOfRange: r.OutOfRange,
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
		}); err != nil {
			return err
		}
	}
	return nil
}
