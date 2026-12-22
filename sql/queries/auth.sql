-- name: ReadServerLogin :one
SELECT server_id, password_hash FROM server_settings;

-- name: SetPasswordHash :exec
UPDATE server_settings SET password_hash = sqlc.arg(password_hash)::text;

-- name: InsertDevice :exec
INSERT INTO devices (name, client, token_hash)
VALUES (sqlc.arg(name), sqlc.arg(client), sqlc.arg(token_hash));

-- name: FindDevice :one
SELECT id, client, last_seen_at < now() - INTERVAL '1 hour' AS stale
FROM devices WHERE token_hash = sqlc.arg(token_hash);

-- name: TouchDevice :exec
UPDATE devices SET last_seen_at = now() WHERE id = sqlc.arg(id);

-- name: ListDevices :many
SELECT id, name, client, created_at, last_seen_at FROM devices ORDER BY id;

-- name: DeleteDevice :execrows
DELETE FROM devices WHERE id = sqlc.arg(id);

-- name: DeleteAllDevices :exec
DELETE FROM devices;
