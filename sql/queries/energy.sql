-- name: UpsertDailyEnergy :exec
WITH v AS (
  SELECT * FROM ROWS FROM (
    unnest(sqlc.arg(day_key)::date[]),
    unnest(sqlc.arg(total_kcal)::int[]),
    unnest(sqlc.arg(minutes_with_data)::int[])
  ) AS t(day_key, total_kcal, minutes_with_data)
)
INSERT INTO daily_energy (day_key, total_kcal, minutes_with_data)
SELECT day_key, total_kcal, minutes_with_data FROM v
ON CONFLICT (day_key) DO UPDATE SET
  total_kcal = EXCLUDED.total_kcal,
  minutes_with_data = EXCLUDED.minutes_with_data
WHERE (daily_energy.total_kcal, daily_energy.minutes_with_data)
      IS DISTINCT FROM (EXCLUDED.total_kcal, EXCLUDED.minutes_with_data);

-- name: DeleteDailyEnergy :exec
DELETE FROM daily_energy
WHERE day_key = ANY(sqlc.arg(days)::date[]);

-- name: ListDailyEnergy :many
SELECT day_key, total_kcal, minutes_with_data
FROM daily_energy
WHERE day_key >= sqlc.arg(from_day) AND day_key <= sqlc.arg(to_day)
ORDER BY day_key ASC;

-- name: ListServedRestingHr :many
SELECT day_key, resting_hr
FROM daily_metrics
WHERE day_key >= sqlc.arg(from_day) AND day_key <= sqlc.arg(to_day)
  AND resting_hr IS NOT NULL
ORDER BY day_key ASC;
