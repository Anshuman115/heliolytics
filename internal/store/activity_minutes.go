package store

import (
	"context"
	"slices"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

// ListWearMinutes returns usable minutes in [from, to), oldest first.
func (s *Store) ListWearMinutes(ctx context.Context, from, to time.Time) ([]health.WearMinute, error) {
	rows, err := s.q.ListUsableActivityMinutes(ctx, db.ListUsableActivityMinutesParams{
		FromAt: tsAt(from), ToAt: tsAt(to),
	})
	if err != nil {
		return nil, err
	}
	out := make([]health.WearMinute, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.WearMinute{At: r.SampledAt.Time, Raw: r.RawRecord[0], OffWrist: r.OffWrist.Bool})
	}
	return out, nil
}

type activityRange struct {
	from, to time.Time
}

func activityBounds(rows []health.ActivityMinute) (activityRange, bool) {
	if len(rows) == 0 {
		return activityRange{}, false
	}
	r := activityRange{from: normInstant(rows[0].At), to: normInstant(rows[0].At).Add(time.Minute)}
	for _, row := range rows[1:] {
		at := normInstant(row.At)
		if at.Before(r.from) {
			r.from = at
		}
		if end := at.Add(time.Minute); end.After(r.to) {
			r.to = end
		}
	}
	return r, true
}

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
