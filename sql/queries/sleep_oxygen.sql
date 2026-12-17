-- name: UpsertSleepOxygenNights :exec
INSERT INTO sleep_oxygen_nights (belong_time, valid_time, odi_refined, odi_score,
  odi_disp_code, version, event_count, session_id, observed_at, out_of_range)
SELECT v.belong_time, v.valid_time, v.odi_refined, v.odi_score, v.odi_disp_code,
       v.version, v.event_count,
       sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(belong_time)::timestamptz[]),
  unnest(sqlc.arg(valid_time)::bigint[]),
  unnest(sqlc.arg(odi_refined)::bigint[]),
  unnest(sqlc.arg(odi_score)::smallint[]),
  unnest(sqlc.arg(odi_disp_code)::smallint[]),
  unnest(sqlc.arg(version)::smallint[]),
  unnest(sqlc.arg(event_count)::smallint[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(belong_time, valid_time, odi_refined, odi_score, odi_disp_code,
       version, event_count, out_of_range)
ON CONFLICT (belong_time, flag_key) DO UPDATE SET
  valid_time = EXCLUDED.valid_time,
  odi_refined = EXCLUDED.odi_refined,
  odi_score = EXCLUDED.odi_score,
  odi_disp_code = EXCLUDED.odi_disp_code,
  version = EXCLUDED.version,
  event_count = EXCLUDED.event_count,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT sleep_oxygen_nights.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (sleep_oxygen_nights.observed_at, sleep_oxygen_nights.session_id COLLATE "C");

-- name: ListSleepOxygenNightsByKeys :many
SELECT belong_time, valid_time, odi_refined, odi_score, odi_disp_code, version,
       event_count, session_id, observed_at, out_of_range
FROM sleep_oxygen_nights
WHERE belong_time = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY belong_time ASC;

-- name: ListSleepOxygenNightsByDay :many
SELECT day_key, belong_time, event_count
FROM sleep_oxygen_nights
WHERE day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
  AND NOT out_of_range
ORDER BY day_key ASC, belong_time ASC;

-- name: UpsertSleepOxygenEvents :exec
INSERT INTO sleep_oxygen_events (belong_time, slot, od_time, od_value, od_duration,
  session_id, observed_at, out_of_range)
SELECT v.belong_time, v.slot, v.od_time, v.od_value, v.od_duration,
       sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(belong_time)::timestamptz[]),
  unnest(sqlc.arg(slot)::smallint[]),
  unnest(sqlc.arg(od_time)::bigint[]),
  unnest(sqlc.arg(od_value)::bigint[]),
  unnest(sqlc.arg(od_duration)::bigint[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(belong_time, slot, od_time, od_value, od_duration, out_of_range)
ON CONFLICT (belong_time, slot, flag_key) DO UPDATE SET
  od_time = EXCLUDED.od_time,
  od_value = EXCLUDED.od_value,
  od_duration = EXCLUDED.od_duration,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT sleep_oxygen_events.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (sleep_oxygen_events.observed_at, sleep_oxygen_events.session_id COLLATE "C");

-- name: ListSleepOxygenEventsByKeys :many
SELECT belong_time, slot, od_time, od_value, od_duration, session_id, observed_at, out_of_range
FROM sleep_oxygen_events
WHERE belong_time = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY belong_time ASC, slot ASC;
