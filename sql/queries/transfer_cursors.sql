-- name: ListTransferCursors :many
SELECT part_key, next_start FROM transfer_cursors ORDER BY part_key COLLATE "C";

-- name: AdvanceTransferCursor :exec
INSERT INTO transfer_cursors (part_key, next_start)
VALUES (sqlc.arg(part_key), sqlc.arg(next_start))
ON CONFLICT (part_key) DO UPDATE SET
  next_start = EXCLUDED.next_start
WHERE transfer_cursors.next_start < EXCLUDED.next_start;
