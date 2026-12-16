-- name: SelectGoals :one
SELECT steps, sleep_min, active_hours, workouts_per_week, active_kcal
FROM goals
WHERE singleton;

-- name: UpsertGoals :exec
INSERT INTO goals (steps, sleep_min, active_hours, workouts_per_week, active_kcal)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (singleton) DO UPDATE
SET steps = EXCLUDED.steps,
    sleep_min = EXCLUDED.sleep_min,
    active_hours = EXCLUDED.active_hours,
    workouts_per_week = EXCLUDED.workouts_per_week,
    active_kcal = EXCLUDED.active_kcal;

-- name: ReadGoalHistory :one
SELECT coalesce(sum(steps), 0)::bigint AS steps_sum, count(steps) AS steps_days,
       coalesce(sum(sleep_mins), 0)::bigint AS sleep_sum, count(sleep_mins) AS sleep_days,
       coalesce(sum(workout_count), 0)::bigint AS workouts
FROM daily_metrics
WHERE day_key >= sqlc.arg(first_day)::date AND day_key < sqlc.arg(today)::date;
