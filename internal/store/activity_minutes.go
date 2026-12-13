package store

import (
	"context"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func writeActivityMinutes(ctx context.Context, q *db.Queries, rows []health.ActivityMinute, sessionID string, observedAt time.Time) error {
	for chunk := range slices.Chunk(rows, sampleBatchSize) {
		p := db.UpsertActivityMinutesParams{
			SampleTimes: make([]pgtype.Timestamptz, len(chunk)),
			Records:     make([][]byte, len(chunk)),
			Flags:       make([]bool, len(chunk)),
			SessionID:   sessionID,
			ObservedAt:  tsAt(observedAt),
		}
		for i := range chunk {
			p.SampleTimes[i] = tsAt(chunk[i].At)
			p.Records[i] = chunk[i].Raw[:]
			p.Flags[i] = chunk[i].OutOfRange
		}
		if err := q.UpsertActivityMinutes(ctx, p); err != nil {
			return err
		}
	}
	return nil
}
