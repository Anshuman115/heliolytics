-- name: GetManualWorkout :one
SELECT id, sport_id, started_at, ended_at, day_key
FROM manual_workouts
WHERE id = sqlc.arg(id)::text;

-- name: ListManualWorkouts :many
SELECT id, sport_id, started_at, ended_at, day_key
FROM manual_workouts
ORDER BY id ASC;

-- name: ListManualWorkoutsOverlapping :many
SELECT id, sport_id, started_at, ended_at, day_key
FROM manual_workouts
WHERE started_at < sqlc.arg(to_at)::timestamptz
  AND ended_at > sqlc.arg(from_at)::timestamptz
ORDER BY started_at ASC, id ASC;

-- name: InsertManualWorkout :exec
INSERT INTO manual_workouts (id, sport_id, started_at, ended_at)
VALUES (sqlc.arg(id)::text, sqlc.arg(sport_id)::text,
        sqlc.arg(started_at)::timestamptz, sqlc.arg(ended_at)::timestamptz);

-- name: PutManualWorkoutRow :exec
INSERT INTO manual_workouts (id, sport_id, started_at, ended_at)
VALUES (sqlc.arg(id)::text, sqlc.arg(sport_id)::text,
        sqlc.arg(started_at)::timestamptz, sqlc.arg(ended_at)::timestamptz)
ON CONFLICT (id) DO UPDATE SET
  sport_id = EXCLUDED.sport_id,
  started_at = EXCLUDED.started_at,
  ended_at = EXCLUDED.ended_at;
