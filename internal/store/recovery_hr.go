package store

import (
	"context"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

type recoveryValue struct {
	count int
	bpm   string
}

var recoveryHRTable = sampleTable[health.RecoveryHRBlock, recoveryValue]{
	name: "workout_recovery_hr",
	normalize: func(r health.RecoveryHRBlock) (health.RecoveryHRBlock, error) {
		if r.Count < 0 || len(r.BPM) != r.Count {
			return r, invalidRow("workout_recovery_hr", "bpm length does not match count")
		}
		var err error
		r.TrackID, err = sampleInstant(r.TrackID, "workout_recovery_hr")
		return r, err
	},
	key: func(r health.RecoveryHRBlock) sampleKey { return keyOfFlag(r.TrackID, "", r.OutOfRange) },
	value: func(r health.RecoveryHRBlock) recoveryValue {
		return recoveryValue{r.Count, string(r.BPM)}
	},
	touch: touchPoint(func(r health.RecoveryHRBlock) time.Time { return r.TrackID }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.RecoveryHRBlock, sessionID string) (map[sampleKey]storedSample[recoveryValue], error) {
		rows, err := q.ListWorkoutRecoveryHRByKeys(ctx, db.ListWorkoutRecoveryHRByKeysParams{
			Keys:      instantKeys(chunk, func(r health.RecoveryHRBlock) time.Time { return r.TrackID }),
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListWorkoutRecoveryHRByKeysRow) sampleKey {
				return keyOfFlag(r.TrackID.Time, "", r.OutOfRange)
			},
			func(r db.ListWorkoutRecoveryHRByKeysRow) storedSample[recoveryValue] {
				return storedSample[recoveryValue]{
					recoveryValue{int(r.Count), string(r.Bpm)}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.RecoveryHRBlock, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertWorkoutRecoveryHRParams{
			TrackID:    make([]pgtype.Timestamptz, 0, n),
			Count:      make([]int32, 0, n),
			Bpm:        make([][]byte, 0, n),
			SessionID:  make([]string, 0, n),
			ObservedAt: make([]pgtype.Timestamptz, 0, n),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.TrackID = append(p.TrackID, tsAt(r.TrackID))
			p.Count = append(p.Count, int32(r.Count))
			p.Bpm = append(p.Bpm, r.BPM)
			p.SessionID = append(p.SessionID, sessionID)
			p.ObservedAt = append(p.ObservedAt, tsAt(observedAt))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertWorkoutRecoveryHR(ctx, p)
	},
}
