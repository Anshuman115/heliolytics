-- name: SelectProfile :one
SELECT singleton, name, birth_date, sex, height_cm, weight_kg,
       units, time_format, week_start, activity_level,
       on_beta_blockers, pregnant, sleep_need_min, max_hr, zone_starts_pct, revision,
       body_confirmed_at, activity_answered_at
FROM profile
WHERE singleton;

-- name: UpsertProfile :exec
INSERT INTO profile (
  singleton, name, birth_date, sex, height_cm, weight_kg,
  units, time_format, week_start, activity_level,
  on_beta_blockers, pregnant, sleep_need_min, max_hr, zone_starts_pct, revision, updated_at,
  body_confirmed_at, activity_answered_at
)
VALUES (
  true, sqlc.arg(name), sqlc.arg(birth_date), sqlc.arg(sex),
  sqlc.arg(height_cm), sqlc.arg(weight_kg),
  sqlc.arg(units), sqlc.arg(time_format), sqlc.arg(week_start), sqlc.arg(activity_level),
  sqlc.arg(on_beta_blockers), sqlc.arg(pregnant), sqlc.arg(sleep_need_min), sqlc.arg(max_hr),
  sqlc.arg(zone_starts_pct), 1, clock_timestamp(),
  sqlc.arg(body_confirmed_at), sqlc.arg(activity_answered_at)
)
ON CONFLICT (singleton) DO UPDATE SET
  name = EXCLUDED.name,
  birth_date = EXCLUDED.birth_date,
  sex = EXCLUDED.sex,
  height_cm = EXCLUDED.height_cm,
  weight_kg = EXCLUDED.weight_kg,
  units = EXCLUDED.units,
  time_format = EXCLUDED.time_format,
  week_start = EXCLUDED.week_start,
  activity_level = EXCLUDED.activity_level,
  on_beta_blockers = EXCLUDED.on_beta_blockers,
  pregnant = EXCLUDED.pregnant,
  sleep_need_min = EXCLUDED.sleep_need_min,
  max_hr = EXCLUDED.max_hr,
  zone_starts_pct = EXCLUDED.zone_starts_pct,
  body_confirmed_at = EXCLUDED.body_confirmed_at,
  activity_answered_at = EXCLUDED.activity_answered_at,
  revision = profile.revision + 1,
  updated_at = clock_timestamp();

-- name: SetProfileRevision :exec
UPDATE profile SET revision = sqlc.arg(revision) WHERE singleton;
