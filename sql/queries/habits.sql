-- name: UpsertHabitDay :exec
INSERT INTO habit_days (day_key, worn_minutes, steps, night_low_bpm, night_rmssd_n)
VALUES (sqlc.arg(day_key), sqlc.arg(worn_minutes), sqlc.arg(steps), sqlc.arg(night_low_bpm), sqlc.arg(night_rmssd_n))
ON CONFLICT (day_key) DO UPDATE SET
  worn_minutes = EXCLUDED.worn_minutes,
  steps = EXCLUDED.steps,
  night_low_bpm = EXCLUDED.night_low_bpm,
  night_rmssd_n = EXCLUDED.night_rmssd_n;

-- name: DeleteHabitDays :exec
DELETE FROM habit_days WHERE day_key = ANY(sqlc.arg(days)::date[]);

-- name: ListHabitDays :many
SELECT day_key, worn_minutes, steps, night_low_bpm, night_rmssd_n
FROM habit_days
WHERE day_key >= sqlc.arg(from_day) AND day_key <= sqlc.arg(to_day)
ORDER BY day_key;

-- name: NewestDayWithoutHabits :one
SELECT day_key
FROM daily_metrics d
WHERE NOT EXISTS (SELECT 1 FROM habit_days h WHERE h.day_key = d.day_key)
ORDER BY d.day_key DESC
LIMIT 1;

-- name: CountDaysWithoutHabits :one
SELECT count(*)
FROM daily_metrics d
WHERE d.day_key BETWEEN sqlc.arg(from_day) AND sqlc.arg(to_day)
  AND NOT EXISTS (SELECT 1 FROM habit_days h WHERE h.day_key = d.day_key);

-- name: UpsertHabitAgeWeek :exec
INSERT INTO habit_age_weeks (as_of, model_version, evidence, reply)
VALUES (sqlc.arg(as_of), sqlc.arg(model_version), sqlc.arg(evidence), sqlc.arg(reply))
ON CONFLICT (as_of) DO UPDATE SET
  model_version = EXCLUDED.model_version,
  evidence = EXCLUDED.evidence,
  reply = EXCLUDED.reply,
  updated_at = clock_timestamp();

-- name: DeleteHabitAgeWeek :exec
DELETE FROM habit_age_weeks WHERE as_of = sqlc.arg(as_of);

-- name: GetHabitAgeWeek :one
SELECT as_of, evidence, reply
FROM habit_age_weeks
WHERE as_of = sqlc.arg(as_of) AND model_version = sqlc.arg(model_version);

-- name: ListHabitAgeWeeks :many
SELECT as_of, evidence, model_version
FROM habit_age_weeks
WHERE as_of > sqlc.arg(after_day) OR model_version <> sqlc.arg(model_version)
ORDER BY as_of;

-- name: ListMergedMinuteHeartRate :many
SELECT date_trunc('minute', sampled_at)::timestamptz AS minute_at,
       floor(avg(bpm) + 0.5)::int AS bpm
FROM (
  SELECT DISTINCT ON (sampled_at) sampled_at, bpm
  FROM heart_rate_samples
  WHERE sampled_at >= sqlc.arg(from_at) AND sampled_at < sqlc.arg(to_at)
    AND source IN ('0x57', '0x4C', '0x55', '0x01')
    AND NOT out_of_range
    AND bpm BETWEEN 30 AND 230
  ORDER BY sampled_at, array_position(ARRAY['0x57', '0x4C', '0x55', '0x01'], source::text)
) merged
GROUP BY date_trunc('minute', sampled_at)
ORDER BY minute_at;
