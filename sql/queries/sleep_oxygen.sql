-- name: UpsertSleepOxygenNights :exec
INSERT INTO sleep_oxygen_nights (belong_time, event_count, session_id, observed_at, out_of_range)
SELECT v.belong_time, v.event_count,
       sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(belong_time)::timestamptz[]),
  unnest(sqlc.arg(event_count)::smallint[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(belong_time, event_count, out_of_range)
ON CONFLICT (belong_time, flag_key) DO UPDATE SET
  event_count = EXCLUDED.event_count,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT sleep_oxygen_nights.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (sleep_oxygen_nights.observed_at, sleep_oxygen_nights.session_id COLLATE "C");

-- name: ListSleepOxygenNightsByKeys :many
SELECT belong_time, event_count, session_id, observed_at, out_of_range
FROM sleep_oxygen_nights
WHERE belong_time = ANY(sqlc.arg(keys)::timestamptz[])
  AND (NOT out_of_range OR session_id = sqlc.arg(session_id)::text)
ORDER BY belong_time ASC;

-- name: ListSleepOxygenNightsByDay :many
SELECT day_key, event_count
FROM sleep_oxygen_nights
WHERE day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
  AND NOT out_of_range
ORDER BY day_key ASC, belong_time ASC;
