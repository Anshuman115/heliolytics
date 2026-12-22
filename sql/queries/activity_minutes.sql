-- name: UpsertActivityMinutes :exec
INSERT INTO activity_minutes (sampled_at, raw_record, out_of_range, session_id, observed_at)
SELECT v.sampled_at, v.raw_record, v.out_of_range, sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz
FROM ROWS FROM (
  unnest(sqlc.arg(sample_times)::timestamptz[]),
  unnest(sqlc.arg(records)::bytea[]),
  unnest(sqlc.arg(flags)::boolean[])
) AS v(sampled_at, raw_record, out_of_range)
ON CONFLICT (sampled_at, flag_key, blank) DO UPDATE SET
  raw_record = EXCLUDED.raw_record,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT activity_minutes.blank AND NOT activity_minutes.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      > (activity_minutes.observed_at, activity_minutes.session_id COLLATE "C");

-- name: ListUsableActivityMinutes :many
SELECT sampled_at, raw_record, off_wrist
FROM activity_minutes
WHERE NOT blank
  AND NOT out_of_range
  AND sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
ORDER BY sampled_at ASC;
