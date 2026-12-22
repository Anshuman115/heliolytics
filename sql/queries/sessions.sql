-- name: GetSessionEnvelope :one
SELECT session_id, device_mac, started_at, ended_at, battery_pct, catalog, received_at
FROM sync_sessions
WHERE session_id = sqlc.arg(session_id);

-- name: InsertSession :exec
INSERT INTO sync_sessions (session_id, device_mac, started_at, ended_at, battery_pct, catalog, received_at)
VALUES (
  sqlc.arg(session_id),
  sqlc.arg(device_mac),
  sqlc.arg(started_at),
  sqlc.arg(ended_at),
  sqlc.arg(battery_pct),
  sqlc.arg(catalog),
  COALESCE(sqlc.narg(received_at)::timestamptz, clock_timestamp())
);

-- name: LastSessionReceivedAt :one
SELECT received_at FROM sync_sessions ORDER BY received_at DESC LIMIT 1;

-- name: GetIngestResult :one
SELECT sqlc.embed(s), r.response
FROM sync_sessions s JOIN ingest_results r USING (session_id)
WHERE s.session_id = sqlc.arg(session_id);

-- name: InsertIngestResult :exec
INSERT INTO ingest_results (session_id, response) VALUES ($1, $2);

-- name: ListSessionsByIDs :many
SELECT s.*, r.response
FROM sync_sessions s LEFT JOIN ingest_results r USING (session_id)
WHERE s.session_id = ANY(sqlc.arg(ids)::text[]);
