package store

import (
	"context"
	"fmt"
	"time"

	"github.com/Anshuman115/heliolytics/internal/store/db"
	"github.com/jackc/pgx/v5/pgtype"
)

type ReplayCursor struct {
	EndedAt   time.Time
	SessionID string
}

type SessionReplay struct {
	Meta     SessionMeta
	Catalog  []byte
	Blobs    []RawBlob
	Response []byte
}

type DatabaseIdentity struct {
	SystemIdentifier string
	DatabaseOID      uint32
	Database         string
}

var schemaRelations = []string{
	"sync_sessions", "ingest_results", "raw_blobs",
	"heart_rate_samples", "step_samples", "activity_minutes", "activity_detail_minutes", "temperature_samples", "hrv_samples", "sdnn_samples",
	"sleep_oxygen_nights", "sleep_oxygen_events",
	"stress_samples", "resp_samples", "spo2_samples",
	"sleep_sessions", "activities", "sleep_observations", "workout_observations",
	"pai_scores", "pai_records", "workout_recovery_hr", "workout_hr_samples", "daily_metrics", "daily_energy", "coverage", "transfer_cursors", "profile", "server_settings", "devices",
	"daily_resting_hr", "daily_max_hr", "workout_effects",
	"canonical_day_keys", "heart_rate_minute_mean",
	"goals", "check_ins", "notes", "sleep_edits", "sleep_plan",
	"phone_workouts", "phone_workout_samples", "workout_plans",
	"manual_workouts", "activity_edits",
	"strap_auth_info", "strap_connection_size",
	"battery_readings", "battery_module_info", "live_activity_snapshots",
	"habit_days", "habit_age_weeks", "strap_readiness",
}

const databaseIdentitySQL = `SELECT system_identifier, database_oid, database_name
FROM public.rebuild_database_identity()`

func (s *Store) Identity(ctx context.Context) (DatabaseIdentity, error) {
	var (
		systemIdentifier string
		databaseOID      pgtype.Uint32
		databaseName     string
	)
	if err := s.pool.QueryRow(ctx, databaseIdentitySQL).
		Scan(&systemIdentifier, &databaseOID, &databaseName); err != nil {
		return DatabaseIdentity{}, err
	}
	if !databaseOID.Valid {
		return DatabaseIdentity{}, fmt.Errorf("database identity: database oid missing")
	}
	if systemIdentifier == "" || databaseName == "" {
		return DatabaseIdentity{}, fmt.Errorf("database identity: incomplete")
	}
	return DatabaseIdentity{
		SystemIdentifier: systemIdentifier,
		DatabaseOID:      databaseOID.Uint32,
		Database:         databaseName,
	}, nil
}

func (t *Tx) ReadReplaySessions(ctx context.Context, after *ReplayCursor, limit int) ([]SessionReplay, error) {
	if limit <= 0 {
		return nil, invalidRow("sync_sessions", "replay page limit must be positive")
	}
	params := db.ReadReplaySessionIDsParams{PageLimit: int32(limit)}
	if after != nil {
		params.AfterEndedAt = tsAt(after.EndedAt)
		params.AfterSessionID = textValue(after.SessionID)
	}
	page, err := t.q.ReadReplaySessionIDs(ctx, params)
	if err != nil {
		return nil, err
	}
	if len(page) == 0 {
		return []SessionReplay{}, nil
	}

	ids := make([]string, 0, len(page))
	for _, r := range page {
		ids = append(ids, r.SessionID)
	}
	sessions, err := t.q.ListSessionsByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	blobs, err := t.q.ListRawBlobsForSessions(ctx, ids)
	if err != nil {
		return nil, err
	}
	blobsBySession := make(map[string][]RawBlob, len(sessions))
	for _, b := range blobs {
		var sum [32]byte
		copy(sum[:], b.Sha256)
		blobsBySession[b.SessionID] = append(blobsBySession[b.SessionID], RawBlob{
			TypeCode: b.TypeCode,
			SHA256:   sum,
			Payload:  b.Payload,
		})
	}
	metaByID := make(map[string]db.ListSessionsByIDsRow, len(sessions))
	for _, s := range sessions {
		metaByID[s.SessionID] = s
	}

	out := make([]SessionReplay, 0, len(page))
	for _, r := range page {
		session, ok := metaByID[r.SessionID]
		if !ok {
			return nil, fmt.Errorf("replay: session %s missing from page", r.SessionID)
		}
		out = append(out, SessionReplay{
			Meta: SessionMeta{
				ID:         session.SessionID,
				DeviceMAC:  session.DeviceMac,
				StartedAt:  session.StartedAt.Time,
				EndedAt:    session.EndedAt.Time,
				BatteryPct: int2Val(session.BatteryPct),
				ReceivedAt: session.ReceivedAt.Time,
			},
			Catalog:  session.Catalog,
			Blobs:    blobsBySession[r.SessionID],
			Response: session.Response,
		})
	}
	return out, nil
}

func (t *Tx) IsFreshTarget(ctx context.Context) (bool, error) {
	relations, err := t.q.CountRequiredRelations(ctx, schemaRelations)
	if err != nil {
		return false, err
	}
	if relations != int64(len(schemaRelations)) {
		return false, nil
	}
	rows, err := t.q.AnyApplicationRows(ctx)
	if err != nil {
		return false, err
	}
	for _, present := range rows {
		if present {
			return false, nil
		}
	}
	return true, nil
}
