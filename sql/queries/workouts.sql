-- name: GetPhoneWorkout :one
SELECT client_id, id, sport_id, sport_family, state, started_at, ended_at,
       distance_m, pace_sec_per_km, elapsed_sec, steps, effort, plan, events,
       peak_hr_by_round, laps, pauses, request_hash, updated_at, day_key
FROM phone_workouts
WHERE client_id = sqlc.arg(client_id)::text;

-- name: UpsertPhoneWorkout :exec
INSERT INTO phone_workouts (client_id, id, sport_id, sport_family, state,
  started_at, ended_at, distance_m, pace_sec_per_km, elapsed_sec, steps, effort,
  plan, events, peak_hr_by_round, laps, pauses, request_hash, updated_at)
VALUES (
  sqlc.arg(client_id)::text, sqlc.arg(id)::text, sqlc.arg(sport_id)::text,
  sqlc.narg(sport_family)::text, sqlc.arg(state)::text,
  sqlc.arg(started_at)::timestamptz, sqlc.narg(ended_at)::timestamptz,
  sqlc.narg(distance_m)::int, sqlc.narg(pace_sec_per_km)::int,
  sqlc.narg(elapsed_sec)::int, sqlc.narg(steps)::int, sqlc.narg(effort)::int,
  sqlc.narg(plan)::text::jsonb, sqlc.arg(events)::jsonb, sqlc.arg(peak_hr_by_round)::jsonb,
  sqlc.arg(laps)::jsonb, sqlc.arg(pauses)::jsonb, sqlc.arg(request_hash)::bytea,
  sqlc.arg(updated_at)::timestamptz
)
ON CONFLICT (client_id) DO UPDATE SET
  id = EXCLUDED.id,
  sport_id = EXCLUDED.sport_id,
  sport_family = EXCLUDED.sport_family,
  state = EXCLUDED.state,
  started_at = EXCLUDED.started_at,
  ended_at = EXCLUDED.ended_at,
  distance_m = EXCLUDED.distance_m,
  pace_sec_per_km = EXCLUDED.pace_sec_per_km,
  elapsed_sec = EXCLUDED.elapsed_sec,
  steps = EXCLUDED.steps,
  effort = EXCLUDED.effort,
  plan = EXCLUDED.plan,
  events = EXCLUDED.events,
  peak_hr_by_round = EXCLUDED.peak_hr_by_round,
  laps = EXCLUDED.laps,
  pauses = EXCLUDED.pauses,
  request_hash = EXCLUDED.request_hash,
  updated_at = EXCLUDED.updated_at;

-- name: GetPhoneWorkoutByID :one
SELECT sqlc.embed(phone_workouts)
FROM phone_workouts
WHERE id = sqlc.arg(id)::text;

-- name: ListPhoneWorkouts :many
SELECT client_id, id, sport_id, sport_family, state, started_at, ended_at,
       distance_m, pace_sec_per_km, elapsed_sec, steps, effort, plan, events,
       peak_hr_by_round, laps, pauses, request_hash, updated_at, day_key
FROM phone_workouts
ORDER BY client_id ASC;

-- name: ListPhoneWorkoutSamples :many
SELECT client_id, seq, ts, lat, lng, acc_m, hr, distance_m
FROM phone_workout_samples
WHERE client_id = sqlc.arg(client_id)::text
ORDER BY seq ASC;

-- name: ListAllPhoneWorkoutSamples :many
SELECT client_id, seq, ts, lat, lng, acc_m, hr, distance_m
FROM phone_workout_samples
ORDER BY client_id ASC, seq ASC;

-- name: DeletePhoneWorkoutSamples :exec
DELETE FROM phone_workout_samples
WHERE client_id = sqlc.arg(client_id)::text;

-- name: InsertPhoneWorkoutSamples :exec
INSERT INTO phone_workout_samples (client_id, seq, ts, lat, lng, acc_m, hr, distance_m)
SELECT v.client_id, v.seq, v.ts, v.lat, v.lng, v.acc_m, v.hr, v.distance_m
FROM jsonb_to_recordset(sqlc.arg(samples)::jsonb) AS v(
  client_id text, seq int, ts timestamptz, lat double precision,
  lng double precision, acc_m int, hr int, distance_m int
);

-- name: ListFinishedPhoneWorkoutsOverlapping :many
SELECT id, client_id, sport_id, started_at, ended_at, distance_m, steps, events, pauses
FROM phone_workouts
WHERE state = 'finished'
  AND started_at < sqlc.arg(to_at)::timestamptz
  AND ended_at > sqlc.arg(from_at)::timestamptz
ORDER BY started_at ASC, id ASC;

-- name: PhoneWorkoutSampleStats :many
SELECT w.client_id::text AS client_id, COUNT(s.hr)::int AS hr_samples,
  COALESCE(ROUND(AVG(s.hr)), 0)::int AS avg_hr,
  COALESCE(MAX(s.hr), 0)::int AS max_hr, COALESCE(MIN(s.hr), 0)::int AS min_hr
FROM (
  SELECT unnest(sqlc.arg(client_ids)::text[]) AS client_id,
    unnest(sqlc.arg(starts)::timestamptz[]) AS started_at,
    unnest(sqlc.arg(ends)::timestamptz[]) AS ended_at
) w
JOIN phone_workout_samples s
  ON s.client_id = w.client_id
  AND s.ts >= w.started_at AND s.ts <= w.ended_at
GROUP BY w.client_id;

-- name: ListPhoneWorkoutsByDayRange :many
SELECT id, sport_id, started_at, ended_at, distance_m, steps, events
FROM phone_workouts
WHERE state = 'finished'
  AND day_key >= sqlc.arg(from_day)::date AND day_key <= sqlc.arg(to_day)::date
ORDER BY started_at ASC, id ASC;

-- name: ListFinishedPhoneWorkoutsEnergyRange :many
SELECT client_id, id, started_at, ended_at
FROM phone_workouts
WHERE state = 'finished'
  AND started_at < sqlc.arg(to_at)::timestamptz
  AND ended_at > sqlc.arg(from_at)::timestamptz
ORDER BY started_at ASC, client_id ASC;

-- name: ListFinishedPhoneHRSamplesRange :many
SELECT w.client_id, s.ts, s.hr
FROM phone_workout_samples s
JOIN phone_workouts w ON w.client_id = s.client_id
WHERE w.state = 'finished'
  AND w.started_at < sqlc.arg(to_at)::timestamptz
  AND w.ended_at > sqlc.arg(from_at)::timestamptz
  AND s.ts >= sqlc.arg(from_at)::timestamptz
  AND s.ts < sqlc.arg(to_at)::timestamptz
  AND s.hr IS NOT NULL
ORDER BY s.ts ASC, w.client_id ASC;

-- name: GetFinishedPhoneWorkoutClientIDByID :one
SELECT client_id
FROM phone_workouts
WHERE id = sqlc.arg(id)::text AND state = 'finished';

-- name: ListPhoneWorkoutDistanceSamplesByIDs :many
SELECT w.id, s.seq, s.ts, s.distance_m
FROM phone_workout_samples s
JOIN phone_workouts w ON w.client_id = s.client_id
WHERE w.id = ANY(sqlc.arg(ids)::text[])
ORDER BY w.id ASC, s.seq ASC;

-- name: ListPhoneWorkoutHRSamplesByIDs :many
SELECT w.id, s.ts, s.hr
FROM phone_workout_samples s
JOIN phone_workouts w ON w.client_id = s.client_id
WHERE w.id = ANY(sqlc.arg(ids)::text[])
  AND s.hr IS NOT NULL
ORDER BY w.id ASC, s.ts ASC, s.seq ASC;
