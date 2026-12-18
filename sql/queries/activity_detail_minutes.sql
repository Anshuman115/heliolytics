-- name: UpsertActivityDetailMinutes :exec
INSERT INTO activity_detail_minutes (
  sampled_at, version, distance_type, floors, run, fat_burn, stand, walk, sit,
  steps, calories, distance_cm, out_of_range, session_id, observed_at
)
SELECT v.sampled_at, v.version, v.distance_type, v.floors, v.run, v.fat_burn,
       v.stand, v.walk, v.sit, v.steps, v.calories, v.distance_cm, v.out_of_range,
       sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz
FROM ROWS FROM (
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(version)::smallint[]),
  unnest(sqlc.arg(distance_type)::smallint[]),
  unnest(sqlc.arg(floors)::smallint[]),
  unnest(sqlc.arg(run)::smallint[]),
  unnest(sqlc.arg(fat_burn)::smallint[]),
  unnest(sqlc.arg(stand)::smallint[]),
  unnest(sqlc.arg(walk)::smallint[]),
  unnest(sqlc.arg(sit)::smallint[]),
  unnest(sqlc.arg(steps)::smallint[]),
  unnest(sqlc.arg(calories)::smallint[]),
  unnest(sqlc.arg(distance_cm)::int[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(sampled_at, version, distance_type, floors, run, fat_burn, stand, walk,
       sit, steps, calories, distance_cm, out_of_range)
ON CONFLICT (sampled_at, flag_key, blank) DO UPDATE SET
  version = EXCLUDED.version,
  distance_type = EXCLUDED.distance_type,
  floors = EXCLUDED.floors,
  run = EXCLUDED.run,
  fat_burn = EXCLUDED.fat_burn,
  stand = EXCLUDED.stand,
  walk = EXCLUDED.walk,
  sit = EXCLUDED.sit,
  steps = EXCLUDED.steps,
  calories = EXCLUDED.calories,
  distance_cm = EXCLUDED.distance_cm,
  out_of_range = EXCLUDED.out_of_range,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT activity_detail_minutes.blank AND NOT activity_detail_minutes.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (activity_detail_minutes.observed_at, activity_detail_minutes.session_id COLLATE "C");

-- name: ListActivityDetailMinutesByDay :many
SELECT sampled_at, floors
FROM activity_detail_minutes
WHERE day_key = sqlc.arg(day)::date
  AND NOT blank
  AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: ListPostureMinutesByDay :many
SELECT sampled_at, run, walk, stand, sit
FROM activity_detail_minutes
WHERE day_key = sqlc.arg(day)::date
  AND NOT blank
  AND NOT out_of_range
ORDER BY sampled_at ASC;

-- name: ListActivityDetailTotals :many
SELECT day_key, SUM(floors)::int AS floors
FROM activity_detail_minutes
WHERE day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
  AND NOT blank
  AND NOT out_of_range
GROUP BY day_key
ORDER BY day_key ASC;

-- name: ListDistanceMinutesRange :many
SELECT sampled_at, distance_cm
FROM activity_detail_minutes
WHERE day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
  AND NOT blank
  AND NOT out_of_range
ORDER BY sampled_at ASC;
