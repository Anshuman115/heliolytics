-- name: UpsertWorkoutRecoveryHR :exec
INSERT INTO workout_recovery_hr (track_id, count, bpm, session_id, observed_at, out_of_range)
SELECT v.track_id, v.count::int, v.bpm, v.session_id, v.observed_at, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(track_id)::timestamptz[]),
  unnest(sqlc.arg(count)::int[]),
  unnest(sqlc.arg(bpm)::bytea[]),
  unnest(sqlc.arg(session_id)::text[]),
  unnest(sqlc.arg(observed_at)::timestamptz[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(track_id, count, bpm, session_id, observed_at, out_of_range)
ON CONFLICT (track_id, flag_key) DO UPDATE SET
  count = EXCLUDED.count,
  bpm = EXCLUDED.bpm,
  observed_at = EXCLUDED.observed_at,
  session_id = EXCLUDED.session_id
WHERE NOT workout_recovery_hr.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (workout_recovery_hr.observed_at, workout_recovery_hr.session_id COLLATE "C");

-- name: ListWorkoutRecoveryHRByKeys :many
SELECT track_id, count, bpm, session_id, observed_at, out_of_range
FROM workout_recovery_hr
WHERE track_id = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text);
