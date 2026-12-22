package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

func listResp(ctx context.Context, q *db.Queries, from, to time.Time) ([]health.RespSample, error) {
	rows, err := q.ListRespSamples(ctx, db.ListRespSamplesParams{FromAt: tsAt(from), ToAt: tsAt(to)})
	if err != nil {
		return nil, err
	}
	out := make([]health.RespSample, 0, len(rows))
	for _, r := range rows {
		out = append(out, health.RespSample{At: r.SampledAt.Time, BRMin: r.BrMin})
	}
	return out, nil
}
