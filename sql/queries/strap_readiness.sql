-- name: UpsertStrapReadiness :exec
INSERT INTO strap_readiness (
  scored_at, strap_updated_at, tz_quarter_hours, status, sleep_hrv_ms, sleep_rhr_bpm,
  insight_id, algorithm_major, algorithm_minor, score, physical, mental, hrv_score,
  skin_temp_score, resting_hr_score, breathing_score, tail, out_of_range, session_id, observed_at)
VALUES (
  sqlc.arg(scored_at), sqlc.arg(strap_updated_at), sqlc.arg(tz_quarter_hours), sqlc.arg(status),
  sqlc.arg(sleep_hrv_ms), sqlc.arg(sleep_rhr_bpm), sqlc.arg(insight_id), sqlc.arg(algorithm_major),
  sqlc.arg(algorithm_minor), sqlc.arg(score), sqlc.narg(physical), sqlc.narg(mental),
  sqlc.narg(hrv_score), sqlc.narg(skin_temp_score), sqlc.narg(resting_hr_score),
  sqlc.narg(breathing_score), sqlc.arg(tail), sqlc.arg(out_of_range), sqlc.arg(session_id),
  sqlc.arg(observed_at))
ON CONFLICT (day_key, flag_key) DO UPDATE SET
  scored_at = EXCLUDED.scored_at,
  strap_updated_at = EXCLUDED.strap_updated_at,
  tz_quarter_hours = EXCLUDED.tz_quarter_hours,
  status = EXCLUDED.status,
  sleep_hrv_ms = EXCLUDED.sleep_hrv_ms,
  sleep_rhr_bpm = EXCLUDED.sleep_rhr_bpm,
  insight_id = EXCLUDED.insight_id,
  algorithm_major = EXCLUDED.algorithm_major,
  algorithm_minor = EXCLUDED.algorithm_minor,
  score = EXCLUDED.score,
  physical = EXCLUDED.physical,
  mental = EXCLUDED.mental,
  hrv_score = EXCLUDED.hrv_score,
  skin_temp_score = EXCLUDED.skin_temp_score,
  resting_hr_score = EXCLUDED.resting_hr_score,
  breathing_score = EXCLUDED.breathing_score,
  tail = EXCLUDED.tail,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT strap_readiness.out_of_range
  AND (EXCLUDED.strap_updated_at, EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (strap_readiness.strap_updated_at, strap_readiness.observed_at, strap_readiness.session_id COLLATE "C");

-- name: ListStrapReadiness :many
SELECT day_key, score, sleep_hrv_ms, sleep_rhr_bpm, hrv_score, skin_temp_score,
       resting_hr_score, breathing_score, observed_at
FROM strap_readiness
WHERE NOT out_of_range
  AND day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
ORDER BY day_key;
