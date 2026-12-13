package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

func (t *Tx) writeLiveActivity(ctx context.Context, meta SessionMeta, snapshots []health.LiveActivitySnapshot) error {
	observedAt := tsAt(meta.EndedAt)
	for _, row := range snapshots {
		var status pgtype.Int2
		if row.Status != nil {
			status = pgtype.Int2{Int16: int16(*row.Status), Valid: true}
		}
		if err := t.q.InsertLiveActivitySnapshot(ctx, db.InsertLiveActivitySnapshotParams{
			SessionID: meta.ID, EntryIndex: int32(row.EntryIndex), ReceivedAt: tsAt(row.ReceivedAt),
			Source: row.Source, Status: status, Flags: int16(row.Flags), Steps: row.Steps,
			Running: int8Ptr(row.Running), Walking: int8Ptr(row.Walking),
			DistanceM: int8Ptr(row.DistanceM), CaloriesKcal: int8Ptr(row.CaloriesKcal),
			GaitRaw: row.GaitRaw, Raw: row.Raw, ObservedAt: observedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}

func int8Ptr(v *int64) pgtype.Int8 {
	if v == nil {
		return pgtype.Int8{}
	}
	return pgtype.Int8{Int64: *v, Valid: true}
}

func int8Val(v pgtype.Int8) *int64 {
	if !v.Valid {
		return nil
	}
	return new(v.Int64)
}

// LiveActivitySnapshot is one stored live-activity entry.
type LiveActivitySnapshot struct {
	ReceivedAt   time.Time
	SessionID    string
	EntryIndex   int
	Source       string
	Status       *int
	Flags        int
	Steps        int64
	Running      *int64
	Walking      *int64
	DistanceM    *int64
	CaloriesKcal *int64
	GaitRaw      []byte
	Raw          []byte
}

func liveActivitySnapshotOf(row db.LatestLiveActivitySnapshotRow) LiveActivitySnapshot {
	return LiveActivitySnapshot{
		ReceivedAt: row.ReceivedAt.Time, SessionID: row.SessionID, EntryIndex: int(row.EntryIndex),
		Source: row.Source, Status: int2Val(row.Status), Flags: int(row.Flags), Steps: row.Steps,
		Running: int8Val(row.Running), Walking: int8Val(row.Walking),
		DistanceM: int8Val(row.DistanceM), CaloriesKcal: int8Val(row.CaloriesKcal),
		GaitRaw: row.GaitRaw, Raw: row.Raw,
	}
}

// LatestLiveActivity returns the newest snapshot of one IST day, resolving
// equal timestamps by session ID then entry index. Nil when the day has none.
func (s *Store) LatestLiveActivity(ctx context.Context, day string) (*LiveActivitySnapshot, error) {
	parsed, err := health.ParseDay(day)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.LatestLiveActivitySnapshot(ctx, pgDate(parsed))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	out := liveActivitySnapshotOf(rows[0])
	return &out, nil
}

// ListLiveActivity returns the snapshots in the inclusive IST date range,
// oldest first, resolving equal timestamps by session ID then entry index.
func (s *Store) ListLiveActivity(ctx context.Context, from, to string) ([]LiveActivitySnapshot, error) {
	fromAt, toAt, err := dayRange(from, to)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListLiveActivitySnapshots(ctx, db.ListLiveActivitySnapshotsParams{
		FromAt: tsAt(fromAt), ToAt: tsAt(toAt),
	})
	if err != nil {
		return nil, err
	}
	out := make([]LiveActivitySnapshot, 0, len(rows))
	for _, row := range rows {
		out = append(out, liveActivitySnapshotOf(db.LatestLiveActivitySnapshotRow(row)))
	}
	return out, nil
}
