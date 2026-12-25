-- name: LatestPaiMaxHr :one
SELECT max_hr FROM pai_records
WHERE NOT out_of_range
ORDER BY sampled_at DESC
LIMIT 1;

-- name: UpsertPaiRecord :exec
INSERT INTO pai_records (sampled_at, max_hr, out_of_range, session_id, observed_at)
VALUES (sqlc.arg(sampled_at), sqlc.arg(max_hr), sqlc.arg(out_of_range), sqlc.arg(session_id), sqlc.arg(observed_at))
ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
  max_hr = EXCLUDED.max_hr,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT pai_records.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (pai_records.observed_at, pai_records.session_id COLLATE "C");
