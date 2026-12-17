-- name: ListNotes :many
SELECT slot, text
FROM notes
WHERE day_key = sqlc.arg(day)::date
ORDER BY slot;

-- name: ListAllNotes :many
SELECT day_key, slot, text
FROM notes
ORDER BY day_key, slot;

-- name: UpsertNote :exec
INSERT INTO notes (day_key, slot, text)
VALUES (sqlc.arg(day)::date, sqlc.arg(slot)::text, sqlc.arg(text)::text)
ON CONFLICT (day_key, slot) DO UPDATE
SET text = EXCLUDED.text;
