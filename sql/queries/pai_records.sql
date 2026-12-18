-- name: LatestPaiMaxHr :one
SELECT max_hr FROM pai_records
WHERE NOT out_of_range
ORDER BY sampled_at DESC
LIMIT 1;

-- name: UpsertPaiRecord :exec
INSERT INTO pai_records (
  sampled_at, version, timezone, activity_scores, zone_pai, zone_minutes, daily_pai,
  total_pai, resting_hr, max_hr, record_index, record_type, next_day_scores, gender, age,
  zone_limits, sources, out_of_range, session_id, observed_at)
VALUES (
  sqlc.arg(sampled_at), sqlc.arg(version), sqlc.arg(timezone), sqlc.arg(activity_scores),
  sqlc.arg(zone_pai), sqlc.arg(zone_minutes), sqlc.arg(daily_pai), sqlc.arg(total_pai),
  sqlc.arg(resting_hr), sqlc.arg(max_hr), sqlc.arg(record_index), sqlc.arg(record_type),
  sqlc.narg(next_day_scores), sqlc.narg(gender), sqlc.narg(age), sqlc.narg(zone_limits),
  sqlc.arg(sources), sqlc.arg(out_of_range), sqlc.arg(session_id), sqlc.arg(observed_at))
ON CONFLICT (sampled_at, flag_key) DO UPDATE SET
  sources = (SELECT array_agg(s ORDER BY s COLLATE "C")
             FROM (SELECT DISTINCT s FROM unnest(pai_records.sources || EXCLUDED.sources) AS s) AS d),
  version = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.version ELSE pai_records.version END,
  timezone = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.timezone ELSE pai_records.timezone END,
  activity_scores = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.activity_scores ELSE pai_records.activity_scores END,
  zone_pai = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.zone_pai ELSE pai_records.zone_pai END,
  zone_minutes = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.zone_minutes ELSE pai_records.zone_minutes END,
  daily_pai = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.daily_pai ELSE pai_records.daily_pai END,
  total_pai = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.total_pai ELSE pai_records.total_pai END,
  resting_hr = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.resting_hr ELSE pai_records.resting_hr END,
  max_hr = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.max_hr ELSE pai_records.max_hr END,
  record_index = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.record_index ELSE pai_records.record_index END,
  record_type = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.record_type ELSE pai_records.record_type END,
  next_day_scores = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.next_day_scores ELSE pai_records.next_day_scores END,
  gender = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.gender ELSE pai_records.gender END,
  age = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.age ELSE pai_records.age END,
  zone_limits = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.zone_limits ELSE pai_records.zone_limits END,
  session_id = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.session_id ELSE pai_records.session_id END,
  observed_at = CASE WHEN NOT pai_records.out_of_range AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C") >= (pai_records.observed_at, pai_records.session_id COLLATE "C") THEN EXCLUDED.observed_at ELSE pai_records.observed_at END;
