-- name: UpsertDailyRestingHr :many
WITH written AS (
  INSERT INTO daily_resting_hr (sampled_at, tz_quarter_hours, bpm, out_of_range, session_id, observed_at)
  SELECT v.sampled_at, v.tz_quarter_hours, v.bpm, v.out_of_range,
         sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz
  FROM ROWS FROM (
    unnest(sqlc.arg(sampled_at)::timestamptz[]),
    unnest(sqlc.arg(tz_quarter_hours)::smallint[]),
    unnest(sqlc.arg(bpm)::smallint[]),
    unnest(sqlc.arg(out_of_range)::boolean[])
  ) AS v(sampled_at, tz_quarter_hours, bpm, out_of_range)
  ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
    tz_quarter_hours = EXCLUDED.tz_quarter_hours, bpm = EXCLUDED.bpm,
    session_id = EXCLUDED.session_id, observed_at = EXCLUDED.observed_at
  WHERE NOT daily_resting_hr.out_of_range
    AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
        >= (daily_resting_hr.observed_at, daily_resting_hr.session_id COLLATE "C")
  RETURNING sampled_at, day_key, bpm, out_of_range
)
SELECT DISTINCT w.day_key::date AS day_key
FROM written w LEFT JOIN daily_resting_hr old
  ON old.sampled_at = w.sampled_at AND old.flag_key = ''
WHERE NOT w.out_of_range AND old.bpm IS DISTINCT FROM w.bpm;

-- name: UpsertDailyMaxHr :many
WITH written AS (
  INSERT INTO daily_max_hr (sampled_at, tz_quarter_hours, bpm, out_of_range, session_id, observed_at)
  SELECT v.sampled_at, v.tz_quarter_hours, v.bpm, v.out_of_range,
         sqlc.arg(session_id)::text, sqlc.arg(observed_at)::timestamptz
  FROM ROWS FROM (
    unnest(sqlc.arg(sampled_at)::timestamptz[]),
    unnest(sqlc.arg(tz_quarter_hours)::smallint[]),
    unnest(sqlc.arg(bpm)::smallint[]),
    unnest(sqlc.arg(out_of_range)::boolean[])
  ) AS v(sampled_at, tz_quarter_hours, bpm, out_of_range)
  ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
    tz_quarter_hours = EXCLUDED.tz_quarter_hours, bpm = EXCLUDED.bpm,
    session_id = EXCLUDED.session_id, observed_at = EXCLUDED.observed_at
  WHERE NOT daily_max_hr.out_of_range
    AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
        >= (daily_max_hr.observed_at, daily_max_hr.session_id COLLATE "C")
  RETURNING sampled_at, day_key, bpm, out_of_range
)
SELECT DISTINCT w.day_key::date AS day_key
FROM written w LEFT JOIN daily_max_hr old
  ON old.sampled_at = w.sampled_at AND old.flag_key = ''
WHERE NOT w.out_of_range AND old.bpm IS DISTINCT FROM w.bpm;

-- name: DailyRestingHr :many
SELECT DISTINCT ON (day_key) day_key, bpm
FROM daily_resting_hr
WHERE day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date AND NOT out_of_range
ORDER BY day_key, sampled_at DESC;

-- name: DailyMaxHr :many
SELECT DISTINCT ON (day_key) day_key, bpm
FROM daily_max_hr
WHERE day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date AND NOT out_of_range
ORDER BY day_key, bpm DESC, sampled_at DESC;
