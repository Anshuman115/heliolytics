-- Must not seed health or profile rows.

CREATE EXTENSION IF NOT EXISTS timescaledb;
CREATE EXTENSION IF NOT EXISTS btree_gist;


CREATE TABLE sync_sessions (
  session_id   TEXT PRIMARY KEY,
  device_mac   TEXT NOT NULL,
  started_at   TIMESTAMPTZ NOT NULL,
  ended_at     TIMESTAMPTZ NOT NULL,
  battery_pct  SMALLINT CHECK (battery_pct BETWEEN 0 AND 100),
  catalog      JSONB NOT NULL,
  received_at  TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  CHECK (ended_at >= started_at)
);

CREATE TABLE ingest_results (
  session_id TEXT PRIMARY KEY REFERENCES sync_sessions(session_id),
  response   JSONB NOT NULL CHECK (jsonb_typeof(response) = 'object')
);

CREATE TABLE raw_blobs (
  session_id  TEXT NOT NULL REFERENCES sync_sessions(session_id),
  type_code   TEXT NOT NULL CHECK (type_code ~ '^(0x[0-9A-F]{2}|ch[0-9a-f]{4}_[0-9a-f]{2}|probe)$'),
  sha256      BYTEA NOT NULL CHECK (octet_length(sha256) = 32),
  payload     BYTEA NOT NULL,
  PRIMARY KEY (session_id, type_code)
);
CREATE INDEX raw_blobs_type_sha ON raw_blobs (type_code, sha256);

CREATE TABLE battery_readings (
  session_id          TEXT NOT NULL REFERENCES sync_sessions(session_id),
  entry_index         INT NOT NULL CHECK (entry_index >= 0),
  received_at         TIMESTAMPTZ NOT NULL,
  source              TEXT NOT NULL CHECK (source IN ('reply', 'push')),
  flags               SMALLINT NOT NULL CHECK (flags BETWEEN 0 AND 63),
  level               SMALLINT NOT NULL CHECK (level BETWEEN 0 AND 255),
  charge_state        SMALLINT CHECK (charge_state BETWEEN 0 AND 255),
  last_full_charge_at TIMESTAMPTZ,
  last_charge_at      TIMESTAMPTZ,
  last_charge_level   SMALLINT CHECK (last_charge_level BETWEEN 0 AND 255),
  battery_life_min    BIGINT CHECK (battery_life_min BETWEEN 0 AND 4294967295),
  charge_time_min     INT CHECK (charge_time_min BETWEEN 0 AND 65535),
  raw                 BYTEA NOT NULL,
  observed_at         TIMESTAMPTZ NOT NULL,
  out_of_range        BOOLEAN GENERATED ALWAYS AS (level > 100 OR COALESCE(charge_state > 2, false)) STORED NOT NULL,
  PRIMARY KEY (session_id, entry_index)
);
CREATE INDEX battery_readings_history ON battery_readings (received_at, session_id, entry_index);

CREATE TABLE battery_module_info (
  session_id     TEXT NOT NULL REFERENCES sync_sessions(session_id),
  entry_index    INT NOT NULL CHECK (entry_index >= 0),
  received_at    TIMESTAMPTZ NOT NULL,
  version        SMALLINT NOT NULL CHECK (version BETWEEN 0 AND 255),
  trickle_charge BOOLEAN,
  solar_charge   BOOLEAN,
  raw            BYTEA NOT NULL,
  observed_at    TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (session_id, entry_index)
);

CREATE TABLE strap_auth_info (
  session_id                TEXT NOT NULL REFERENCES sync_sessions(session_id),
  entry_index               INT NOT NULL CHECK (entry_index >= 0),
  received_at               TIMESTAMPTZ NOT NULL,
  status                    SMALLINT NOT NULL CHECK (status BETWEEN 0 AND 255),
  version                   SMALLINT CHECK (version BETWEEN 0 AND 255),
  api_level                 INT CHECK (api_level BETWEEN 0 AND 65535),
  allow_local_binding       SMALLINT CHECK (allow_local_binding BETWEEN 0 AND 255),
  supports_prepare_bind     SMALLINT CHECK (supports_prepare_bind BETWEEN 0 AND 255),
  bound_app_ids             SMALLINT[],
  supports_device_ready     SMALLINT CHECK (supports_device_ready BETWEEN 0 AND 255),
  new_binding_procedure     SMALLINT CHECK (new_binding_procedure BETWEEN 0 AND 255),
  unbind_to_system_clean_page SMALLINT CHECK (unbind_to_system_clean_page BETWEEN 0 AND 255),
  raw                       BYTEA NOT NULL,
  observed_at               TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (session_id, entry_index)
);
CREATE INDEX strap_auth_info_history ON strap_auth_info (received_at, session_id, entry_index);

CREATE TABLE strap_connection_size (
  session_id  TEXT NOT NULL REFERENCES sync_sessions(session_id),
  entry_index INT NOT NULL CHECK (entry_index >= 0),
  received_at TIMESTAMPTZ NOT NULL,
  n           INT NOT NULL CHECK (n BETWEEN 0 AND 65535),
  raw         BYTEA NOT NULL,
  observed_at TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (session_id, entry_index)
);
CREATE INDEX strap_connection_size_history ON strap_connection_size (received_at, session_id, entry_index);


CREATE TABLE live_activity_snapshots (
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  entry_index   INT NOT NULL CHECK (entry_index >= 0),
  received_at   TIMESTAMPTZ NOT NULL,
  source        TEXT NOT NULL CHECK (source IN ('reply', 'push')),
  status        SMALLINT CHECK (status BETWEEN 0 AND 255),
  flags         SMALLINT NOT NULL CHECK (flags BETWEEN 0 AND 255),
  steps         BIGINT NOT NULL CHECK (steps BETWEEN 0 AND 4294967295),
  running       BIGINT CHECK (running BETWEEN 0 AND 4294967295),
  walking       BIGINT CHECK (walking BETWEEN 0 AND 4294967295),
  distance_m    BIGINT CHECK (distance_m BETWEEN 0 AND 4294967295),
  calories_kcal BIGINT CHECK (calories_kcal BETWEEN 0 AND 4294967295),
  gait_raw      BYTEA,
  raw           BYTEA NOT NULL,
  day_key       DATE GENERATED ALWAYS AS ((received_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  observed_at   TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (session_id, entry_index),
  CHECK ((source = 'reply') = (status IS NOT NULL)),
  CHECK ((flags & 4) = 0 OR (flags & 8) = 0 OR (distance_m IS NOT NULL AND calories_kcal IS NOT NULL)),
  CHECK (gait_raw IS NULL OR (flags & 16) <> 0)
);
CREATE INDEX live_activity_snapshots_day ON live_activity_snapshots (day_key, received_at DESC, session_id DESC, entry_index DESC);
COMMENT ON COLUMN live_activity_snapshots.calories_kcal IS 'Strap-reported kcal; whether total or active is not established';


CREATE TABLE heart_rate_samples (
  sampled_at    TIMESTAMPTZ NOT NULL,
  source        TEXT NOT NULL CHECK (source IN ('0x01', '0x02', '0x4C', '0x55', '0x57')),
  bpm           SMALLINT NOT NULL,
  tz_quarter_hours SMALLINT,
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, source, flag_key),
  CHECK ((source = '0x02') = (tz_quarter_hours IS NOT NULL)),
  CHECK (tz_quarter_hours BETWEEN -128 AND 127),
  CHECK (out_of_range
         OR (source IN ('0x01', '0x02') AND bpm BETWEEN 25 AND 250)
         OR (source IN ('0x4C', '0x55', '0x57') AND bpm BETWEEN 30 AND 220))
);

CREATE TABLE daily_resting_hr (
  sampled_at       TIMESTAMPTZ NOT NULL,
  tz_quarter_hours SMALLINT NOT NULL CHECK (tz_quarter_hours BETWEEN -128 AND 127),
  bpm              SMALLINT NOT NULL CHECK (bpm BETWEEN 0 AND 255),
  session_id       TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at      TIMESTAMPTZ NOT NULL,
  out_of_range     BOOLEAN NOT NULL DEFAULT false,
  day_key          DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key         TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key),
  CHECK (out_of_range OR bpm BETWEEN 30 AND 120)
);
CREATE INDEX daily_resting_hr_day ON daily_resting_hr (day_key, sampled_at DESC) WHERE NOT out_of_range;

CREATE TABLE daily_max_hr (
  sampled_at       TIMESTAMPTZ NOT NULL,
  tz_quarter_hours SMALLINT NOT NULL CHECK (tz_quarter_hours BETWEEN -128 AND 127),
  bpm              SMALLINT NOT NULL CHECK (bpm BETWEEN 0 AND 255),
  session_id       TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at      TIMESTAMPTZ NOT NULL,
  out_of_range     BOOLEAN NOT NULL DEFAULT false,
  day_key          DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key         TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key),
  CHECK (out_of_range OR bpm BETWEEN 30 AND 220)
);
CREATE INDEX daily_max_hr_day ON daily_max_hr (day_key, bpm DESC, sampled_at DESC) WHERE NOT out_of_range;

CREATE TABLE workout_effects (
  effect_time       TIMESTAMPTZ NOT NULL,
  max_hr            BIGINT,
  recovery_min      BIGINT,
  optimal_load_min  BIGINT,
  optimal_load_max  BIGINT,
  last_valid_vo2max BIGINT,
  end_time          BIGINT,
  epoc              REAL,
  vo2max            REAL,
  aerobic_te        REAL,
  anaerobic_te      REAL,
  weekly_load       REAL,
  monthly_load      REAL,
  fields            JSONB NOT NULL CHECK (jsonb_typeof(fields) = 'object'),
  session_id        TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at       TIMESTAMPTZ NOT NULL,
  out_of_range      BOOLEAN NOT NULL DEFAULT false,
  day_key           DATE GENERATED ALWAYS AS ((effect_time AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key          TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (effect_time, flag_key)
);
CREATE INDEX workout_effects_day ON workout_effects (day_key, effect_time DESC) WHERE NOT out_of_range;

CREATE TABLE step_samples (
  sampled_at    TIMESTAMPTZ NOT NULL,
  steps         SMALLINT NOT NULL CHECK (out_of_range OR steps BETWEEN 0 AND 400),
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key)
);

CREATE TABLE activity_minutes (
  sampled_at    TIMESTAMPTZ NOT NULL,
  raw_record    BYTEA NOT NULL CHECK (octet_length(raw_record) = 8),
  mode          SMALLINT GENERATED ALWAYS AS (get_byte(raw_record, 0) & 15) STORED,
  off_wrist     BOOLEAN GENERATED ALWAYS AS ((get_byte(raw_record, 0) & 15) IN (3, 6) OR get_byte(raw_record, 0) = 126) STORED,
  blank         BOOLEAN GENERATED ALWAYS AS (raw_record = '\xffffffffffffffff'::bytea) STORED,
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range OR raw_record = '\xffffffffffffffff'::bytea THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key, blank)
);

CREATE TABLE activity_detail_minutes (
  sampled_at    TIMESTAMPTZ NOT NULL,
  version       SMALLINT NOT NULL CHECK (version BETWEEN 0 AND 255),
  distance_type SMALLINT NOT NULL CHECK (distance_type BETWEEN 0 AND 255),
  floors        SMALLINT NOT NULL CHECK (floors BETWEEN 0 AND 255),
  run           SMALLINT NOT NULL CHECK (run BETWEEN 0 AND 255),
  fat_burn      SMALLINT NOT NULL CHECK (fat_burn BETWEEN 0 AND 255),
  stand         SMALLINT NOT NULL CHECK (stand BETWEEN 0 AND 255),
  walk          SMALLINT NOT NULL CHECK (walk BETWEEN 0 AND 255),
  sit           SMALLINT NOT NULL CHECK (sit BETWEEN 0 AND 255),
  steps         SMALLINT NOT NULL CHECK (steps BETWEEN 0 AND 255),
  calories      SMALLINT NOT NULL CHECK (calories BETWEEN 0 AND 255),
  distance_cm   INT NOT NULL CHECK (distance_cm BETWEEN 0 AND 65535),
  blank         BOOLEAN GENERATED ALWAYS AS (version = 255) STORED,
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range OR version = 255 THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key, blank)
);
CREATE INDEX activity_detail_minutes_day ON activity_detail_minutes (day_key) WHERE NOT blank AND NOT out_of_range;

CREATE TABLE temperature_samples (
  sampled_at    TIMESTAMPTZ NOT NULL,
  celsius       NUMERIC(5,2) NOT NULL CHECK (out_of_range OR (celsius >= 0 AND celsius <= 50)),
  on_wrist      BOOLEAN NOT NULL,
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key)
);

CREATE TABLE hrv_samples (
  sampled_at    TIMESTAMPTZ NOT NULL,
  rmssd_ms      REAL NOT NULL CHECK (out_of_range OR (rmssd_ms > 0 AND rmssd_ms <= 300)),
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key)
);

CREATE TABLE sdnn_samples (
  sampled_at       TIMESTAMPTZ NOT NULL,
  tz_quarter_hours SMALLINT NOT NULL CHECK (tz_quarter_hours BETWEEN -128 AND 127),
  sdnn_centi_ms    BIGINT NOT NULL CHECK (sdnn_centi_ms BETWEEN 0 AND 4294967295)
                   CHECK (out_of_range OR sdnn_centi_ms BETWEEN 100 AND 40000),
  session_id       TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at      TIMESTAMPTZ NOT NULL,
  out_of_range     BOOLEAN NOT NULL DEFAULT false,
  day_key          DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key         TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key)
);
CREATE INDEX sdnn_samples_day ON sdnn_samples (day_key, sampled_at DESC) WHERE NOT out_of_range;

CREATE TABLE sleep_oxygen_nights (
  belong_time     TIMESTAMPTZ NOT NULL,
  valid_time      BIGINT NOT NULL CHECK (valid_time BETWEEN 0 AND 4294967295),
  odi_refined     BIGINT NOT NULL CHECK (odi_refined BETWEEN 0 AND 4294967295),
  odi_score       SMALLINT NOT NULL CHECK (odi_score BETWEEN 0 AND 255),
  odi_disp_code   SMALLINT NOT NULL CHECK (odi_disp_code BETWEEN 0 AND 255),
  version         SMALLINT NOT NULL CHECK (version BETWEEN 0 AND 255),
  event_count     SMALLINT NOT NULL CHECK (event_count BETWEEN 0 AND 255),
  session_id      TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at     TIMESTAMPTZ NOT NULL,
  out_of_range    BOOLEAN NOT NULL DEFAULT false,
  day_key         DATE GENERATED ALWAYS AS (((belong_time AT TIME ZONE 'Asia/Kolkata') + INTERVAL '2 hours')::date) STORED,
  flag_key        TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (belong_time, flag_key)
);
CREATE INDEX sleep_oxygen_nights_day ON sleep_oxygen_nights (day_key) WHERE NOT out_of_range;

CREATE TABLE sleep_oxygen_events (
  belong_time    TIMESTAMPTZ NOT NULL,
  slot           SMALLINT NOT NULL CHECK (slot BETWEEN 0 AND 239),
  od_time        BIGINT NOT NULL CHECK (od_time BETWEEN 0 AND 4294967295),
  od_value       BIGINT NOT NULL CHECK (od_value BETWEEN -2147483648 AND 2147483647),
  od_duration    BIGINT NOT NULL CHECK (od_duration BETWEEN -2147483648 AND 2147483647),
  session_id     TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at    TIMESTAMPTZ NOT NULL,
  out_of_range   BOOLEAN NOT NULL DEFAULT false,
  day_key        DATE GENERATED ALWAYS AS (((belong_time AT TIME ZONE 'Asia/Kolkata') + INTERVAL '2 hours')::date) STORED,
  flag_key       TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (belong_time, slot, flag_key)
);
CREATE INDEX sleep_oxygen_events_day ON sleep_oxygen_events (day_key) WHERE NOT out_of_range;

CREATE TABLE stress_samples (
  sampled_at    TIMESTAMPTZ NOT NULL,
  source        TEXT NOT NULL CHECK (source IN ('0x12', '0x13')),
  stress        SMALLINT NOT NULL CHECK (out_of_range OR stress BETWEEN 0 AND 100),
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, source, flag_key)
);

CREATE TABLE resp_samples (
  sampled_at    TIMESTAMPTZ NOT NULL,
  br_min        REAL NOT NULL CHECK (out_of_range OR (br_min >= 4 AND br_min <= 40)),
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key)
);

CREATE TABLE spo2_samples (
  sampled_at    TIMESTAMPTZ NOT NULL,
  source        TEXT NOT NULL CHECK (source = '0x25'),
  pct           SMALLINT NOT NULL CHECK (out_of_range OR pct BETWEEN 70 AND 100),
  mode          TEXT NOT NULL CHECK (mode IN ('auto', 'manual')),
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  day_key       DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, source, flag_key)
);


CREATE TABLE sleep_sessions (
  started_at        TIMESTAMPTZ PRIMARY KEY,
  ended_at          TIMESTAMPTZ NOT NULL,
  day_key           DATE NOT NULL,
  is_nap            BOOLEAN NOT NULL,
  score             SMALLINT CHECK (score BETWEEN 0 AND 100),
  total_mins        SMALLINT NOT NULL CHECK (total_mins >= 0 AND total_mins <= 1440),
  deep_mins         SMALLINT NOT NULL CHECK (deep_mins >= 0),
  rem_mins          SMALLINT NOT NULL CHECK (rem_mins >= 0),
  light_mins        SMALLINT NOT NULL CHECK (light_mins >= 0),
  wake_mins         SMALLINT NOT NULL CHECK (wake_mins >= 0),
  stages            JSONB NOT NULL,
  stages_truncated  BOOLEAN NOT NULL,
  observed_at       TIMESTAMPTZ NOT NULL,
  session_id        TEXT NOT NULL REFERENCES sync_sessions(session_id),
  CHECK (ended_at > started_at),
  CHECK (deep_mins + rem_mins + light_mins = total_mins),
  EXCLUDE USING gist (tstzrange(started_at, ended_at) WITH &&)
);
CREATE INDEX sleep_sessions_day ON sleep_sessions (day_key);

CREATE TABLE sleep_edits (
  id           TEXT PRIMARY KEY,
  edited_start TIMESTAMPTZ,
  edited_end   TIMESTAMPTZ,
  deleted_at   TIMESTAMPTZ,
  updated_at   TIMESTAMPTZ NOT NULL,
  CHECK ((edited_start IS NULL) = (edited_end IS NULL)),
  CHECK (edited_start IS NULL OR edited_end > edited_start)
);

CREATE TABLE activity_edits (
  activity_id  TEXT PRIMARY KEY,
  edited_start TIMESTAMPTZ,
  edited_end   TIMESTAMPTZ,
  deleted_at   TIMESTAMPTZ,
  kept         BOOLEAN NOT NULL DEFAULT false,
  dismissed_at TIMESTAMPTZ,
  updated_at   TIMESTAMPTZ NOT NULL,
  CHECK ((edited_start IS NULL) = (edited_end IS NULL)),
  CHECK (edited_start IS NULL OR edited_end > edited_start)
);

CREATE TABLE activities (
  started_at    TIMESTAMPTZ NOT NULL,
  kind          TEXT NOT NULL CHECK (kind IN ('workout', 'auto')),
  ended_at      TIMESTAMPTZ NOT NULL,
  sport_type    SMALLINT NOT NULL,
  sport_name    TEXT NOT NULL,
  calories      SMALLINT CHECK (calories BETWEEN 0 AND 10000),
  avg_hr        SMALLINT CHECK (avg_hr BETWEEN 25 AND 250),
  max_hr        SMALLINT CHECK (max_hr BETWEEN 25 AND 250),
  min_hr        SMALLINT CHECK (min_hr BETWEEN 25 AND 250),
  steps         INT CHECK (steps >= 0),
  track_id      BIGINT,
  sport_subtype SMALLINT,
  exercise_duration_s INT,
  total_duration_s INT,
  aerobic_te    REAL,
  anaerobic_te  REAL,
  training_load BIGINT,
  vo2max_raw    BIGINT,
  has_detail    BOOLEAN NOT NULL,
  observed_at   TIMESTAMPTZ NOT NULL,
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  day_key       DATE GENERATED ALWAYS AS ((started_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  PRIMARY KEY (started_at, kind),
  CHECK (ended_at > started_at)
);
CREATE INDEX activities_day ON activities (day_key);

CREATE TABLE sleep_observations
  (LIKE sleep_sessions INCLUDING DEFAULTS INCLUDING CONSTRAINTS);
ALTER TABLE sleep_observations ADD PRIMARY KEY (session_id, started_at);
ALTER TABLE sleep_observations ADD FOREIGN KEY (session_id)
  REFERENCES sync_sessions(session_id);
CREATE INDEX sleep_observations_overlap ON sleep_observations
  USING gist (tstzrange(started_at, ended_at, '[)'));

CREATE TABLE workout_observations
  (LIKE activities INCLUDING DEFAULTS INCLUDING CONSTRAINTS INCLUDING GENERATED);
ALTER TABLE workout_observations ADD PRIMARY KEY (session_id, started_at);
ALTER TABLE workout_observations ADD FOREIGN KEY (session_id)
  REFERENCES sync_sessions(session_id);
ALTER TABLE workout_observations ADD CHECK (kind = 'workout');
CREATE INDEX workout_observations_overlap ON workout_observations
  USING gist (tstzrange(started_at, ended_at, '[)'));


CREATE TABLE workout_recovery_hr (
  track_id      TIMESTAMPTZ NOT NULL,
  count         INT NOT NULL CHECK (count >= 0),
  bpm           BYTEA NOT NULL CHECK (octet_length(bpm) = count),
  session_id    TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at   TIMESTAMPTZ NOT NULL,
  out_of_range  BOOLEAN NOT NULL DEFAULT false,
  flag_key      TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (track_id, flag_key)
);


CREATE TABLE workout_hr_samples (
  track_id           BIGINT NOT NULL CHECK (track_id BETWEEN 0 AND 4294967295),
  workout_started_at TIMESTAMPTZ,
  sampled_at         TIMESTAMPTZ NOT NULL,
  bpm                SMALLINT NOT NULL CHECK (bpm BETWEEN 0 AND 255),
  session_id         TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at        TIMESTAMPTZ NOT NULL,
  out_of_range       BOOLEAN NOT NULL DEFAULT false,
  day_key            DATE GENERATED ALWAYS AS ((sampled_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  flag_key           TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (track_id, sampled_at, flag_key),
  CHECK (out_of_range OR bpm BETWEEN 30 AND 220)
);
CREATE INDEX workout_hr_samples_linked ON workout_hr_samples (workout_started_at, sampled_at)
  WHERE workout_started_at IS NOT NULL AND NOT out_of_range;
CREATE INDEX workout_hr_samples_track ON workout_hr_samples (track_id);


CREATE TABLE pai_scores (
  day_key      DATE PRIMARY KEY,
  score        SMALLINT NOT NULL CHECK (score BETWEEN 0 AND 1000),
  sampled_at   TIMESTAMPTZ NOT NULL,
  observed_at  TIMESTAMPTZ NOT NULL,
  session_id   TEXT NOT NULL REFERENCES sync_sessions(session_id),
  sources      TEXT[] NOT NULL CHECK (cardinality(sources) > 0)
);

CREATE TABLE pai_records (
  sampled_at       TIMESTAMPTZ NOT NULL,
  version          SMALLINT NOT NULL CHECK (version BETWEEN 1 AND 5),
  timezone         BIGINT NOT NULL CHECK (timezone BETWEEN 0 AND 4294967295),
  activity_scores  REAL[] NOT NULL CHECK (cardinality(activity_scores) = 7),
  zone_pai         REAL[] NOT NULL CHECK (cardinality(zone_pai) = 3),
  zone_minutes     INT[] NOT NULL CHECK (cardinality(zone_minutes) = 3),
  daily_pai        REAL NOT NULL,
  total_pai        REAL NOT NULL CHECK (out_of_range OR total_pai BETWEEN 0 AND 1000),
  resting_hr       INT NOT NULL,
  max_hr           INT NOT NULL,
  record_index     SMALLINT NOT NULL,
  record_type      SMALLINT NOT NULL,
  next_day_scores  REAL[] CHECK ((version >= 2) = (next_day_scores IS NOT NULL)
                                 AND (next_day_scores IS NULL OR cardinality(next_day_scores) = 7)),
  gender           SMALLINT CHECK ((version >= 4) = (gender IS NOT NULL)),
  age              SMALLINT CHECK ((version >= 4) = (age IS NOT NULL)),
  zone_limits      SMALLINT[] CHECK ((version >= 5) = (zone_limits IS NOT NULL)
                                     AND (zone_limits IS NULL OR cardinality(zone_limits) = 3)),
  sources          TEXT[] NOT NULL CHECK (cardinality(sources) > 0),
  out_of_range     BOOLEAN NOT NULL DEFAULT false,
  session_id       TEXT NOT NULL REFERENCES sync_sessions(session_id),
  observed_at      TIMESTAMPTZ NOT NULL,
  flag_key         TEXT GENERATED ALWAYS AS (CASE WHEN out_of_range THEN session_id ELSE '' END) STORED,
  PRIMARY KEY (sampled_at, flag_key)
);


CREATE TABLE daily_metrics (
  day_key               DATE PRIMARY KEY,
  steps                 INT CHECK (steps >= 0),
  avg_hr                REAL CHECK (avg_hr BETWEEN 25 AND 250),
  resting_hr            REAL CHECK (resting_hr BETWEEN 25 AND 250),
  hrv_rmssd_ms          REAL CHECK (hrv_rmssd_ms > 0 AND hrv_rmssd_ms <= 300),
  resp_rate             REAL CHECK (resp_rate >= 4 AND resp_rate <= 40),
  spo2_avg              REAL CHECK (spo2_avg BETWEEN 70 AND 100),
  spo2_min              SMALLINT CHECK (spo2_min BETWEEN 70 AND 100),
  spo2_sleep_avg        REAL CHECK (spo2_sleep_avg BETWEEN 70 AND 100),
  spo2_sleep_min        SMALLINT CHECK (spo2_sleep_min BETWEEN 70 AND 100),
  spo2_n                INT NOT NULL DEFAULT 0 CHECK (spo2_n >= 0),
  stress_avg            REAL CHECK (stress_avg BETWEEN 0 AND 100),
  skin_temp_night_c     REAL CHECK (skin_temp_night_c >= 0 AND skin_temp_night_c <= 50),
  skin_temp_dev_c       REAL CHECK (skin_temp_dev_c >= -20 AND skin_temp_dev_c <= 20),
  sleep_score           SMALLINT CHECK (sleep_score BETWEEN 0 AND 100),
  sleep_mins            SMALLINT CHECK (sleep_mins >= 0),
  sleep_deep_mins       SMALLINT CHECK (sleep_deep_mins >= 0),
  sleep_rem_mins        SMALLINT CHECK (sleep_rem_mins >= 0),
  sleep_light_mins      SMALLINT CHECK (sleep_light_mins >= 0),
  sleep_wake_mins       SMALLINT CHECK (sleep_wake_mins >= 0),
  time_in_bed_mins      SMALLINT CHECK (time_in_bed_mins >= 0),
  sleep_efficiency_pct  SMALLINT CHECK (sleep_efficiency_pct BETWEEN 0 AND 100),
  nap_count             SMALLINT NOT NULL DEFAULT 0 CHECK (nap_count >= 0),
  workout_count         SMALLINT NOT NULL DEFAULT 0 CHECK (workout_count >= 0),
  auto_activity_count   SMALLINT NOT NULL DEFAULT 0 CHECK (auto_activity_count >= 0),
  workout_calories      INT CHECK (workout_calories >= 0),
  trimp                 REAL CHECK (trimp >= 0 AND trimp <= 100000),
  pai_score             SMALLINT CHECK (pai_score BETWEEN 0 AND 1000),
  readiness             SMALLINT CHECK (readiness BETWEEN 0 AND 100),
  readiness_components  JSONB,
  updated_at            TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  CHECK (sleep_mins IS NULL OR sleep_deep_mins IS NULL OR sleep_rem_mins IS NULL
         OR sleep_light_mins IS NULL
         OR sleep_deep_mins + sleep_rem_mins + sleep_light_mins = sleep_mins),
  CHECK (time_in_bed_mins IS NULL OR sleep_mins IS NULL OR sleep_wake_mins IS NULL
         OR time_in_bed_mins = sleep_mins + sleep_wake_mins)
);


CREATE TABLE daily_energy (
  day_key           DATE PRIMARY KEY,
  total_kcal        INT NOT NULL CHECK (total_kcal >= 0),
  minutes_with_data INT NOT NULL CHECK (minutes_with_data BETWEEN 0 AND 1440)
);


CREATE TABLE coverage (
  type_code     TEXT PRIMARY KEY CHECK (type_code ~ '^(0x[0-9A-F]{2}|ch[0-9a-f]{4}_[0-9a-f]{2}|probe)$'),
  data_through  TIMESTAMPTZ NOT NULL,
  updated_at    TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE transfer_cursors (
  part_key    TEXT PRIMARY KEY CHECK (part_key ~ '^(0x[0-9A-F]{2}|ch[0-9a-f]{4}_[0-9a-f]{2}|probe)$'),
  next_start  TIMESTAMPTZ NOT NULL,
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE profile (
  singleton        BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
  name             TEXT,
  birth_date       DATE CHECK (birth_date > DATE '1900-01-01'),
  sex              TEXT CHECK (sex IN ('male', 'female')),
  height_cm        NUMERIC(4,1) CHECK (height_cm >= 50 AND height_cm <= 250),
  weight_kg        NUMERIC(4,1) CHECK (weight_kg >= 20 AND weight_kg <= 300),
  units            TEXT CHECK (units IN ('metric', 'imperial')),
  time_format      TEXT CHECK (time_format IN ('24h', '12h')),
  week_start       TEXT CHECK (week_start IN ('monday', 'sunday', 'saturday')),
  activity_level   TEXT CHECK (activity_level IN ('none', 'light', 'low', 'mid', 'high')),
  on_beta_blockers BOOLEAN,
  pregnant         BOOLEAN,
  sleep_need_min   SMALLINT CHECK (sleep_need_min BETWEEN 300 AND 720),
  max_hr           SMALLINT CHECK (max_hr BETWEEN 120 AND 230),
  zone_starts_pct  SMALLINT[] CHECK (zone_starts_pct IS NULL OR (
                     cardinality(zone_starts_pct) = 5
                     AND zone_starts_pct[1] >= 30 AND zone_starts_pct[5] < 100
                     AND zone_starts_pct[1] < zone_starts_pct[2]
                     AND zone_starts_pct[2] < zone_starts_pct[3]
                     AND zone_starts_pct[3] < zone_starts_pct[4]
                     AND zone_starts_pct[4] < zone_starts_pct[5])),
  revision         BIGINT NOT NULL DEFAULT 0,
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE goals (
  singleton         BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
  steps             INT NOT NULL CHECK (steps BETWEEN 1000 AND 50000 AND (steps - 1000) % 500 = 0),
  sleep_min         INT NOT NULL CHECK (sleep_min BETWEEN 300 AND 720 AND (sleep_min - 300) % 15 = 0),
  active_hours      INT NOT NULL CHECK (active_hours BETWEEN 1 AND 24),
  workouts_per_week INT NOT NULL CHECK (workouts_per_week BETWEEN 1 AND 14),
  active_kcal       INT NOT NULL CHECK (active_kcal BETWEEN 100 AND 2000 AND (active_kcal - 100) % 50 = 0)
);

CREATE TABLE check_ins (
  day_key     DATE PRIMARY KEY,
  score       SMALLINT NOT NULL CHECK (score BETWEEN 1 AND 5),
  answered_at TIMESTAMPTZ NOT NULL
);
CREATE TABLE sleep_plan (
  singleton          BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
  wake_weekday       TEXT NOT NULL CHECK (wake_weekday ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
  wake_weekend       TEXT NOT NULL CHECK (wake_weekend ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
  days_mask          TEXT NOT NULL CHECK (days_mask ~ '^[01]{7}$'),
  wind_down_lead_min INT CHECK (wind_down_lead_min BETWEEN 0 AND 1440),
  updated_at         TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE workout_plans (
  id             TEXT PRIMARY KEY CHECK (id ~ '^wp_[0-9a-f]{16}$'),
  name           TEXT NOT NULL CHECK (btrim(name) <> ''),
  reps           INT NOT NULL CHECK (reps > 0),
  rep_distance_m INT,
  rep_sec        INT,
  rest_sec       INT NOT NULL CHECK (rest_sec >= 0),
  sport_id       TEXT NOT NULL,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
  CHECK ((rep_distance_m IS NULL) <> (rep_sec IS NULL))
);

CREATE TABLE notes (
  day_key DATE NOT NULL,
  slot    TEXT NOT NULL,
  text    TEXT NOT NULL,
  PRIMARY KEY (day_key, slot)
);

CREATE TABLE phone_workouts (
  client_id        TEXT PRIMARY KEY,
  id               TEXT NOT NULL UNIQUE,
  sport_id         TEXT NOT NULL,
  sport_family     TEXT,
  state            TEXT NOT NULL CHECK (state IN ('recording', 'paused', 'finished')),
  started_at       TIMESTAMPTZ NOT NULL,
  ended_at         TIMESTAMPTZ,
  distance_m       INT,
  pace_sec_per_km  INT,
  elapsed_sec      INT,
  steps            INT,
  effort           INT,
  plan             JSONB,
  events           JSONB NOT NULL,
  peak_hr_by_round JSONB NOT NULL,
  laps             JSONB NOT NULL,
  pauses           JSONB NOT NULL,
  request_hash     BYTEA NOT NULL CHECK (octet_length(request_hash) = 32),
  updated_at       TIMESTAMPTZ NOT NULL,
  day_key          DATE GENERATED ALWAYS AS ((started_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  CHECK (plan IS NULL OR jsonb_typeof(plan) = 'object'),
  CHECK (jsonb_typeof(events) = 'array'),
  CHECK (jsonb_typeof(peak_hr_by_round) = 'array'),
  CHECK (jsonb_typeof(laps) = 'array'),
  CHECK (jsonb_typeof(pauses) = 'array'),
  CHECK (state <> 'finished' OR (ended_at IS NOT NULL AND ended_at > started_at))
);
CREATE INDEX phone_workouts_day ON phone_workouts (day_key) WHERE state = 'finished';

CREATE TABLE manual_workouts (
  id         TEXT PRIMARY KEY CHECK (id ~ '^man_[0-9a-f]{16}$'),
  sport_id   TEXT NOT NULL CHECK (sport_id <> ''),
  started_at TIMESTAMPTZ NOT NULL,
  ended_at   TIMESTAMPTZ NOT NULL,
  day_key    DATE GENERATED ALWAYS AS ((started_at AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  CHECK (ended_at > started_at)
);
CREATE INDEX manual_workouts_day ON manual_workouts (day_key);

CREATE TABLE phone_workout_samples (
  client_id  TEXT NOT NULL REFERENCES phone_workouts(client_id) ON DELETE CASCADE,
  seq        INT NOT NULL CHECK (seq >= 0),
  ts         TIMESTAMPTZ NOT NULL,
  lat        DOUBLE PRECISION,
  lng        DOUBLE PRECISION,
  acc_m      INT,
  hr         INT,
  distance_m INT,
  day_key    DATE GENERATED ALWAYS AS ((ts AT TIME ZONE 'Asia/Kolkata')::date) STORED,
  PRIMARY KEY (client_id, seq),
  CHECK ((lat IS NULL) = (lng IS NULL)),
  CHECK (lat IS NOT NULL OR hr IS NOT NULL)
);
CREATE INDEX phone_workout_samples_time ON phone_workout_samples (ts);
CREATE INDEX phone_workout_samples_day ON phone_workout_samples (day_key);

-- One row. server_id names this database for good, so an app can tell a new
-- sign-in on the same server from a different server.
CREATE TABLE server_settings (
  singleton      BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
  server_id      UUID NOT NULL DEFAULT gen_random_uuid(),
  password_hash  TEXT
);
INSERT INTO server_settings DEFAULT VALUES;

CREATE TABLE devices (
  id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name          TEXT NOT NULL,
  client        TEXT NOT NULL CHECK (client IN ('app', 'dashboard')),
  token_hash    BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_seen_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);


CREATE VIEW canonical_day_keys AS
SELECT day_key FROM heart_rate_samples WHERE source = '0x01' AND NOT out_of_range
UNION SELECT day_key FROM step_samples WHERE NOT out_of_range
UNION SELECT day_key FROM temperature_samples WHERE NOT out_of_range
UNION SELECT day_key FROM hrv_samples WHERE NOT out_of_range
UNION SELECT day_key FROM sdnn_samples WHERE NOT out_of_range
UNION SELECT day_key FROM stress_samples WHERE source = '0x13' AND NOT out_of_range
UNION SELECT day_key FROM resp_samples WHERE NOT out_of_range
UNION SELECT day_key FROM spo2_samples WHERE NOT out_of_range
UNION SELECT day_key FROM sleep_sessions
UNION SELECT day_key FROM activities
UNION SELECT day_key FROM manual_workouts
UNION SELECT day_key FROM pai_scores
UNION SELECT d::date FROM phone_workouts pw
  CROSS JOIN LATERAL generate_series(
    pw.day_key::timestamp,
    ((pw.ended_at - interval '1 microsecond') AT TIME ZONE 'Asia/Kolkata')::timestamp,
    interval '1 day'
  ) AS d
  WHERE pw.state = 'finished'
UNION SELECT s.day_key FROM phone_workout_samples s
  JOIN phone_workouts w ON w.client_id = s.client_id
  WHERE w.state = 'finished';

CREATE VIEW heart_rate_minute_mean AS
SELECT date_trunc('minute', sampled_at) AS minute_at,
       source,
       (SUM(bpm) / COUNT(*))::smallint AS bpm
FROM heart_rate_samples
WHERE source <> '0x02' AND NOT out_of_range
GROUP BY date_trunc('minute', sampled_at), source;


SELECT create_hypertable('heart_rate_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE heart_rate_samples SET (
  timescaledb.compress,
  timescaledb.compress_segmentby = 'source',
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('heart_rate_samples', INTERVAL '30 days');

SELECT create_hypertable('step_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE step_samples SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('step_samples', INTERVAL '30 days');

SELECT create_hypertable('activity_minutes', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE activity_minutes SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('activity_minutes', INTERVAL '30 days');

SELECT create_hypertable('workout_hr_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE workout_hr_samples SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('workout_hr_samples', INTERVAL '30 days');

SELECT create_hypertable('activity_detail_minutes', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE activity_detail_minutes SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('activity_detail_minutes', INTERVAL '30 days');

SELECT create_hypertable('temperature_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE temperature_samples SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('temperature_samples', INTERVAL '30 days');

SELECT create_hypertable('hrv_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE hrv_samples SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('hrv_samples', INTERVAL '30 days');

SELECT create_hypertable('sdnn_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE sdnn_samples SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('sdnn_samples', INTERVAL '30 days');

SELECT create_hypertable('stress_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE stress_samples SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('stress_samples', INTERVAL '30 days');

SELECT create_hypertable('resp_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE resp_samples SET (
  timescaledb.compress,
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('resp_samples', INTERVAL '30 days');

SELECT create_hypertable('spo2_samples', by_range('sampled_at', INTERVAL '90 days'));
ALTER TABLE spo2_samples SET (
  timescaledb.compress,
  timescaledb.compress_segmentby = 'source',
  timescaledb.compress_orderby = 'sampled_at DESC'
);
SELECT add_compression_policy('spo2_samples', INTERVAL '30 days');


CREATE FUNCTION public.rebuild_database_identity()
RETURNS TABLE(system_identifier text, database_oid oid, database_name text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog
AS $identity$
  SELECT c.system_identifier::text, d.oid, d.datname::text
  FROM pg_catalog.pg_control_system() AS c
  CROSS JOIN pg_catalog.pg_database AS d
  WHERE d.datname = pg_catalog.current_database()
$identity$;
REVOKE ALL ON FUNCTION public.rebuild_database_identity() FROM PUBLIC;


DO $grants$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'heliolytics_app') THEN
    RETURN;
  END IF;

  GRANT SELECT, INSERT, UPDATE ON
    heart_rate_samples, step_samples, activity_minutes, activity_detail_minutes, temperature_samples, hrv_samples,
    sdnn_samples, daily_resting_hr, daily_max_hr, workout_effects, workout_hr_samples,
    sleep_oxygen_nights, sleep_oxygen_events,
    stress_samples, resp_samples, spo2_samples, sleep_sessions, activities,
    pai_scores, pai_records, workout_recovery_hr, daily_metrics, coverage, transfer_cursors, profile, devices,
    goals, check_ins, notes, sleep_edits, sleep_plan, workout_plans, daily_energy,
    phone_workouts, manual_workouts, activity_edits
    TO heliolytics_app;

  GRANT SELECT, INSERT ON
    sync_sessions, ingest_results, raw_blobs, sleep_observations, workout_observations,
    battery_readings, battery_module_info, live_activity_snapshots,
    strap_auth_info, strap_connection_size
    TO heliolytics_app;

  GRANT SELECT, INSERT ON phone_workout_samples TO heliolytics_app;

  GRANT DELETE ON
    devices, sleep_sessions, activities, coverage, daily_metrics, sleep_edits, daily_energy,
    phone_workout_samples, activity_edits
    TO heliolytics_app;

  GRANT SELECT ON server_settings, canonical_day_keys, heart_rate_minute_mean TO heliolytics_app;
END
$grants$;
