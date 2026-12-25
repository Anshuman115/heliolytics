-- Tables, views and columns that no code reads. The raw uploads in raw_blobs stay.
DROP VIEW canonical_day_keys, heart_rate_minute_mean;

DROP TABLE workout_plans, notes, live_activity_snapshots, strap_auth_info,
  strap_connection_size, battery_module_info, sleep_oxygen_events, workout_recovery_hr;

ALTER TABLE battery_readings
  DROP COLUMN source, DROP COLUMN flags, DROP COLUMN last_charge_at,
  DROP COLUMN last_charge_level, DROP COLUMN raw, DROP COLUMN observed_at;

ALTER TABLE heart_rate_samples DROP COLUMN tz_quarter_hours;
ALTER TABLE daily_resting_hr DROP COLUMN tz_quarter_hours;
ALTER TABLE daily_max_hr DROP COLUMN tz_quarter_hours;
ALTER TABLE sdnn_samples DROP COLUMN tz_quarter_hours;
ALTER TABLE spo2_samples DROP COLUMN mode;

ALTER TABLE workout_effects
  DROP COLUMN max_hr, DROP COLUMN optimal_load_min, DROP COLUMN optimal_load_max,
  DROP COLUMN epoc, DROP COLUMN aerobic_te, DROP COLUMN anaerobic_te,
  DROP COLUMN weekly_load, DROP COLUMN monthly_load, DROP COLUMN fields, DROP COLUMN day_key;

ALTER TABLE activity_minutes DROP COLUMN mode;
ALTER TABLE activity_minutes DROP COLUMN day_key;
ALTER TABLE workout_hr_samples DROP COLUMN day_key;

ALTER TABLE activity_detail_minutes DROP COLUMN distance_type;
ALTER TABLE activity_detail_minutes DROP COLUMN fat_burn;
ALTER TABLE activity_detail_minutes DROP COLUMN steps;
ALTER TABLE activity_detail_minutes DROP COLUMN calories;

ALTER TABLE sleep_oxygen_nights
  DROP COLUMN valid_time, DROP COLUMN odi_refined, DROP COLUMN odi_score,
  DROP COLUMN odi_disp_code, DROP COLUMN version;

ALTER TABLE pai_records
  DROP COLUMN version, DROP COLUMN timezone, DROP COLUMN activity_scores,
  DROP COLUMN zone_pai, DROP COLUMN zone_minutes, DROP COLUMN daily_pai,
  DROP COLUMN total_pai, DROP COLUMN resting_hr, DROP COLUMN record_index,
  DROP COLUMN record_type, DROP COLUMN next_day_scores, DROP COLUMN gender,
  DROP COLUMN age, DROP COLUMN zone_limits, DROP COLUMN sources;

ALTER TABLE strap_readiness
  DROP COLUMN tz_quarter_hours, DROP COLUMN status, DROP COLUMN insight_id,
  DROP COLUMN algorithm_major, DROP COLUMN algorithm_minor, DROP COLUMN physical,
  DROP COLUMN mental, DROP COLUMN tail;

ALTER TABLE activities
  DROP COLUMN sport_subtype, DROP COLUMN total_duration_s,
  DROP COLUMN anaerobic_te, DROP COLUMN training_load;
ALTER TABLE workout_observations
  DROP COLUMN sport_subtype, DROP COLUMN total_duration_s,
  DROP COLUMN anaerobic_te, DROP COLUMN training_load;

ALTER TABLE phone_workouts
  DROP COLUMN effort, DROP COLUMN laps, DROP COLUMN updated_at,
  DROP COLUMN plan, DROP COLUMN events, DROP COLUMN peak_hr_by_round;
ALTER TABLE activity_edits DROP COLUMN strap_copy_kept, DROP COLUMN updated_at;
ALTER TABLE sleep_edits DROP COLUMN updated_at;

ALTER TABLE daily_metrics DROP COLUMN readiness, DROP COLUMN updated_at;
ALTER TABLE daily_energy DROP COLUMN minutes_with_data;
ALTER TABLE coverage DROP COLUMN updated_at;
ALTER TABLE transfer_cursors DROP COLUMN updated_at;
ALTER TABLE profile DROP COLUMN updated_at;
ALTER TABLE sleep_plan DROP COLUMN updated_at;
ALTER TABLE habit_age_weeks DROP COLUMN updated_at;
