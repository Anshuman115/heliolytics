# Ingest and parsing

The phone uploads raw band bytes. The server decodes them into typed rows and stores the upload, which never changes after that. In the same transaction it derives the daily and load values and the night comparison.

## Request

`POST /api/ingest` is a `multipart/form-data` body with three kinds of part:

- `session` is one JSON object. It has exactly `sessionId`, `startedAt`, `endedAt` and `deviceMac`, and an optional `batteryPercent`.
- `catalog` is the catalog JSON. Each `chunked[]` entry carries `code`, `roundStart` and an optional `roundSegments[]`. The parser ignores keys that it does not read.
- `<key>_raw.bin` is one part for each submitted type or channel job. The key comes from the part name, never from a filename, and must match `^(0x[0-9A-F]{2}|ch[0-9a-f]{4}_[0-9a-f]{2}|probe)$`. Every well-formed key is accepted. A key with a parser is decoded; a key without one is stored raw only.

`ingestHandler.prepare` in `internal/api/ingest.go` reads the parts with `NextRawPart` from a body that is already in memory. The body, multipart envelope included, is capped at 16 MiB (16777216 bytes), and each part at the same 16 MiB. The one exception is an upload of exactly `session`, `catalog` and one `0x07_raw.bin`: its body and its `0x07` part may use 32 MiB (33554432 bytes). The route guard reads up to 32 MiB because it reads the body before `prepare` can see the part names; `prepare` then returns 413 for any body over 16 MiB that has another part, a repeated part or a name other than those three. `prepare` also caps the upload at 40 parts, `session` and `catalog` included; a 41st part gets 400 `invalid_body`. An oversized body or part gets 413 `payload_too_large`; nothing from that upload is stored. A part cap equals the body cap, so the envelope and the other required parts reduce the usable size of a part. The phone splits large types on page boundaries. These envelope errors get 400:

| Error | Code |
|---|---|
| A `Content-Transfer-Encoding` other than identity, a nested multipart part, or a part without a name | `invalid_body` |
| A second `session`, `catalog` or type part | `invalid_body` |
| A missing `session` or `catalog` part | `invalid_body` |
| A session object with a missing, extra or wrong-type key | `invalid_body` |
| A part name whose key does not match the grammar above | `unknown_part` |
| No non-empty type part | `empty_upload` |

The session values then get 422 `invalid_session` when they break a rule. `startedAt` and `endedAt` must be RFC3339 with a zone, and `endedAt` must not be before `startedAt`. `sessionId` is 1 to 64 printable ASCII characters. `deviceMac` is six uppercase hex pairs that colons separate. `batteryPercent` is null or a whole number from 0 to 100.

The handler does not read the catalog. `parse.ParseCatalog` checks it inside the locked transaction. These catalogs get 422 `invalid_catalog`:

- An empty catalog, a `null` catalog or JSON that does not decode. A `sessionId` that is not a string fails to decode.
- A `sessionId` that is not empty and differs from the session part.
- A `chunked[]` code that appears twice.
- An explicit `null` in a recognized catalog or page field. Omit optional fields instead.

## Transaction

`ingest.Run` in `internal/ingest/ingest.go` runs the whole upload in one transaction:

1. Take the canonical lock, so two writers cannot interleave.
2. Parse the catalog with `parse.ParseCatalog`, then every submitted type with `parse.ParseBlobs`.
3. Write the session row and its exact raw bytes.
4. Write the typed rows. Sleep and workout candidates go into their observation tables. The canonical winners are reconciled from the full candidate history.
5. Refresh the coverage watermarks of the submitted types from the canonical rows.
6. If a canonical value changed, run the rollups. They refresh the temperature wear flag, replace the auto activities in the changed intervals, and write the daily and load values and the night comparison.
7. Read the per-type `dataThrough`, store the response in `ingest_results`, commit, and send the result.

Any error rolls the transaction back. When the save deadlocks with a TimescaleDB compression job, the server rolls it back and runs it again, up to three times in all. A bad catalog or a missing parse clock refuses the whole upload: it leaves no session, no raw bytes, no samples, no coverage and no daily row. A structural failure inside one type (`invalid_framing`, `count_overflow`, `malformed_protobuf`, `missing_anchor`) fails only that type. The type leaves no decoded rows, even when a complete prefix came before the failure, and its coverage does not advance. The upload still stores every other type, and the failed type's bytes stay in `raw_blobs`. A record that stops short of its length is a structural failure: no type documents a padding byte, so no tail is ignored. A version byte or marker that the parser does not know is not a failure. That type stays raw, with status `raw_only`.

A save that outlasts its request answers 503 `request_timeout` and still runs to its end, for at most 15 minutes. A retry that arrives while that save runs waits for it, and gets the same 503 when the wait is too long. An exact retry returns the original response without reprocessing the upload, even after newer data replaces its readings. The same `sessionId` with different bytes, catalog, timestamps, battery, device or type set gets 409 `session_conflict`, and the stored state does not change. The phone does not refetch the types after a 409. It reports the failure, and the next user sync fetches a new session.

The server truncates the session timestamps to UTC microseconds before it stores or compares them. It does not rewrite the raw payloads or the catalog timestamps.

Auto activity detection grows its context around every changed interval and every existing auto activity that touches it. A boundary is a missing minute, a workout minute, or more than three consecutive minutes below the cadence floor. The reads use bounded chunks, but a chunk edge is never a detector boundary. Only `auto` rows are replaced. Workouts and samples do not change.

## Types

| Code | Meaning | Parser file |
|---|---|---|
| `0x01` | Activity minute: heart rate and steps | `activity.go`, `activity_hr.go`, `steps_series.go` |
| `0x05` | Workout summary protobuf | `workout.go`, `workout_proto.go` |
| `0x06` | Workout detail TLV heart rate linked by track id | `workout_detail.go`, `workout_detail_timestamps.go` |
| `0x0D` | PAI records, versions 1 to 5 | `pai.go` |
| `ch0049_08` | Strap readiness reply (`09 status count`, then 44-byte records; cursor only) | `strap_readiness.go` |
| `ch0022_0c` | PAI channel reply (`0D status count`, then records) | `pai_channel.go` |
| `0x12` | Timestamped stress spots (cursor only) | `series.go` |
| `0x13` | Stress minutes | `series.go` |
| `0x25` | Spot SpO2 | `spo2.go` |
| `0x26` | Sleep SpO2, kept raw only | `spo2.go` |
| `0x2E` | Skin temperature minutes | `temp_samples.go` |
| `0x38` | Respiration records | `series.go` |
| `0x46` | Workout recovery heart-rate block | `recovery_hr.go` |
| `0x48` | Main sleep and naps | `sleep.go`, `sleep_nap.go` |
| `0x49` | HRV records | `series.go` |
| `0x4A` | Sleep oxygen night and 240 event slots | `breathing.go` |
| `0x4E` | SDNN records | `sdnn.go` |
| `0x58` | Activity detail minutes and floors | `activity_detail.go` |
| `0x57` | Per-second heart rate blocks | `hr_blocks.go` |
| `0x3A`, `0x3D` | Strap daily resting and maximum heart rate | `daily_hr.go` |
| `0x3B` | Workout effect protobuf | `workout_effect.go` |
| `0x02` | Manual heart rate spot readings | `hr_flat.go` |
| `0x4C`, `0x55` | Flat per-second heart rate | `hr_flat.go` |

Each `0x3A` or `0x3D` catalog page contains whole six-byte records. The signed timezone byte is stored without changing the timestamp. Out-of-range readings are retained but excluded from daily values. These types use transfer cursors, not measured coverage, and do not replace the `0x01` rollups.

Each `0x4E` page contains whole nine-byte records: a u32 UTC epoch, a signed quarter-hour timezone byte and a u32 SDNN value in 0.01 ms. The timezone is stored without shifting the timestamp. Eligible SDNN is 100 to 40,000 raw (1 to 400 ms); other values and records outside the time window stay in `sdnn_samples` with `out_of_range`. A fragment rejects the type. Like daily HR, `0x4E` uses transfer cursors, not measured coverage, and never changes readiness or `hrv_rmssd_ms`.

Each `0x4A` page contains whole 2,896-byte records: a 16-byte header (`belongTime`, `validTime`, `odiRefined`, `odiScore`, `odiDispCode`, `version`, `eventCount`) and 240 twelve-byte slots (`odTime`, `odValue`, `odDuration`). All 240 slots are stored whatever `eventCount` says; oxygen units are not established, so values stay as sent. Records outside the S1 window are stored in `sleep_oxygen_nights` and `sleep_oxygen_events` with `out_of_range` on `belong_time`. A page length that is not a multiple of 2,896 rejects the type. Like daily HR, `0x4A` uses transfer cursors, not measured coverage.

Each `0x58` page contains whole twelve-byte minute records: version, distance type, floors, run, fat-burn, stand, walk, sit, steps, a raw calorie byte and a little-endian u16 distance in centimetres. Minute `i` is the page whole-minute `headerTime` plus `i` minutes, falling back to `roundStart` only when no header time is present. Version `0xff` is a blank minute; blank minutes and minutes before 2024-01-01T00:00:00Z are stored but never served, and there is no upper time bound. Blank minutes are stored separately from non-blank ones, so a non-blank minute wins at the same instant; among eligible non-blank minutes the newer observation wins. The calorie byte stays raw and is not used. A missing anchor or a page length that is not a multiple of 12 rejects the type. Like `0x4E`, `0x58` uses transfer cursors, not measured coverage.

Each `0x3B` page is one bare protobuf, split only on the catalog `byteOffset`. Named columns store the first occurrence of the expected wire type: varints 4 `max_hr`, 11 `recovery_min`, 12 `optimal_load_min`, 13 `optimal_load_max`, 21 `last_valid_vo2max` and 26 `end_time`; fixed32 floats 6 `epoc`, 7 `vo2max`, 8 `aerobic_te`, 9 `anaerobic_te`, 15 `weekly_load` and 16 `monthly_load`, all stored as sent. A wrong wire type warns `unexpected_wire_type` and an extra expected-wire occurrence warns `duplicate_named_field`; neither drops a valid value. Every field number stays in `fields` JSONB with each occurrence's `wire` and either a decimal-string `varint` or lowercase `hex` bytes; length-delimited fields are never recursed. The row key `effect_time` is a positive field 26 epoch, else the page `headerTime`; a page with neither rejects the type with `missing_anchor`. An invalid protobuf rejects the type with `malformed_protobuf`. Rows outside the S1 window stay in `workout_effects` with `out_of_range`. `0x3B` uses transfer cursors, not measured coverage, and fields 7 and 21 do not feed VO2 max or any calorie formula. The phone's `0x3B` cursor is IST local midnight, so every later same-day sync re-sends the same page bytes. That replay is idempotent: one row per `effect_time`, and the later session replaces `session_id` and `observed_at` in place without changing a served value. `/api/recovery-time` and activity detail `recoveryHours` and `hrDropBpm` read only `effect_time`, `recovery_min` and `end_time`; `aerobic_te` here is never served as activity `trainingEffect`, which comes from the `0x05` summary. An exact retry of one session returns the stored receipt.

Each `ch0049_08` page is one reply: `09 status count`, then whole 44-byte records when the status is 0. A reply holds the days the strap still keeps, about 60 on a real strap, not only the newest. Status 2 means no data and warns nothing; any other non-zero status also gives no rows. A count that differs from the complete records warns `count_mismatch`; a short header, another first byte or a trailing fragment rejects the part. A record holds the scored day (u32 local midnight), the strap update time, a signed quarter-hour timezone, status, sleep HRV (1 to 254 ms), sleep resting heart rate (25 to 220 bpm), insight id, algorithm version, score (0 to 100), physical and mental values, the HRV, skin-temperature, resting-heart-rate and breathing sub-scores (`0xFF` is null) and 22 raw bytes. Out-of-range values or a day outside the parse window flag the row. One row is kept per IST day: the later strap update wins, then the later record, then the newer session.

Each `0x46` page is a sequence of whole blocks: a u32 workout track start in epoch seconds, a u32 bpm count and that many bpm bytes, with no per-sample time. The catalog `roundStart` does not key a block. Each block is stored in `workout_recovery_hr` under its track start; a block outside the S1 window stays with `out_of_range` and `flag_key` set to its session, so a flagged block is kept once per session. These rows are never served: recovery values come from `0x3B`. The phone's `0x46` entry carries only `roundStart` today, so every sync re-sends the full block history, which is idempotent: one eligible row per track start, and the later session replaces `count`, `bpm`, `session_id` and `observed_at` in place. If the app sends a `cursor` on a complete `0x46` transfer, the server stores it in `transfer_cursors` like any other cursor-only type; because each block carries its workout start, the next START after the latest block's start is a safe resume point.

A `0x05` summary reads field 2.1 as the start epoch and `trackId`, 7.2 as the exercise duration and 7.1 as the total duration, 3 as the sport (legacy varint field 3, or nested 3.1 sport with 3.2 subtype), 11.4 as steps, 16.1 as calories, 19.1 to 19.3 as average, maximum and minimum heart rate, 21.4 and 21.5 as fixed32 aerobic and anaerobic training effect, 21.6 as training load, and 21.7 as raw VO2max. A non-positive 21.7 stays null. Field 2.1 sets both the start and the track ID; when it is absent, the summary uses the page anchor for its marker offset (`headerTime`, then `roundStart`, then the entry `roundStart`) and leaves the track ID null. A summary with no resolvable start or no usable duration is not a workout, stays raw and counts as dropped. When both durations exist, 7.2 is the active time and the workout ends at the start plus 7.1, the wall-clock time with pauses; the end is the start plus 7.2 when 7.1 is smaller or its end fails the time limits. When 7.2 is absent, 7.1 sets the end. The last valid occurrence of an expected wire type wins, and an occurrence with another wire type never erases a valid value. Repeated summaries at one start replace each other as one unit, with the later valid summary winning. A truncated protobuf or a malformed field fails the type structurally with `malformed_protobuf` and keeps its raw bytes.

A `0x06` payload is a TLV stream read page by page. Tag 1 (at least 12 bytes) holds a u64 millisecond base in value bytes 4 to 11; tag 8 (at least 3 bytes) holds a little-endian u16 millisecond offset and a bpm byte. A known tag shorter than its minimum rejects `0x06` and leaves its bytes in `raw_blobs`; unknown tags are skipped. The base resets on every catalog page, and a tag 8 before its page's first tag 1 is not stored. Time is the base plus offset truncated to the second. A bpm outside 30 to 220 or a time outside the S1 window is stored with `out_of_range`. The same workout and second keeps the later sample in payload order; uploads use sample observation precedence. Samples are never cut at the exercise end.

Each `0x06` page links only by its catalog `roundSegments[].workoutTrackId`, the u32 epoch seconds of the canonical `0x05` workout whose `track_id` equals it, whether that summary arrives in the same upload, an earlier upload or a later one. A page without an id stores no samples. A page whose id matches no workout stores its samples unlinked (`workout_started_at` null) so a later `0x05` can link them. Both pages warn `unmatched_workout_detail`; unlinked samples are never served. A linked non-empty page sets `activities.has_detail`, and a later summary-only winner clears it when no linked samples remain.

Flat heart-rate records contain a UTC epoch timestamp and a BPM byte. The `0x02` record also contains a signed timezone byte before BPM; it is stored in quarter-hours without shifting the timestamp. Each page must contain only complete records. A fragment rejects the type without erasing raw bytes or successful siblings. These types use confirmed transfer cursors, not measured coverage. `0x4C` uses the documented five-byte layout; it has not been re-verified on hardware.

A `0x01` step byte of `0xff` means that the strap recorded nothing. A zero is a measured zero and stays a row. `0x57` decodes blocks within each catalog page (`start ts u32`, `count u16`, `count` bpm bytes, no timezone; zero-count blocks emit no rows, and blocks cannot span pages). Trailing `0xff` slots inside each counted `0x57` block are trimmed as padding (`dropped`), whereas interior `0xff` bytes stay flagged. `0x57` records only transfer cursors (`transfer_cursors`), never writes a `coverage` watermark, and never changes legacy daily metrics or `0x01` HR routes. `0x26` always returns the status `raw_only`, with a warning for its placeholder or unvalidated records. It writes no SpO2 row and never advances SpO2 coverage. Only `0x25` rows are measured SpO2.

A summary-only workout can displace a detailed winner. A `0x05` upload therefore also refreshes the `0x06` watermark, and removes it when no detailed winner remains. The response still lists only the submitted types.

`0x05` and `0x06` advance one shared transfer mark. Both cursors are stored together only when each is present, both transfers completed (an explicitly `empty` detail without a file counts) and both name the same instant; otherwise neither is stored. A cursor on only one of the two counts as a mismatch. A mismatch warns `workout_mark_mismatch offset=0 count=1` on each of the two types the upload carried; the warning never rejects the type and never changes `complete`. Two equal cursors never warn, even when the pair was withheld for a partial, rejected or empty status, which reports its own reason.

A known key without a parser is stored in `raw_blobs`, is never deleted, and gets the status `raw_only`. It writes no canonical row, so its `dataThrough` is null. It gets no warning. The known keys are listed in `health.KnownRawKeys`:

- Types whose layout is not established: `0x07`, `0x2C`, `0x30`, `0x3F`, `0x40`, `0x08`, `0x0B`, `0x11`, `0x1E`.
- Types whose decoding lands in later work: `0x39`, `0x42`, `0x27`.
- Channel jobs: `ch0049_0c` and `ch0049_06` (readiness) are raw only. `ch0049_08` (strap readiness) and `ch0022_0c` (PAI channel) are parsed.

`probe_raw.bin` is a UTF-8 JSON array in receipt order. Entries carry `kind`, an RFC3339 `receivedAt`, lowercase `hex` bytes and an optional integer `endpoint`. Empty replies and unknown kinds keep their positions. A malformed entry rejects only the probe part, not the other recordings. The original array remains in `raw_blobs`; no probe reading changes measured coverage.

Probe entries of kind `battery` decode the strap battery reply (`04`, request) or push (`05`) into `battery_readings`, and kind `battery_version` entries (`02`) into `battery_module_info`. A `battery` entry is `flags`, `level`, then the optional fields in flag bit order: charge state (bit 0), last-full-charge time (bit 1), last-charge time (bit 2), last-charge level (bit 3), battery life in u32 minutes (bit 4) and charge time in u16 minutes (bit 5). A time is 8 bytes: year u16, month, day, hour, minute, second and tz in quarter-hours, read as local wall clock. Epoch 0 means unset and stores null. `battery_version` is `02 <version> [trickle] [solar]`, each flag byte absent or 1. An unrecognized marker or layout, unknown flags bits or trailing bytes leave the entry raw only. A recognized reply that is too short for its flags rejects the probe part with `battery_entry_malformed` and the entry index. A served level outside 0 to 100, or a present charge state outside 0 to 2, is stored and flagged, and the summary excludes it.

Probe entries of kind `live_activity` decode the strap reply (`04 <status> <record>`) or push (`07 <record>`) into `live_activity_snapshots`. The record is `flags u8`, `steps u32`, then the optional fields in flag bit order: running (bit 0), walking (bit 1), distance in metres (bits 2 and 3) then calories in kcal (bits 2 and 3), and gait bytes (bit 4). Totals count from local midnight, so a row is a snapshot of the day, not per-minute history. Distance and calories are read only when both bits are set. With exactly one set, the known prefix is kept, both values and gait are null, and the entry gets the `live_activity_partial_pair` warning. Gait bytes are kept raw and never decoded by inference. The `calories_kcal` column does not claim whether the strap reports total or active calories. Empty and unrecognized markers stay raw-only; a recognized marker shorter than its known fields rejects the probe type with `live_activity_malformed`. Snapshots are read through the backend only and never feed `step_samples` or `daily_metrics`; the served daily steps still come from `0x01`.

Kind `auth_info` entries (`10 00`, echoed command, status) decode into `strap_auth_info`: a status other than 1 keeps only status and raw. A status of 1 carries version, API level u16, allow-local-binding and supports-prepare-bind, then a tail. Kind `connection_size` entries (`02`, n u16) decode into `strap_connection_size`. The auth tail is read only from channel feature bit 0 in the same part's `feature_blob` entries (`02`/`03`, version, group mask, then each present group's length and bytes; bit 0 is group 1's first bit). With the bit set the tail is `count, ids[count], device-ready, [new-binding, unbind]`; clear it is `device-ready, [new-binding, unbind]`. If no feature entry establishes the bit, only the fixed fields decode and the tail stays raw with an `auth_info_tail_unparsed` warning. A truncated fixed part or a short known-layout tail rejects the probe part with `device_info_malformed`.

A well-formed key outside that list, such as a new firmware key `0x5A`, is also stored, reported `raw_only`, and its `dataThrough` is null. It is additionally named in the top-level `warnings` with `unknown_part <key>`, so an operator can see that no parser read it. A part name outside the grammar is rejected with 400 `unknown_part`.

## Anchors and timestamps

The phone sends inflated page bytes. Each `roundSegments` entry can carry START metadata (`status`, `size`, `headerTime`, `tzQuarterHours`, `expansionHex`, `compressed`, `wireSize`). Only `0x06` pages can carry `workoutTrackId`, the unsigned 32-bit start epoch from an unambiguous workout summary. Missing IDs are not inferred by position. Versioned oxygen pages are decoded separately.

Minute pages use `headerTime` (RFC3339) first, falling back to `roundStart` (offsetless IST). Without segments, the entry's `roundStart` applies at offset 0. The selected time must be a whole minute.

- The first offset is 0.
- Each later offset is larger than the one before it.
- Each offset is inside the payload and aligned to the record size of the type.
- A page's signed `tzQuarterHours` is metadata, not an adjustment to its timestamp.

A minute type without an anchor fails with `missing_anchor`, and the other types in the upload still parse. The parser has no fallback anchor.

A record timestamp is an absolute epoch inside the record, or a count of minutes after the anchor. Day keys use IST. A `0x48` record's sleep day is the IST date of its belong time (offset 4) plus 2 hours; its minute fields count from that day's IST midnight minus 24 hours, so raw minute 1440 is midnight. The last eligible `0x48` record in payload order wins its sleep day with its eligible main and naps; a record with no eligible session does not replace it. An interval longer than 20 hours or ending at or before its start is not served. A truncated known `0x48` record rejects the type without advancing its cursor, and the raw bytes stay in `raw_blobs`.

The `0x38` and `0x49` parsers read a signed quarter-hour timezone byte, and `0x0D` carries a u32 at offsets 5 to 8. Neither value is added to the record time or used to refuse a record. The `0x0D` value is stored as sent in `pai_records`.

PAI records have a version byte at offset 0 and a length of 69, 97, 97, 99 or 102 bytes for versions 1 to 5. A version the parser does not know keeps the records before it, reports `unknown_pai_version` at its offset and leaves the type partial; nothing after it is read. A truncated record of a known version rejects the part. A total outside 0 to 1000, a non-finite total or a time outside the window keeps the record flagged. `pai_scores` takes the latest eligible record of each IST day from both parts, and the `0x0D` copy wins a tie. The coverage of `0x0D` counts only score winners that the `0x0D` part supplied.

## Plausibility

The server stores its parse time as `sync_sessions.received_at`. Rebuild uses that original time to decide which readings can contribute to measurements:

- `0x01` stores all eight bytes per minute, including blank records (eight `0xff` bytes). The low mode nibble is stored separately; nibble 3 or 6, or raw mode `0x7e`, indicates off-wrist. Intensity and sleep-related bytes stay uninterpreted. Minutes before 2024-01-01T00:00:00Z, and records from the first blank strictly after the parse clock onward in payload order, are retained but ineligible. A blank creates no HR or step sample; a temporally flagged minute creates no eligible sample.
- Other decoded measurements must fall between 2024-01-01T00:00:00Z and the parse clock plus 120 seconds, inclusive.

The eight sample tables retain readings outside their time or value limits as `out_of_range`. These readings never contribute to charts, daily values or measured coverage. `flagged` counts retained ineligible readings separately from `dropped`, which counts discarded observations.

## Results

The response has `sessionId`, `complete`, `types` and `warnings`. Each entry in `types` has `status`, `rows`, `dropped`, `flagged`, `trailingBytes`, `warnings` and `dataThrough`. `status` is `accepted`, `partial` or `raw_only`.

A type that failed structurally answers `partial` with `rows` 0 and `dropped` 0, and `complete` is false. It carries one warning, `type_rejected key=<code> reason=<failure code> offset=<byte offset>`, for example `type_rejected key=0x49 reason=invalid_framing offset=9`. The top-level `warnings` list repeats each of these warnings, sorted. The offset is the start of the first record that failed. A session with a failed type still answers 200, and an identical retry returns the same result. A catalog that does not validate still fails the whole request with 422 `invalid_catalog`.

Every submitted key appears in `types`. Unknown well-formed keys also produce `unknown_part <key>` in the top-level warnings. Known raw-only keys do not.

`dataThrough` is the latest canonical row of that type that this session owns after the writes. It is null for `0x26`, for a `raw_only` key with no canonical row, and for a type whose rows this session does not own. It is never the parser's own `ProcessedThrough` value.

## Daily domain

A `daily_metrics` row exists only while a canonical row supports that IST day. A sample, a canonical sleep session, an activity or a PAI score supports a day. An unknown metric on a supported day stays null. The rollup deletes the row of a day that nothing supports, even if raw bytes or a losing candidate still mention that day. Corrections can therefore remove days as well as change values. The API never creates zero rows or `no_data` rows for gaps.

## No reparse route

The API has no reparse route and no in-place replay. The server keeps the raw bytes so that you can test a parser change offline. `cmd/rebuild` replays a disposable test database into a new, empty one. It refuses production resources and a target that is not empty. The production image does not include it, and it is not a recovery path.

## Checks for code changes

Parser tests use `internal/parse/testdata/`. The `real-dumpp-2026-06` set holds real band bytes with Zepp export rows to compare against. A missing fixture fails the test. Store and ingest tests need the disposable database from `internal/testutil`. `internal/integration` sends real signed HTTP requests through the production mux to that database.

Key files: `internal/api/ingest.go`, `internal/parse/catalog.go`, `internal/parse/parse_batch.go`, `internal/parse/catalog_validation.go`, `internal/ingest/ingest.go`, `internal/rebuild/rebuild.go`, `internal/rollup/run.go`, `internal/store/coverage.go`.
