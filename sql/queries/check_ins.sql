-- name: SelectCheckIn :one
SELECT score, answered_at
FROM check_ins
WHERE day_key = sqlc.arg(day)::date;

-- name: UpsertCheckIn :exec
INSERT INTO check_ins (day_key, score, answered_at)
VALUES (sqlc.arg(day)::date, sqlc.arg(score)::smallint, sqlc.arg(answered_at)::timestamptz)
ON CONFLICT (day_key) DO UPDATE
SET score = EXCLUDED.score,
    answered_at = CASE
      WHEN check_ins.score = EXCLUDED.score THEN check_ins.answered_at
      ELSE EXCLUDED.answered_at
    END;

-- name: ListCheckIns :many
SELECT day_key, score, answered_at
FROM check_ins
ORDER BY day_key;
