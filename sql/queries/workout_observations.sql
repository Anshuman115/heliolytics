-- name: InsertWorkoutObservations :exec
INSERT INTO workout_observations (session_id, started_at, kind, ended_at,
  sport_type, sport_name, calories, avg_hr, max_hr, min_hr, steps, has_detail,
  observed_at, track_id, sport_subtype, exercise_duration_s, total_duration_s,
  aerobic_te, anaerobic_te, training_load, vo2max_raw)
SELECT v.session_id, v.started_at, 'workout', v.ended_at, v.sport_type,
       v.sport_name, v.calories::smallint, v.avg_hr::smallint, v.max_hr::smallint,
       v.min_hr::smallint, v.steps::int, v.has_detail, v.observed_at,
       v.track_id::bigint, v.sport_subtype::smallint,
       v.exercise_duration_s::int, v.total_duration_s::int,
       v.aerobic_te::real, v.anaerobic_te::real, v.training_load::bigint,
       v.vo2max_raw::bigint
FROM ROWS FROM (
  unnest(sqlc.arg(session_id)::text[]),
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
  unnest(sqlc.arg(track_id)::numeric[]),
  unnest(sqlc.arg(sport_subtype)::numeric[]),
  unnest(sqlc.arg(exercise_duration_s)::numeric[]),
  unnest(sqlc.arg(total_duration_s)::numeric[]),
  unnest(sqlc.arg(aerobic_te)::numeric[]),
  unnest(sqlc.arg(anaerobic_te)::numeric[]),
  unnest(sqlc.arg(training_load)::numeric[]),
  unnest(sqlc.arg(vo2max_raw)::numeric[])
) AS v(session_id, started_at, ended_at, sport_type, sport_name, calories,
       avg_hr, max_hr, min_hr, steps, has_detail, observed_at, track_id,
       sport_subtype, exercise_duration_s, total_duration_s, aerobic_te,
       anaerobic_te, training_load, vo2max_raw)
ON CONFLICT (session_id, started_at) DO NOTHING;

-- name: ListWorkoutObservationsBySession :many
SELECT sqlc.embed(workout_observations)
FROM workout_observations
WHERE session_id = sqlc.arg(session_id)
ORDER BY started_at ASC;

-- name: ListWorkoutObservationsOverlapping :many
SELECT sqlc.embed(workout_observations)
FROM workout_observations
WHERE started_at < sqlc.arg(to_at) AND ended_at > sqlc.arg(from_at)
ORDER BY started_at ASC;
