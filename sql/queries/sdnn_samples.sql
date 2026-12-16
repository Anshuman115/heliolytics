-- name: UpsertSdnnSamples :exec
INSERT INTO sdnn_samples (sampled_at, tz_quarter_hours, sdnn_centi_ms, session_id, observed_at, out_of_range)
SELECT v.sampled_at, v.tz_quarter_hours, v.sdnn_centi_ms,
       sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(tz_quarter_hours)::smallint[]),
  unnest(sqlc.arg(sdnn_centi_ms)::bigint[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(sampled_at, tz_quarter_hours, sdnn_centi_ms, out_of_range)
ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
  tz_quarter_hours = EXCLUDED.tz_quarter_hours,
  sdnn_centi_ms = EXCLUDED.sdnn_centi_ms,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT sdnn_samples.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (sdnn_samples.observed_at, sdnn_samples.session_id COLLATE "C");

-- name: ListSdnnSamplesByKeys :many
SELECT sampled_at, tz_quarter_hours, sdnn_centi_ms, session_id, observed_at, out_of_range
FROM sdnn_samples
WHERE sampled_at = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY sampled_at ASC;

-- name: ListSdnnDays :many
SELECT day_key,
       AVG(sdnn_centi_ms)::float8 AS mean_centi_ms,
       (ARRAY_AGG(sdnn_centi_ms ORDER BY sampled_at DESC))[1]::float8 AS last_centi_ms
FROM sdnn_samples
WHERE day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
  AND NOT out_of_range
GROUP BY day_key
ORDER BY day_key ASC;
