package store

import (
	"context"
	"sort"
	"strconv"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

var workoutHRTable = sampleTable[health.WorkoutHRSample, intSampleValue]{
	name: "workout_hr_samples",
	normalize: func(r health.WorkoutHRSample) (health.WorkoutHRSample, error) {
		const table = "workout_hr_samples"
		if r.TrackID < 0 || r.TrackID > 4294967295 {
			return r, invalidRow(table, "track_id out of range")
		}
		if r.BPM < 0 || r.BPM > 255 {
			return r, invalidRow(table, "bpm out of range")
		}
		if !r.OutOfRange && (r.BPM < health.MinPerSecondBPM || r.BPM > health.MaxPerSecondBPM) {
			return r, invalidRow(table, "bpm out of range")
		}
		var err error
		r.At, err = sampleInstant(r.At, table)
		return r, err
	},
	key: func(r health.WorkoutHRSample) sampleKey {
		return keyOfFlag(r.At, strconv.FormatInt(r.TrackID, 10), r.OutOfRange)
	},
	value: func(r health.WorkoutHRSample) intSampleValue {
		return intSampleValue{r.BPM, r.OutOfRange}
	},
	touch: touchPoint(func(r health.WorkoutHRSample) time.Time { return r.At }),
	stored: func(ctx context.Context, q *db.Queries, chunk []health.WorkoutHRSample, sessionID string) (map[sampleKey]storedSample[intSampleValue], error) {
		tracks := make([]int64, 0, len(chunk))
		for _, r := range chunk {
			tracks = append(tracks, r.TrackID)
		}
		rows, err := q.ListWorkoutHRSamplesByKeys(ctx, db.ListWorkoutHRSamplesByKeysParams{
			TrackIds:  tracks,
			Keys:      instantKeys(chunk, func(r health.WorkoutHRSample) time.Time { return r.At }),
			SessionID: sessionID,
		})
		return storedBy(rows,
			func(r db.ListWorkoutHRSamplesByKeysRow) sampleKey {
				return keyOfFlag(r.SampledAt.Time, strconv.FormatInt(r.TrackID, 10), r.OutOfRange)
			},
			func(r db.ListWorkoutHRSamplesByKeysRow) storedSample[intSampleValue] {
				return storedSample[intSampleValue]{
					intSampleValue{int(r.Bpm), r.OutOfRange}, r.ObservedAt.Time, r.SessionID,
				}
			}), err
	},
	upsert: func(ctx context.Context, q *db.Queries, rows []health.WorkoutHRSample, sessionID string, observedAt time.Time) error {
		n := len(rows)
		p := db.UpsertWorkoutHRSamplesParams{
			SessionID:  sessionID,
			ObservedAt: tsAt(observedAt),
			TrackID:    make([]int64, 0, n),
			SampledAt:  make([]pgtype.Timestamptz, 0, n),
			Bpm:        make([]int16, 0, n),
			OutOfRange: make([]bool, 0, n),
		}
		for _, r := range rows {
			p.TrackID = append(p.TrackID, r.TrackID)
			p.SampledAt = append(p.SampledAt, tsAt(r.At))
			p.Bpm = append(p.Bpm, int16(r.BPM))
			p.OutOfRange = append(p.OutOfRange, r.OutOfRange)
		}
		return q.UpsertWorkoutHRSamples(ctx, p)
	},
}

func workoutTrackIDs(o health.Observations) []int64 {
	seen := make(map[int64]struct{})
	var ids []int64
	add := func(id int64) {
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	for _, sample := range o.WorkoutHRSamples {
		add(sample.TrackID)
	}
	for _, workout := range o.Workouts {
		if workout.TrackID != nil {
			add(*workout.TrackID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// linkWorkoutDetails binds stored detail samples to their canonical workout by
// track id, and sets activities.has_detail from a linked non-empty stream. The
// 0x05 and 0x06 uploads run it after reconciliation, so either arrival order
// links the same rows.
func (t *Tx) linkWorkoutDetails(ctx context.Context, o health.Observations) error {
	ids := workoutTrackIDs(o)
	if len(ids) > 0 {
		if err := t.q.LinkWorkoutHRSamples(ctx, ids); err != nil {
			return err
		}
		if err := t.q.UnlinkWorkoutHRSamples(ctx, ids); err != nil {
			return err
		}
	}
	if len(o.Workouts) > 0 {
		starts := make([]pgtype.Timestamptz, 0, len(o.Workouts))
		for _, workout := range o.Workouts {
			starts = append(starts, tsAt(workout.StartedAt))
		}
		if err := t.q.UnlinkOrphanedWorkoutHRSamplesAt(ctx, starts); err != nil {
			return err
		}
	}
	if len(ids) == 0 {
		return nil
	}
	return t.q.SetWorkoutHasDetail(ctx, ids)
}

// CanonicalWorkoutTrackIDs returns the track ids of canonical workouts.
func (t *Tx) CanonicalWorkoutTrackIDs(ctx context.Context, ids []int64) (map[int64]struct{}, error) {
	out := make(map[int64]struct{}, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := t.q.ListCanonicalWorkoutTrackIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Valid {
			out[row.Int64] = struct{}{}
		}
	}
	return out, nil
}
