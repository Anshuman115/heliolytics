-- name: UpsertStressSamples :exec
INSERT INTO stress_samples (sampled_at, source, stress, session_id, observed_at, out_of_range)
SELECT v.sampled_at, v.source, v.stress, v.session_id, v.observed_at, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(source)::text[]),
  unnest(sqlc.arg(stress)::smallint[]),
  unnest(sqlc.arg(session_id)::text[]),
  unnest(sqlc.arg(observed_at)::timestamptz[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(sampled_at, source, stress, session_id, observed_at, out_of_range)
ON CONFLICT (sampled_at, source, flag_key) DO UPDATE SET
  stress = EXCLUDED.stress,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT stress_samples.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (stress_samples.observed_at, stress_samples.session_id COLLATE "C");

-- name: ListStressSamples :many
SELECT sampled_at, stress, session_id, observed_at
FROM stress_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
  AND source = sqlc.arg(source)::text AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: MaxStressSampleAt :one
SELECT sampled_at FROM stress_samples
WHERE source = '0x13' AND NOT out_of_range
  AND (sqlc.narg(session_id)::text IS NULL OR session_id = sqlc.narg(session_id)::text)
ORDER BY sampled_at DESC
LIMIT 1;

-- name: StressDayBounds :many
(SELECT day_key FROM stress_samples WHERE source = '0x13' AND NOT out_of_range ORDER BY sampled_at ASC LIMIT 1)
UNION ALL
(SELECT day_key FROM stress_samples WHERE source = '0x13' AND NOT out_of_range ORDER BY sampled_at DESC LIMIT 1);

-- name: ListStressSamplesByKeys :many
SELECT sampled_at, source, stress, session_id, observed_at, out_of_range
FROM stress_samples
WHERE sampled_at = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY sampled_at ASC;
