-- name: ListJournalDays :many
SELECT day_key, tags, text
FROM journal_days
WHERE day_key >= sqlc.arg(from_day)::date AND day_key <= sqlc.arg(to_day)::date
ORDER BY day_key;

-- name: UpsertJournalDay :exec
INSERT INTO journal_days (day_key, tags, text)
VALUES (sqlc.arg(day)::date, sqlc.arg(tags)::text[], sqlc.arg(text)::text)
ON CONFLICT (day_key) DO UPDATE
SET tags = EXCLUDED.tags,
    text = EXCLUDED.text,
    updated_at = now();

-- name: DeleteJournalDay :exec
DELETE FROM journal_days
WHERE day_key = sqlc.arg(day)::date;

-- name: FirstJournalDay :one
SELECT day_key
FROM journal_days
ORDER BY day_key
LIMIT 1;

-- name: ListOwnJournalTags :many
SELECT tag::text AS tag
FROM journal_days, unnest(tags) AS tag
WHERE tag <> ALL (sqlc.arg(fixed)::text[])
GROUP BY tag
ORDER BY count(*) DESC, tag
LIMIT sqlc.arg(most)::int;
