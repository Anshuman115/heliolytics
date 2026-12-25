-- name: UpsertWorkoutEffects :exec
INSERT INTO workout_effects (
  effect_time, max_hr, recovery_min, optimal_load_min, optimal_load_max,
  last_valid_vo2max, end_time, epoc, vo2max, aerobic_te, anaerobic_te,
  weekly_load, monthly_load, fields, out_of_range, session_id, observed_at
)
SELECT v.effect_time, v.max_hr::bigint, v.recovery_min::bigint,
       v.optimal_load_min::bigint, v.optimal_load_max::bigint,
       v.last_valid_vo2max::bigint, v.end_time::bigint,
       v.epoc::real, v.vo2max::real, v.aerobic_te::real, v.anaerobic_te::real,
       v.weekly_load::real, v.monthly_load::real, v.fields::jsonb,
       v.out_of_range, sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz
FROM ROWS FROM (
  unnest(sqlc.arg(effect_time)::timestamptz[]),
  unnest(sqlc.arg(max_hr)::numeric[]),
  unnest(sqlc.arg(recovery_min)::numeric[]),
  unnest(sqlc.arg(optimal_load_min)::numeric[]),
  unnest(sqlc.arg(optimal_load_max)::numeric[]),
  unnest(sqlc.arg(last_valid_vo2max)::numeric[]),
  unnest(sqlc.arg(end_time)::numeric[]),
  unnest(sqlc.arg(epoc)::numeric[]),
  unnest(sqlc.arg(vo2max)::numeric[]),
  unnest(sqlc.arg(aerobic_te)::numeric[]),
  unnest(sqlc.arg(anaerobic_te)::numeric[]),
  unnest(sqlc.arg(weekly_load)::numeric[]),
  unnest(sqlc.arg(monthly_load)::numeric[]),
  unnest(sqlc.arg(fields)::jsonb[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(effect_time, max_hr, recovery_min, optimal_load_min, optimal_load_max,
       last_valid_vo2max, end_time, epoc, vo2max, aerobic_te, anaerobic_te,
       weekly_load, monthly_load, fields, out_of_range)
ON CONFLICT (effect_time, flag_key) DO UPDATE SET
  max_hr = EXCLUDED.max_hr,
  recovery_min = EXCLUDED.recovery_min,
  optimal_load_min = EXCLUDED.optimal_load_min,
  optimal_load_max = EXCLUDED.optimal_load_max,
  last_valid_vo2max = EXCLUDED.last_valid_vo2max,
  end_time = EXCLUDED.end_time,
  epoc = EXCLUDED.epoc,
  vo2max = EXCLUDED.vo2max,
  aerobic_te = EXCLUDED.aerobic_te,
  anaerobic_te = EXCLUDED.anaerobic_te,
  weekly_load = EXCLUDED.weekly_load,
  monthly_load = EXCLUDED.monthly_load,
  fields = EXCLUDED.fields,
  out_of_range = EXCLUDED.out_of_range,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT workout_effects.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (workout_effects.observed_at, workout_effects.session_id COLLATE "C");

-- name: ListWorkoutEffectsByKeys :many
SELECT effect_time, max_hr, recovery_min, optimal_load_min, optimal_load_max,
       last_valid_vo2max, end_time, epoc, vo2max, aerobic_te, anaerobic_te,
       weekly_load, monthly_load, fields, session_id, observed_at, out_of_range
FROM workout_effects
WHERE effect_time = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY effect_time ASC;

-- name: ListRecoveryEffectsFrom :many
SELECT effect_time, recovery_min, end_time
FROM workout_effects
WHERE NOT out_of_range
  AND end_time IS NOT NULL
  AND end_time > 0
  AND to_timestamp(end_time::double precision) >= sqlc.arg(from_at)::timestamptz
ORDER BY end_time ASC;

-- name: ListRecoveryEffectsBetween :many
SELECT effect_time, recovery_min, end_time
FROM workout_effects
WHERE NOT out_of_range
  AND end_time IS NOT NULL
  AND end_time > 0
  AND to_timestamp(end_time::double precision) >= sqlc.arg(from_at)::timestamptz
  AND to_timestamp(end_time::double precision) <= sqlc.arg(to_at)::timestamptz
ORDER BY end_time ASC;

-- name: ListVO2EffectsBetween :many
SELECT coalesce(to_timestamp(nullif(greatest(end_time, 0), 0)::double precision), effect_time)::timestamptz AS ended_at,
       vo2max
FROM workout_effects
WHERE NOT out_of_range
  AND coalesce(to_timestamp(nullif(greatest(end_time, 0), 0)::double precision), effect_time)
      BETWEEN sqlc.arg(from_at)::timestamptz AND sqlc.arg(to_at)::timestamptz
ORDER BY ended_at;

-- name: LatestValidVO2Before :one
SELECT coalesce(to_timestamp(nullif(greatest(end_time, 0), 0)::double precision), effect_time)::timestamptz AS ended_at,
       last_valid_vo2max
FROM workout_effects
WHERE NOT out_of_range
  AND last_valid_vo2max > 0
  AND coalesce(to_timestamp(nullif(greatest(end_time, 0), 0)::double precision), effect_time) < sqlc.arg(before_at)::timestamptz
ORDER BY ended_at DESC
LIMIT 1;
