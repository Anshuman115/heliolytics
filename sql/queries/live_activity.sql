-- name: InsertLiveActivitySnapshot :exec
INSERT INTO live_activity_snapshots (
    session_id, entry_index, received_at, source, status, flags, steps,
    running, walking, distance_m, calories_kcal, gait_raw, raw, observed_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (session_id, entry_index) DO NOTHING;

-- name: LatestLiveActivitySnapshot :many
SELECT received_at, session_id, entry_index, source, status, flags, steps,
       running, walking, distance_m, calories_kcal, gait_raw, raw
FROM live_activity_snapshots
WHERE day_key = sqlc.arg(day)::date
ORDER BY received_at DESC, session_id DESC, entry_index DESC
LIMIT 1;

-- name: ListLiveActivitySnapshots :many
SELECT received_at, session_id, entry_index, source, status, flags, steps,
       running, walking, distance_m, calories_kcal, gait_raw, raw
FROM live_activity_snapshots
WHERE received_at >= sqlc.arg(from_at)::timestamptz AND received_at < sqlc.arg(to_at)::timestamptz
ORDER BY received_at, session_id, entry_index;
