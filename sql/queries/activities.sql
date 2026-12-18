-- name: ListActivitiesRange :many
SELECT sqlc.embed(activities)
FROM activities
WHERE day_key >= sqlc.arg(from_day) AND day_key <= sqlc.arg(to_day)
ORDER BY started_at ASC, kind COLLATE "C" ASC;

-- name: ListActivitiesOverlapping :many
SELECT sqlc.embed(activities)
FROM activities
WHERE started_at < sqlc.arg(to_at)::timestamptz
  AND ended_at > sqlc.arg(from_at)::timestamptz
ORDER BY started_at ASC, kind COLLATE "C" ASC;

-- name: ListActivitiesByStartSecond :many
SELECT sqlc.embed(activities)
FROM activities
WHERE kind = sqlc.arg(kind)::text
  AND started_at >= to_timestamp(sqlc.arg(unix)::bigint)
  AND started_at < to_timestamp(sqlc.arg(unix)::bigint + 1)
ORDER BY started_at ASC;

-- name: ListWorkoutSessionsOverlapping :many
SELECT sqlc.embed(activities)
FROM activities
WHERE kind = 'workout'
  AND started_at < sqlc.arg(to_at) AND ended_at > sqlc.arg(from_at)
ORDER BY started_at ASC;

-- name: ListWorkoutIntervalsRange :many
SELECT started_at, ended_at
FROM activities
WHERE kind = 'workout'
  AND started_at < sqlc.arg(to_at) AND ended_at > sqlc.arg(from_at)
ORDER BY started_at ASC;

-- name: ListAutoActivities :many
SELECT sqlc.embed(activities)
FROM activities
WHERE kind = 'auto'
  AND started_at < sqlc.arg(to_at) AND ended_at > sqlc.arg(from_at)
ORDER BY started_at ASC;

-- name: DeleteAutoActivities :exec
DELETE FROM activities
WHERE kind = 'auto'
  AND started_at < sqlc.arg(to_at) AND ended_at > sqlc.arg(from_at);

-- name: InsertAutoActivities :exec
INSERT INTO activities (started_at, kind, ended_at, sport_type, sport_name,
  calories, avg_hr, max_hr, min_hr, steps, has_detail, observed_at, session_id)
SELECT v.started_at, 'auto', v.ended_at, v.sport_type, v.sport_name,
       v.calories::smallint, v.avg_hr::smallint, v.max_hr::smallint,
       v.min_hr::smallint, v.steps::int, v.has_detail, v.observed_at, v.session_id
FROM ROWS FROM (
  unnest(sqlc.arg(started_at)::timestamptz[]),
  unnest(sqlc.arg(ended_at)::timestamptz[]),
  unnest(sqlc.arg(sport_type)::smallint[]),
  unnest(sqlc.arg(sport_name)::text[]),
  unnest(sqlc.arg(calories)::numeric[]),
  unnest(sqlc.arg(avg_hr)::numeric[]),
  unnest(sqlc.arg(max_hr)::numeric[]),
  unnest(sqlc.arg(min_hr)::numeric[]),
  unnest(sqlc.arg(steps)::numeric[]),
  unnest(sqlc.arg(has_detail)::boolean[]),
  unnest(sqlc.arg(observed_at)::timestamptz[]),
  unnest(sqlc.arg(session_id)::text[])
) AS v(started_at, ended_at, sport_type, sport_name, calories, avg_hr, max_hr,
       min_hr, steps, has_detail, observed_at, session_id)
ON CONFLICT (started_at, kind) DO UPDATE SET
  ended_at = EXCLUDED.ended_at,
  sport_type = EXCLUDED.sport_type,
  sport_name = EXCLUDED.sport_name,
  calories = EXCLUDED.calories,
  avg_hr = EXCLUDED.avg_hr,
  max_hr = EXCLUDED.max_hr,
  min_hr = EXCLUDED.min_hr,
  steps = EXCLUDED.steps,
  has_detail = EXCLUDED.has_detail,
  observed_at = EXCLUDED.observed_at,
  session_id = EXCLUDED.session_id;

-- name: UpsertWorkoutSession :exec
INSERT INTO activities (started_at, kind, ended_at, sport_type, sport_name,
  calories, avg_hr, max_hr, min_hr, steps, has_detail, observed_at, session_id,
  track_id, sport_subtype, exercise_duration_s, total_duration_s,
  aerobic_te, anaerobic_te, training_load, vo2max_raw)
VALUES (
  sqlc.arg(started_at), 'workout', sqlc.arg(ended_at), sqlc.arg(sport_type),
  sqlc.arg(sport_name), sqlc.arg(calories), sqlc.arg(avg_hr), sqlc.arg(max_hr),
  sqlc.arg(min_hr), sqlc.arg(steps), sqlc.arg(has_detail), sqlc.arg(observed_at),
  sqlc.arg(session_id), sqlc.arg(track_id), sqlc.arg(sport_subtype),
  sqlc.arg(exercise_duration_s), sqlc.arg(total_duration_s), sqlc.arg(aerobic_te),
  sqlc.arg(anaerobic_te), sqlc.arg(training_load), sqlc.arg(vo2max_raw)
)
ON CONFLICT (started_at, kind) DO UPDATE SET
  ended_at = EXCLUDED.ended_at,
  sport_type = EXCLUDED.sport_type,
  sport_name = EXCLUDED.sport_name,
  calories = EXCLUDED.calories,
  avg_hr = EXCLUDED.avg_hr,
  max_hr = EXCLUDED.max_hr,
  min_hr = EXCLUDED.min_hr,
  steps = EXCLUDED.steps,
  has_detail = EXCLUDED.has_detail,
  observed_at = EXCLUDED.observed_at,
  session_id = EXCLUDED.session_id,
  track_id = EXCLUDED.track_id,
  sport_subtype = EXCLUDED.sport_subtype,
  exercise_duration_s = EXCLUDED.exercise_duration_s,
  total_duration_s = EXCLUDED.total_duration_s,
  aerobic_te = EXCLUDED.aerobic_te,
  anaerobic_te = EXCLUDED.anaerobic_te,
  training_load = EXCLUDED.training_load,
  vo2max_raw = EXCLUDED.vo2max_raw;

-- name: DeleteWorkoutSessionsIn :exec
DELETE FROM activities
WHERE kind = 'workout' AND started_at = ANY(sqlc.arg(keys)::timestamptz[]);

-- name: MaxWorkoutEndAt :one
SELECT ended_at FROM activities
WHERE kind = 'workout'
  AND (sqlc.narg(has_detail)::boolean IS NULL OR has_detail = sqlc.narg(has_detail))
  AND (sqlc.narg(session_id)::text IS NULL OR session_id = sqlc.narg(session_id)::text)
ORDER BY ended_at DESC
LIMIT 1;

-- name: GetActivityByStartKind :one
SELECT sqlc.embed(activities)
FROM activities
WHERE started_at >= sqlc.arg(started_at)::timestamptz
  AND started_at < sqlc.arg(started_at)::timestamptz + interval '1 second'
  AND kind = sqlc.arg(kind)::text
ORDER BY started_at ASC
LIMIT 1;

-- name: LatestWorkoutBefore :one
SELECT sqlc.embed(activities)
FROM activities
WHERE kind = 'workout'
  AND sport_type = sqlc.arg(sport_type)::smallint
  AND started_at < sqlc.arg(before_at)::timestamptz
ORDER BY started_at DESC
LIMIT 1;

-- name: ListWorkoutsInStartRange :many
SELECT sqlc.embed(activities)
FROM activities
WHERE kind = 'workout'
  AND started_at >= sqlc.arg(from_at)::timestamptz
  AND started_at < sqlc.arg(to_at)::timestamptz
ORDER BY started_at ASC;
