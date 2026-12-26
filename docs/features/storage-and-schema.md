# Storage and schema

PostgreSQL stores the data. TimescaleDB partitions the sample tables by time.

Most SQL lives in `sql/queries/*.sql`, and sqlc generates `internal/store/db` from it. Three places hold hand-written SQL instead:

- `internal/schema/migrations/*.sql` defines the schema.
- `databaseIdentitySQL` in `internal/store/replay.go` reads the rebuild identity from `public.rebuild_database_identity()`.
- `internal/testutil` creates, drops and inspects disposable test databases. This includes the `pg_control_system()` query in `internal/testutil/disposable`.

The files in `internal/schema/migrations` are compiled into the server. The `migrate` command runs each new file once, in order, each in its own transaction, and records it in `schema_versions`. Never edit a released file: add the next number. `0001_initial.sql` creates the extensions, tables, indexes, constraints, the identity function and the grants. `0004_drop_unused.sql` deletes the tables, views and columns that nothing reads, with their data; the raw uploads stay. A later file lets `strap_readiness.sleep_hrv_ms` be null, for a night without an HRV value; it changes no stored rows.

## Tables

| Table | Holds |
|---|---|
| `sync_sessions` | The upload envelope: device, start, end, battery, catalog JSON |
| `ingest_results` | The original response for each committed upload, preserved across rebuilds |
| `raw_blobs` | The exact bytes of each session and type, with SHA-256 |
| `heart_rate_samples` | Heart rate keyed by instant and source: `0x01` and manual `0x02` (25 to 250 bpm); `0x4C`, `0x55` and `0x57` (30 to 220 bpm). |
| `daily_resting_hr` | Strap `0x3A` readings; latest eligible value (30 to 120 bpm) per IST day |
| `daily_max_hr` | Strap `0x3D` readings; highest eligible value (30 to 220 bpm) per IST day |
| `workout_effects` | `0x3B` workout effects keyed by `effect_time`: recovery minutes, end time, the two VO2 max values and `out_of_range` |
| `step_samples` | Steps per minute, including a measured zero |
| `activity_minutes` | All eight `0x01` bytes, off-wrist, blank and temporal validity; wear evidence requires `NOT blank AND NOT out_of_range` |
| `activity_detail_minutes` | `0x58` minute fields: version, floors, run, stand, walk, sit, distance in cm, blank and temporal validity; served floors require `NOT blank AND NOT out_of_range` |
| `workout_hr_samples` | `0x06` per-second workout heart rate keyed by track id and second, with nullable `workout_started_at` link, raw bpm, out-of-range flag and provenance; only linked eligible rows are served |
| `temperature_samples` | Celsius with two decimals and the on-wrist flag |
| `hrv_samples` | RMSSD in milliseconds |
| `sdnn_samples` | SDNN in raw 0.01 ms (`sdnn_centi_ms`, served 1 to 400 ms) |
| `sleep_oxygen_nights` | `0x4A` event count keyed by `belong_time`, with out-of-range flag and sleep-day key |
| `stress_samples` | Stress spots (`0x12`) and minute scores (`0x13`), keyed by instant and source; flagged rows are retained separately per session. Only eligible minute scores feed the daily average and coverage. |
| `resp_samples` | Breaths per minute |
| `spo2_samples` | `0x25` SpO2, automatic and manual |
| `sleep_sessions` | Canonical sleep winners, with the day key and the stages. Stage minutes sum to the total, except for a nap with no stages, which stores 0 in all four stage columns |
| `activities` | Canonical workouts and auto activities, keyed by start and kind; `has_detail` comes from a linked non-empty `0x06` page |
| `sleep_observations` | Every sleep candidate that a session submitted |
| `workout_observations` | Every workout candidate that a session submitted |
| `pai_scores` | Device PAI score with its record time and the part keys that supplied it |
| `pai_records` | The strap's maximum heart rate from each PAI record, by record time; flagged copies stay beside valid ones |
| `strap_readiness` | `ch0049_08` strap scores, one eligible row per IST day (latest strap update); flagged copies stay per session. The day's readiness; joined on read, not copied to `daily_metrics` |
| `daily_metrics` | One row for each supported day, written by the rollup |
| `coverage` | One watermark for each measured type |
| `transfer_cursors` | One confirmed next START for each accepted part key |
| `profile` | The single profile row: core fields, display preferences, extras, sleep need and max HR override |
| `goals` | The five saved targets in one row, absent until the first save |
| `battery_readings` | Decoded strap battery replies and pushes, one row per probe entry |
| `habit_days` | Per-day inputs of VO2 max and Habit Age: worn minutes as one bit each, steps of a day worn 600 minutes, the lowest 30-minute heart rate of the main sleep and its RMSSD count |
| `habit_age_weeks` | The Habit Age reply saved for each Sunday |
| `server_settings` | One row: the password hash and the server ID |
| `devices` | Signed-in devices: name, client kind, token hash and last use |
| `ai_settings` | One row: the AI service, address, model and format, the switches for AI and briefs, and the encrypted key and headers |
| `ai_chatgpt` | One row: the ChatGPT sign-in with its encrypted tokens, and the host ID that outlives a sign-out |
| `ai_chats` | Chats with their title |
| `ai_messages` | Questions and answers in order, with status, error code, sources and token counts; one running answer per chat |
| `ai_usage_days` | Answers asked for per IST day, for the daily limit |
| `ai_briefs` | The last morning note per day and review per week, with the hash of its input and the attempts of that day; `text` is null when it was refused |
| `journal_days` | Tags and text per IST day; an empty day has no row |

The sample tables are hypertables on `sampled_at` with 90-day chunks. A policy compresses chunks older than 30 days. Compression is segmented by `source` for heart rate and SpO2 only. The other tables are not hypertables and are not compressed.

## Habit inputs and saved weeks

Each upload, sleep edit or workout edit rewrites the `habit_days` rows of the days it changed and the nights that began on them. At start the server fills every stored day that has no row in the background, newest first, one day per transaction; it goes on after a restart. Each of these edits and the end of the fill also save the current Sunday in `habit_age_weeks`, or removes it when the estimate is withheld. An earlier Sunday stays as it was shown, except when an upload adds history to its window or the rules change: `model_version` names the rules of a saved week, and a week saved under other rules is computed again at start. A rebuild recomputes every saved Sunday.

## Nullability and value limits

NULL means missing, never zero. The sample tables keep out-of-range readings separately from eligible values at the same instant. A flagged reading cannot replace a valid one, even if it arrives later. Measurements, coverage and supported days exclude flagged samples. A measured zero stays zero. The `daily_metrics` counts are NOT NULL; averages, minimums and scores stay nullable.

The store also checks values before it writes. For example, activity steps in `workout_observations` and auto `activities` must be from 0 to 2147483647 (`health.MaxSteps`, the INT column maximum). `exercise_duration_s` must fit a signed 32-bit integer. A value outside a limit returns an `InvalidRowError`.

`activities` and `workout_observations` store the nullable `0x05` summary columns `track_id`, `exercise_duration_s`, `aerobic_te` and `vo2max_raw`. Missing fields stay null, never zero; values are stored as sent. Auto activities leave these columns null.

## Session and raw envelopes

The application role can only insert and select on `sync_sessions`, `ingest_results` and `raw_blobs`. A repeated upload with the same session ID returns the recorded response only when the device, start, end, battery, catalog and every payload byte match. The catalog comparison ignores JSON formatting. A changed catalog, timestamp, battery, device, type set or payload returns `ErrSessionConflict`. The API answers that with 409 `session_conflict`, and the transaction writes nothing.

The server keeps all raw data. No job deletes raw rows, sessions, samples or candidates.

## Sample ordering

Each sample row stores `observed_at`, which is the `ended_at` of the session that wrote it, and that `session_id`. A write replaces the row only when its `(observed_at, session_id)` is at least the stored pair. Session IDs compare bytewise. A newer observation takes over the row even when the value is the same. That lineage change alone does not trigger a rollup. An older upload can never replace a newer value.

Duplicate keys inside one batch collapse when the values match. They fail with `InvalidRowError` when the values differ, before any statement runs. Each statement is a set-based UNNEST of at most 4096 rows.

## Sleep and workout reconciliation

Sleep uploads insert their candidates into `sleep_observations`. The store reconciles sleep by `day_key` as one group: all observations of the winning session for that sleep day are the group. Among every session with an observation on that day, the greatest `(observed_at, session_id)` wins, even when the new group is a nap-only night. The canonical `sleep_sessions` rows for that day become the winning group, so stale rows such as removed naps are deleted and a moved day key reports both old and new days in the mutation. A session with no eligible observation for a day writes no rows for it and never erases an earlier group. A retried session whose candidates differ from the stored ones returns `ErrSessionConflict`.

Workout uploads insert their candidates into `workout_observations`, including the `0x05` summary fields. Then the store reconciles each group of overlapping candidates:

1. Grow the group over every stored candidate that overlaps it, including candidates that lost before.
2. Sort the candidates by `observed_at` descending, then session ID bytewise descending, then start ascending, then end ascending.
3. Keep a candidate when its half-open interval overlaps no candidate that is already kept.
4. Delete the canonical rows that did not win, then upsert the winners.

This keeps the rejected history and allows intervals that only touch at an endpoint. A newer candidate can bring back a candidate that lost before. A change to any summary field makes the candidate differ from its stored copy, so a retry conflicts and a winning change reconciles the canonical row. Auto activities are separate rows. Workout reconciliation never deletes them, and auto replacement never changes workouts.

`0x06` samples insert into `workout_hr_samples` keyed by track id, second and flagged key. After candidate reconciliation, the store links rows whose track id equals a canonical workout's `track_id` and sets `has_detail` on that workout from the linked sample count. A `0x05` or `0x06` upload in either order runs the same link step. Rows whose id matches no canonical workout remain stored with `workout_started_at` null and are never served. Deleting a canonical workout clears the link on its samples.

## Canonical change reporting

Each canonical write returns a `Mutation`. It holds the affected IST days, the old and new instant intervals, and a `Changed` flag. A point sample reports `[timestamp, timestamp+1µs)`. A sleep or activity row reports its full old and new ranges. A lineage-only update reports no days and no intervals, so it never triggers a rollup.

## Daily domain

A day is supported when an eligible row of a sample table that feeds daily values (`0x01` only from `heart_rate_samples`), `sleep_sessions`, `activities` or `pai_scores` falls on it.

The minute means aggregate eligible non-spot heart rate per UTC minute and source, truncating the mean to whole bpm. The minute input for calorie and intensity calculations takes the first available source: `0x57`, `0x4C`, `0x55`, then `0x01`, leaving missing minutes empty. Only `0x01` heart rate rows trigger legacy daily rollups, drive auto-activity detection, appear in the existing HR endpoints, or support a day.

The `ListCanonicalDayKeys` query checks each day with `sampled_at` bounds, so TimescaleDB can skip unrelated chunks. `Tx.ListCanonicalDayKeys` returns the supported subset of the days you pass in. `Tx.NormalizeDailyDomain` deletes the `daily_metrics` rows of unsupported days in that set. It fails if a supported day has no computed row. Raw sessions, the profile, coverage and losing candidates never support a day.

## Coverage

`coverage` stores one row for each measured type. `Tx.WriteUpload` recomputes the exact canonical maximum of each submitted type inside the ingest transaction. It deletes a watermark when no rows are left. `transfer_cursors` is separate: a catalog entry's `cursor` (RFC3339 with a zone) requires a successful transfer and no partial or failed decoding. Rejected transfers never advance, even if bytes arrived. The `0x05` and `0x06` entries advance together only when both carry the same instant. An explicitly `empty` detail without a file counts as success when paired with a successful summary. A mark is raised by per-key maximum, never lowered, never keyed by device MAC and never derived from canonical rows. `Store.GetCoverage` reads `coverage`, `transfer_cursors` and `sync_sessions`; the response `types` keep exactly the measured keys and `cursors` maps part keys to marks.

The measured types are `0x01 0x05 0x06 0x0D 0x13 0x25 0x2E 0x38 0x46 0x48 0x49`. The raw-only `0x26` never appears. These types have special rules:

- `0x01` is the later of the latest step sample and the latest `0x01` heart rate sample.
- `0x05` and `0x48` use the latest end time of a canonical workout or sleep session.
- `0x06` uses the latest end time of a canonical workout that has detail.
- `0x0D` uses the PAI record time, not the upload time.

A watermark helps the phone plan what to fetch. It does not prove that every earlier minute exists.

## Identity and rebuilds

`public.rebuild_database_identity()` is a `SECURITY DEFINER` function with a fixed `search_path`. It returns `system_identifier`, the database OID and the database name. The schema revokes execute from PUBLIC and grants nothing to the application role, so only the owner can call it.

`Store.Identity` maps that row to `DatabaseIdentity`. `rebuild.All` validates the source and the target before it changes anything. It also checks the container, project label, volume, loopback host and port. It refuses a database in these cases:

- The Docker-inspected system identifier differs from the queried `Identity.SystemIdentifier`. The error names the role, "source" or "target".
- The database name is not an allowed disposable name.
- The source and target identities are equal. Two DSNs that reach one database through different host names fail here.
- The live identity of a store differs from the identity in the scope.
- The target is not empty or does not have the current schema.

Rebuild copies the saved profile, goals, check-ins and journal before replaying uploads. It is test-only tooling. The production image does not contain it.

## Grants

The schema grants the application role `SELECT, INSERT, UPDATE` on the sample tables, `sleep_sessions`, `activities`, `pai_scores`, `pai_records`, `daily_metrics`, `coverage`, `transfer_cursors`, `profile`, `goals` and `devices`. It grants `SELECT, INSERT, UPDATE, DELETE` on the AI tables and `journal_days`. It grants `SELECT, INSERT` on `sync_sessions`, `ingest_results`, `raw_blobs`, `sleep_observations` and `workout_observations`. It grants only `SELECT` on `server_settings`. Of the other tables, it grants `DELETE` only on `devices`, `sleep_sessions`, `activities`, `coverage` and `daily_metrics`. The role cannot call the identity function.

The grants run only when the `heliolytics_app` role exists, so a test database without that role still initializes. `migrate` creates the role with `APP_DB_PASSWORD` before it runs the files.
