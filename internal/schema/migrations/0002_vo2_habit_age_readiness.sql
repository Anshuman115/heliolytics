ALTER TABLE profile
  ADD COLUMN body_confirmed_at    TIMESTAMPTZ,
  ADD COLUMN activity_answered_at TIMESTAMPTZ;

UPDATE profile SET body_confirmed_at = updated_at
WHERE height_cm IS NOT NULL AND weight_kg IS NOT NULL;

CREATE TABLE habit_days (
  day_key       DATE PRIMARY KEY,
  worn_minutes  BYTEA NOT NULL CHECK (octet_length(worn_minutes) = 180),
  steps         INT CHECK (steps >= 0),
  night_low_bpm DOUBLE PRECISION CHECK (night_low_bpm BETWEEN 30 AND 230),
  night_rmssd_n SMALLINT NOT NULL CHECK (night_rmssd_n >= 0)
);

CREATE TABLE habit_age_weeks (
  as_of         DATE PRIMARY KEY CHECK (EXTRACT(DOW FROM as_of) = 0),
  model_version INT NOT NULL,
  evidence      INT NOT NULL CHECK (evidence >= 0),
  reply         JSONB NOT NULL CHECK (jsonb_typeof(reply) = 'object'),
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE strap_readiness (
  scored_at        TIMESTAMPTZ NOT NULL,
  strap_updated_at BIGINT NOT NULL CHECK (strap_updated_at BETWEEN 0 AND 4294967295),
  tz_quarter_hours SMALLINT NOT NULL CHECK (tz_quarter_hours BETWEEN -128 AND 127),
  status           SMALLINT NOT NULL CHECK (status BETWEEN 0 AND 255),
  sleep_hrv_ms     SMALLINT NOT NULL CHECK (sleep_hrv_ms BETWEEN 0 AND 255),
  sleep_rhr_bpm    SMALLINT NOT NULL CHECK (sleep_rhr_bpm BETWEEN 0 AND 255),
  insight_id       SMALLINT NOT NULL CHECK (insight_id BETWEEN 0 AND 255),
  algorithm_major  SMALLINT NOT NULL CHECK (algorithm_major BETWEEN 0 AND 255),
  algorithm_minor  SMALLINT NOT NULL CHECK (algorithm_minor BETWEEN 0 AND 255),
  score            SMALLINT NOT NULL CHECK (score BETWEEN 0 AND 255) CHECK (out_of_range OR score <= 100),
  physical         SMALLINT CHECK (physical BETWEEN 0 AND 254),
  mental           SMALLINT CHECK (mental BETWEEN 0 AND 254),
  hrv_score        SMALLINT CHECK (hrv_score BETWEEN 0 AND 254),
  skin_temp_score  SMALLINT CHECK (skin_temp_score BETWEEN 0 AND 254),
  resting_hr_score SMALLINT CHECK (resting_hr_score BETWEEN 0 AND 254),
  breathing_score  SMALLINT CHECK (breathing_score BETWEEN 0 AND 254),
  tail             BYTEA NOT NULL CHECK (octet_length(tail) = 22),
  session_id       TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at      TIMESTAMPTZ NOT NULL,
  out_of_range     BOOLEAN NOT NULL DEFAULT false,
  day_key          DATE GENERATED ALWAYS AS ((scored_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key         TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (day_key, flag_key)
);

DO $grants$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'heliolytics_app') THEN
    RETURN;
  END IF;

  GRANT SELECT, INSERT, UPDATE ON habit_days, habit_age_weeks, strap_readiness TO heliolytics_app;
  GRANT DELETE ON habit_days, habit_age_weeks TO heliolytics_app;
END
$grants$;
