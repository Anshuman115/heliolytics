-- name: BriefsWanted :one
SELECT EXISTS (SELECT 1 FROM ai_settings WHERE enabled AND briefs) AS wanted;

-- name: SelectBrief :one
SELECT text, input_hash, attempts, model, created_at
FROM ai_briefs
WHERE kind = sqlc.arg(kind)::text AND day_key = sqlc.arg(day)::date;

-- name: UpsertBrief :exec
INSERT INTO ai_briefs (kind, day_key, text, input_hash, attempts, model, created_at)
VALUES (sqlc.arg(kind)::text, sqlc.arg(day)::date, sqlc.narg(text)::text, sqlc.arg(input_hash)::bytea,
        sqlc.arg(attempts)::int, sqlc.arg(model)::text, sqlc.arg(created_at)::timestamptz)
ON CONFLICT (kind, day_key) DO UPDATE
SET text = EXCLUDED.text,
    input_hash = EXCLUDED.input_hash,
    attempts = EXCLUDED.attempts,
    model = EXCLUDED.model,
    created_at = EXCLUDED.created_at;
