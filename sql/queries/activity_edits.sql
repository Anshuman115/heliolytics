-- name: GetActivityEdit :one
SELECT sqlc.embed(activity_edits)
FROM activity_edits
WHERE activity_id = sqlc.arg(activity_id)::text;

-- name: ListActivityEditsByIDs :many
SELECT sqlc.embed(activity_edits)
FROM activity_edits
WHERE activity_id = ANY(sqlc.arg(ids)::text[]);

-- name: ListActivityEdits :many
SELECT sqlc.embed(activity_edits)
FROM activity_edits
ORDER BY activity_id ASC;

-- name: SetActivityEditBounds :exec
INSERT INTO activity_edits (activity_id, edited_start, edited_end, deleted_at, kept, dismissed_at, updated_at)
VALUES (sqlc.arg(activity_id)::text, sqlc.arg(edited_start)::timestamptz, sqlc.arg(edited_end)::timestamptz,
        NULL, false, NULL, sqlc.arg(updated_at)::timestamptz)
ON CONFLICT (activity_id) DO UPDATE SET
  edited_start = EXCLUDED.edited_start,
  edited_end = EXCLUDED.edited_end,
  updated_at = EXCLUDED.updated_at;

-- name: ClearActivityEditBounds :exec
UPDATE activity_edits
SET edited_start = NULL,
    edited_end = NULL,
    updated_at = sqlc.arg(updated_at)::timestamptz
WHERE activity_id = sqlc.arg(activity_id)::text;

-- name: MarkActivityDeleted :exec
INSERT INTO activity_edits (activity_id, edited_start, edited_end, deleted_at, kept, dismissed_at, updated_at)
VALUES (sqlc.arg(activity_id)::text, NULL, NULL, sqlc.arg(deleted_at)::timestamptz,
        false, NULL, sqlc.arg(updated_at)::timestamptz)
ON CONFLICT (activity_id) DO UPDATE SET
  deleted_at = EXCLUDED.deleted_at,
  updated_at = EXCLUDED.updated_at;

-- name: ClearActivityDeleted :exec
UPDATE activity_edits
SET deleted_at = NULL,
    strap_copy_kept = false,
    updated_at = sqlc.arg(updated_at)::timestamptz
WHERE activity_id = sqlc.arg(activity_id)::text;

-- name: MarkActivityKept :exec
INSERT INTO activity_edits (activity_id, edited_start, edited_end, deleted_at, kept, dismissed_at, updated_at)
VALUES (sqlc.arg(activity_id)::text, NULL, NULL, NULL, true, NULL, sqlc.arg(updated_at)::timestamptz)
ON CONFLICT (activity_id) DO UPDATE SET
  kept = true,
  updated_at = EXCLUDED.updated_at;

-- name: MarkActivityDismissed :exec
INSERT INTO activity_edits (activity_id, edited_start, edited_end, deleted_at, kept, dismissed_at, updated_at)
VALUES (sqlc.arg(activity_id)::text, NULL, NULL, NULL, false, sqlc.arg(dismissed_at)::timestamptz,
        sqlc.arg(updated_at)::timestamptz)
ON CONFLICT (activity_id) DO UPDATE SET
  dismissed_at = COALESCE(activity_edits.dismissed_at, EXCLUDED.dismissed_at),
  updated_at = EXCLUDED.updated_at;

-- name: DeleteActivityEdit :exec
DELETE FROM activity_edits
WHERE activity_id = sqlc.arg(activity_id)::text;

-- name: PutActivityEditRow :exec
INSERT INTO activity_edits (activity_id, edited_start, edited_end, deleted_at, kept, dismissed_at, updated_at,
                            strap_copy_kept)
VALUES (sqlc.arg(activity_id)::text, sqlc.arg(edited_start)::timestamptz, sqlc.arg(edited_end)::timestamptz,
        sqlc.arg(deleted_at)::timestamptz, sqlc.arg(kept)::boolean, sqlc.arg(dismissed_at)::timestamptz,
        sqlc.arg(updated_at)::timestamptz, sqlc.arg(strap_copy_kept)::boolean)
ON CONFLICT (activity_id) DO UPDATE SET
  edited_start = EXCLUDED.edited_start,
  edited_end = EXCLUDED.edited_end,
  deleted_at = EXCLUDED.deleted_at,
  kept = EXCLUDED.kept,
  dismissed_at = EXCLUDED.dismissed_at,
  updated_at = EXCLUDED.updated_at,
  strap_copy_kept = EXCLUDED.strap_copy_kept;
