-- name: UpsertStepSamples :exec
INSERT INTO step_samples (sampled_at, steps, session_id, observed_at, out_of_range)
SELECT v.sampled_at, v.steps, sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(steps)::smallint[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(sampled_at, steps, out_of_range)
ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
  steps = EXCLUDED.steps,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT step_samples.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (step_samples.observed_at, step_samples.session_id COLLATE "C");

-- name: ListStepSamples :many
SELECT sampled_at, steps
FROM step_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
  AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: SumStepsInWindows :many
SELECT w.id::text AS id, sum(s.steps)::bigint AS steps
FROM ROWS FROM (
  unnest(sqlc.arg(ids)::text[]),
  unnest(sqlc.arg(from_at)::timestamptz[]),
  unnest(sqlc.arg(to_at)::timestamptz[])
) AS w(id, from_at, to_at)
JOIN step_samples s
  ON s.sampled_at >= w.from_at AND s.sampled_at < w.to_at AND NOT s.out_of_range
GROUP BY w.id;

-- name: MaxStepSampleAt :one
SELECT sampled_at FROM step_samples
WHERE NOT out_of_range
  AND (sqlc.narg(session_id)::text IS NULL OR session_id = sqlc.narg(session_id)::text)
ORDER BY sampled_at DESC
LIMIT 1;

-- name: ListStepSamplesByKeys :many
SELECT sampled_at, steps, session_id, observed_at, out_of_range
FROM step_samples
WHERE sampled_at = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY sampled_at ASC;
