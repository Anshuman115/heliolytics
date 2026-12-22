-- name: ListWorkoutPlans :many
SELECT id, name, reps, rep_distance_m, rep_sec, rest_sec, sport_id, created_at
FROM workout_plans
ORDER BY created_at DESC, id ASC;

-- name: SelectWorkoutPlanByFields :one
SELECT id, name, reps, rep_distance_m, rep_sec, rest_sec, sport_id, created_at
FROM workout_plans
WHERE name = sqlc.arg(name)::text
  AND reps = sqlc.arg(reps)::int
  AND rep_distance_m IS NOT DISTINCT FROM sqlc.narg(rep_distance_m)::int
  AND rep_sec IS NOT DISTINCT FROM sqlc.narg(rep_sec)::int
  AND rest_sec = sqlc.arg(rest_sec)::int
  AND sport_id = sqlc.arg(sport_id)::text
LIMIT 1;

-- name: CountWorkoutPlans :one
SELECT count(*) FROM workout_plans;

-- name: InsertWorkoutPlan :exec
INSERT INTO workout_plans (id, name, reps, rep_distance_m, rep_sec, rest_sec, sport_id, created_at)
VALUES (
  sqlc.arg(id)::text,
  sqlc.arg(name)::text,
  sqlc.arg(reps)::int,
  sqlc.narg(rep_distance_m)::int,
  sqlc.narg(rep_sec)::int,
  sqlc.arg(rest_sec)::int,
  sqlc.arg(sport_id)::text,
  sqlc.arg(created_at)::timestamptz
);
