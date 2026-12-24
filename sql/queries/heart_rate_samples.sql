-- name: UpsertHeartRateSamples :exec
INSERT INTO heart_rate_samples (sampled_at, source, bpm, session_id, observed_at, out_of_range, tz_quarter_hours)
SELECT v.sampled_at, v.source, v.bpm, v.session_id, v.observed_at, v.out_of_range,
       CASE WHEN v.source = '0x02' THEN v.tz_quarter_hours END
FROM ROWS FROM (
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(source)::text[]),
  unnest(sqlc.arg(bpm)::smallint[]),
  unnest(sqlc.arg(session_id)::text[]),
  unnest(sqlc.arg(observed_at)::timestamptz[]),
  unnest(sqlc.arg(out_of_range)::boolean[]),
  unnest(sqlc.arg(tz_quarter_hours)::smallint[])
) AS v(sampled_at, source, bpm, session_id, observed_at, out_of_range, tz_quarter_hours)
ON CONFLICT (sampled_at, source, flag_key) DO UPDATE SET
  bpm = EXCLUDED.bpm,
  tz_quarter_hours = EXCLUDED.tz_quarter_hours,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT heart_rate_samples.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (heart_rate_samples.observed_at, heart_rate_samples.session_id COLLATE "C");

-- name: ListHeartRateSamples :many
SELECT sampled_at, source, bpm, session_id, observed_at
FROM heart_rate_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
  AND source = '0x01'
  AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: ListHeartRateMinuteSeries :many
SELECT sampled_at, bpm
FROM heart_rate_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at <= sqlc.arg(to_at)
  AND source = '0x01'
  AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: ListHeartRateMinutesInWindows :many
SELECT w.id::text AS id, s.sampled_at, s.bpm
FROM (
  SELECT unnest(sqlc.arg(ids)::text[]) AS id,
    unnest(sqlc.arg(starts)::timestamptz[]) AS started_at,
    unnest(sqlc.arg(ends)::timestamptz[]) AS ended_at
) w
JOIN heart_rate_samples s
  ON s.sampled_at >= w.started_at AND s.sampled_at <= w.ended_at
  AND s.source = '0x01'
  AND NOT s.out_of_range
ORDER BY s.sampled_at ASC;

-- name: MaxHeartRateSampleAt :one
SELECT sampled_at FROM heart_rate_samples
WHERE source = sqlc.arg(source)
  AND NOT out_of_range
  AND (sqlc.narg(session_id)::text IS NULL OR session_id = sqlc.narg(session_id)::text)
ORDER BY sampled_at DESC
LIMIT 1;

-- name: HeartRateCompact :many
WITH filtered AS (
  SELECT day_key, sampled_at, bpm
  FROM heart_rate_samples
  WHERE source = '0x01'
    AND NOT out_of_range
    AND sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
), computed AS (
  SELECT day_key, sampled_at, bpm::float8 AS value,
         MIN(sampled_at) OVER (PARTITION BY day_key) AS day_start
  FROM filtered
)
SELECT day_key, day_start::timestamptz AS start_time,
       array_agg(floor(EXTRACT(EPOCH FROM (sampled_at - day_start)))::int ORDER BY sampled_at)::int[] AS offsets,
       array_agg(value ORDER BY sampled_at)::float8[] AS values
FROM computed
GROUP BY day_key, day_start
ORDER BY start_time ASC;

-- name: HeartRateDayBounds :many
(SELECT day_key FROM heart_rate_samples WHERE source = '0x01' AND NOT out_of_range ORDER BY sampled_at ASC LIMIT 1)
UNION ALL
(SELECT day_key FROM heart_rate_samples WHERE source = '0x01' AND NOT out_of_range ORDER BY sampled_at DESC LIMIT 1);

-- name: ListHeartRateMinuteMean :many
SELECT date_trunc('minute', sampled_at)::timestamptz AS minute_at,
       source,
       (SUM(bpm) / COUNT(*))::smallint AS bpm
FROM heart_rate_samples
WHERE source <> '0x02' AND NOT out_of_range
  AND sampled_at >= date_trunc('minute', sqlc.arg(from_at)::timestamptz)
  AND sampled_at < date_trunc('minute', sqlc.arg(to_at)::timestamptz) + INTERVAL '1 minute'
GROUP BY date_trunc('minute', sampled_at), source
HAVING date_trunc('minute', sampled_at) >= sqlc.arg(from_at)::timestamptz
   AND date_trunc('minute', sampled_at) < sqlc.arg(to_at)::timestamptz
ORDER BY minute_at ASC, source COLLATE "C" ASC;

-- name: ListHeartRateSamplesByKeys :many
SELECT sampled_at, source, bpm, session_id, observed_at, out_of_range, tz_quarter_hours
FROM heart_rate_samples
WHERE sampled_at = ANY(sqlc.arg(keys)::timestamptz[])
  AND source = ANY(sqlc.arg(sources)::text[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY sampled_at ASC, source COLLATE "C" ASC;

-- name: ListHighResolutionHeartRate :many
SELECT sampled_at, source, bpm, tz_quarter_hours
FROM heart_rate_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
  AND source IN ('0x02', '0x4C', '0x55', '0x57')
  AND NOT out_of_range
ORDER BY sampled_at ASC, source COLLATE "C" ASC;

-- name: LatestHeartRateSample :one
SELECT sampled_at, source, bpm
FROM heart_rate_samples
WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
  AND source IN ('0x4C', '0x55', '0x57')
  AND NOT out_of_range
ORDER BY sampled_at DESC,
         CASE source WHEN '0x57' THEN 0 WHEN '0x4C' THEN 1 ELSE 2 END
LIMIT 1;
