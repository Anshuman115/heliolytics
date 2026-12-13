-- name: UpsertTemperatureSamples :exec
-- on_wrist is written false for new keys and never changed here; the wear
-- refresh has its own maintenance statement.
INSERT INTO temperature_samples (sampled_at, celsius, on_wrist, session_id, observed_at, out_of_range)
SELECT v.sampled_at, v.celsius, false, v.session_id, v.observed_at, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(celsius)::numeric[]),
  unnest(sqlc.arg(session_id)::text[]),
  unnest(sqlc.arg(observed_at)::timestamptz[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(sampled_at, celsius, session_id, observed_at, out_of_range)
ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
  celsius = EXCLUDED.celsius,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT temperature_samples.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (temperature_samples.observed_at, temperature_samples.session_id COLLATE "C");

-- name: ListTemperatureSamples :many
SELECT sampled_at, (celsius * 100)::int AS centi_c, on_wrist, session_id, observed_at
FROM temperature_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
  AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: MaxTemperatureSampleAt :one
SELECT sampled_at FROM temperature_samples
WHERE NOT out_of_range
  AND (sqlc.narg(session_id)::text IS NULL OR session_id = sqlc.narg(session_id)::text)
ORDER BY sampled_at DESC
LIMIT 1;

-- name: TemperatureCompact :many
WITH filtered AS (
  SELECT day_key, sampled_at, celsius
  FROM temperature_samples
  WHERE on_wrist
    AND NOT out_of_range
    AND sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
), computed AS (
  SELECT day_key, sampled_at, celsius::float8 AS value,
         MIN(sampled_at) OVER (PARTITION BY day_key) AS day_start
  FROM filtered
)
SELECT day_key, day_start::timestamptz AS start_time,
       array_agg(floor(EXTRACT(EPOCH FROM (sampled_at - day_start)))::int ORDER BY sampled_at)::int[] AS offsets,
       array_agg(value ORDER BY sampled_at)::float8[] AS values
FROM computed
GROUP BY day_key, day_start
ORDER BY start_time ASC;

-- name: RefreshTemperatureWear :many
-- A temperature sample is on wrist only when it is in the 0..50 C served range
-- and a usable same-minute 0x01 activity row is present and not off wrist.
UPDATE temperature_samples t
SET on_wrist = candidate.worn
FROM (
  SELECT ts.sampled_at,
         (ts.celsius >= 0 AND ts.celsius <= 50 AND EXISTS (
            SELECT 1 FROM activity_minutes a
            WHERE NOT a.blank
              AND NOT a.out_of_range
              AND NOT a.off_wrist
              AND a.sampled_at = date_trunc('minute', ts.sampled_at)
         )) AS worn
  FROM temperature_samples ts
  WHERE NOT ts.out_of_range
    AND ts.sampled_at >= sqlc.arg(from_at) AND ts.sampled_at < sqlc.arg(to_at)
) AS candidate
WHERE NOT t.out_of_range
  AND t.sampled_at = candidate.sampled_at
  AND t.on_wrist IS DISTINCT FROM candidate.worn
RETURNING t.sampled_at AS sampled_at, t.on_wrist AS on_wrist;

-- name: ListActivityMinutesForWear :many
SELECT sampled_at, off_wrist
FROM activity_minutes
WHERE NOT blank
  AND NOT out_of_range
  AND sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
ORDER BY sampled_at ASC;

-- name: TemperatureDayBounds :many
(SELECT day_key FROM temperature_samples WHERE NOT out_of_range ORDER BY sampled_at ASC LIMIT 1)
UNION ALL
(SELECT day_key FROM temperature_samples WHERE NOT out_of_range ORDER BY sampled_at DESC LIMIT 1);

-- name: ListTemperatureSamplesByKeys :many
SELECT sampled_at, (celsius * 100)::int AS centi_c, session_id, observed_at, out_of_range
FROM temperature_samples
WHERE sampled_at = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY sampled_at ASC;
