-- name: UpsertStepSamples :exec
INSERT INTO step_samples (sampled_at, steps, session_id, observed_at, out_of_range)
SELECT v.sampled_at, v.steps, v.session_id, v.observed_at, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(steps)::smallint[]),
  unnest(sqlc.arg(session_id)::text[]),
  unnest(sqlc.arg(observed_at)::timestamptz[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(sampled_at, steps, session_id, observed_at, out_of_range)
ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
  steps = EXCLUDED.steps,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT step_samples.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (step_samples.observed_at, step_samples.session_id COLLATE "C");

-- name: ListStepSamples :many
SELECT sampled_at, steps, session_id, observed_at
FROM step_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
  AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: MaxStepSampleAt :one
SELECT sampled_at FROM step_samples
WHERE NOT out_of_range
  AND (sqlc.narg(session_id)::text IS NULL OR session_id = sqlc.narg(session_id)::text)
ORDER BY sampled_at DESC
LIMIT 1;

-- name: StepDayBounds :many
(SELECT day_key FROM step_samples WHERE NOT out_of_range ORDER BY sampled_at ASC LIMIT 1)
UNION ALL
(SELECT day_key FROM step_samples WHERE NOT out_of_range ORDER BY sampled_at DESC LIMIT 1);

-- name: ListStepSamplesByKeys :many
SELECT sampled_at, steps, session_id, observed_at, out_of_range
FROM step_samples
WHERE sampled_at = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY sampled_at ASC;
