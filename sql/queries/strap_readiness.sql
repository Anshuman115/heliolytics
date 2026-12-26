-- name: UpsertStrapReadiness :exec
INSERT INTO strap_readiness (
  scored_at, strap_updated_at, sleep_hrv_ms, sleep_rhr_bpm, score, hrv_score,
  skin_temp_score, resting_hr_score, breathing_score, out_of_range, session_id, observed_at)
VALUES (
  sqlc.arg(scored_at), sqlc.arg(strap_updated_at), sqlc.narg(sleep_hrv_ms),
  sqlc.arg(sleep_rhr_bpm), sqlc.arg(score), sqlc.narg(hrv_score),
  sqlc.narg(skin_temp_score), sqlc.narg(resting_hr_score),
  sqlc.narg(breathing_score), sqlc.arg(out_of_range), sqlc.arg(session_id),
  sqlc.arg(observed_at))
ON CONFLICT (day_key, flag_key) DO UPDATE SET
  scored_at = EXCLUDED.scored_at,
  strap_updated_at = EXCLUDED.strap_updated_at,
  sleep_hrv_ms = EXCLUDED.sleep_hrv_ms,
  sleep_rhr_bpm = EXCLUDED.sleep_rhr_bpm,
  score = EXCLUDED.score,
  hrv_score = EXCLUDED.hrv_score,
  skin_temp_score = EXCLUDED.skin_temp_score,
  resting_hr_score = EXCLUDED.resting_hr_score,
  breathing_score = EXCLUDED.breathing_score,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT strap_readiness.out_of_range
  AND (EXCLUDED.strap_updated_at, EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (strap_readiness.strap_updated_at, strap_readiness.observed_at, strap_readiness.session_id COLLATE "C");

-- name: ListStrapReadiness :many
SELECT day_key, score, sleep_hrv_ms, sleep_rhr_bpm, hrv_score, skin_temp_score,
       resting_hr_score, breathing_score
FROM strap_readiness
WHERE NOT out_of_range
  AND day_key BETWEEN sqlc.arg(from_day)::date AND sqlc.arg(to_day)::date
ORDER BY day_key;
