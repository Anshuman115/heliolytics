-- name: GetSleepSessionByStart :one
SELECT sqlc.embed(sleep_sessions)
FROM sleep_sessions
WHERE started_at = sqlc.arg(started_at)::timestamptz;

-- name: GetSleepEdit :one
SELECT sqlc.embed(sleep_edits)
FROM sleep_edits
WHERE id = sqlc.arg(id)::text;

-- name: ListSleepEditsByIDs :many
SELECT sqlc.embed(sleep_edits)
FROM sleep_edits
WHERE id = ANY(sqlc.arg(ids)::text[]);

-- name: ListSleepEdits :many
SELECT sqlc.embed(sleep_edits)
FROM sleep_edits
ORDER BY id;

-- name: ListActiveDeletedSleepEdits :many
SELECT sqlc.embed(sleep_edits)
FROM sleep_edits
WHERE deleted_at IS NOT NULL AND deleted_at > sqlc.arg(cutoff)::timestamptz;

-- name: SetSleepEditBounds :exec
INSERT INTO sleep_edits (id, edited_start, edited_end, deleted_at, updated_at)
VALUES (sqlc.arg(id)::text, sqlc.arg(edited_start)::timestamptz, sqlc.arg(edited_end)::timestamptz,
        NULL, sqlc.arg(updated_at)::timestamptz)
ON CONFLICT (id) DO UPDATE SET
  edited_start = EXCLUDED.edited_start,
  edited_end = EXCLUDED.edited_end,
  updated_at = EXCLUDED.updated_at;

-- name: MarkSleepDeleted :exec
INSERT INTO sleep_edits (id, edited_start, edited_end, deleted_at, updated_at)
VALUES (sqlc.arg(id)::text, NULL, NULL, sqlc.arg(deleted_at)::timestamptz,
        sqlc.arg(updated_at)::timestamptz)
ON CONFLICT (id) DO UPDATE SET
  deleted_at = EXCLUDED.deleted_at,
  updated_at = EXCLUDED.updated_at;

-- name: ClearSleepDeleted :exec
UPDATE sleep_edits
SET deleted_at = NULL,
    updated_at = sqlc.arg(updated_at)::timestamptz
WHERE id = sqlc.arg(id)::text;

-- name: DeleteSleepEdit :exec
DELETE FROM sleep_edits
WHERE id = sqlc.arg(id)::text;

-- name: PutSleepEditRow :exec
INSERT INTO sleep_edits (id, edited_start, edited_end, deleted_at, updated_at)
VALUES (sqlc.arg(id)::text, sqlc.arg(edited_start)::timestamptz, sqlc.arg(edited_end)::timestamptz,
        sqlc.arg(deleted_at)::timestamptz, sqlc.arg(updated_at)::timestamptz)
ON CONFLICT (id) DO UPDATE SET
  edited_start = EXCLUDED.edited_start,
  edited_end = EXCLUDED.edited_end,
  deleted_at = EXCLUDED.deleted_at,
  updated_at = EXCLUDED.updated_at;
