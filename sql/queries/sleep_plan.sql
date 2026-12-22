-- name: SelectSleepPlan :one
SELECT wake_weekday, wake_weekend, days_mask, wind_down_lead_min, updated_at
FROM sleep_plan
WHERE singleton;

-- name: UpsertSleepPlan :exec
INSERT INTO sleep_plan (wake_weekday, wake_weekend, days_mask, wind_down_lead_min, updated_at)
VALUES (
  sqlc.arg(wake_weekday)::text,
  sqlc.arg(wake_weekend)::text,
  sqlc.arg(days_mask)::text,
  sqlc.narg(wind_down_lead_min)::int,
  sqlc.arg(updated_at)::timestamptz
)
ON CONFLICT (singleton) DO UPDATE
SET wake_weekday = EXCLUDED.wake_weekday,
    wake_weekend = EXCLUDED.wake_weekend,
    days_mask = EXCLUDED.days_mask,
    wind_down_lead_min = COALESCE(sqlc.narg(wind_down_lead_min)::int, sleep_plan.wind_down_lead_min),
    updated_at = EXCLUDED.updated_at;
