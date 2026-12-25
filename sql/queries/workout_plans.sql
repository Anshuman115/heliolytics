-- name: ListWorkoutPlans :many
SELECT id, name, reps, rep_distance_m, rep_sec, rest_sec, sport_id, created_at
FROM workout_plans
ORDER BY created_at DESC, id ASC;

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
