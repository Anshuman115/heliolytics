# Metrics API

The route table is in `internal/api/routes.go`. The router matches the exact escaped path, then the method, before any authentication or body work. It never redirects and never cleans a path, so `GET /api/daily-metrics/` gets 404.

A successful response is a JSON object with named fields, except `GET /health`, the answer stream and writes that return 204. An error is JSON too: `{"error":{"code":"...","message":"..."}}`. Messages never echo submitted values or database errors. A parse error can name the band type, and a goal validation error names the control and its limits.

## Routes

| Method and path | Auth | Range cap | Response |
|---|---|---|---|
| `GET /health` | public | none | Text `ok`. It never reads the database |
| `GET /version` | public | none | `product` (`heliolytics`), `apiVersion`, `version`, `commit` and `builtAt`. The last three are null when the build did not set them |
| `POST /api/auth/login` | public | none | `token` and `serverId`. See [authentication](auth-and-security.md#sign-in) |
| `POST /api/auth/logout` | token | none | 204. Deletes the token that sent it |
| `GET /api/daily-metrics` | token | 366 days | `days`: one row for each stored IST day |
| `GET /api/sleep` | token | 366 days | `days`: `dayKey`, `main`, `naps`; each session has `id` |
| `GET /api/sleep/{id}` | token | none | One session's served times, stage minutes and efficiency |
| `PATCH /api/sleep/{id}` | `phone` only | none | 200 with the updated `sleep-id` session |
| `DELETE /api/sleep/{id}` | `phone` only | none | 204 with an empty body |
| `POST /api/sleep/{id}/restore` | `phone` only | none | 204 with an empty body |
| `GET /api/sleep/deleted` | token | none | `{count, items}` of soft deleted sessions |
| `GET /api/sleep/{date}/score` | token | none | One sleep day's score, band, factor ratings and thresholds |
| `GET /api/nights/{date}/vitals` | token | none | One sleep day's night heart rate, HRV and breathing series |
| `GET /api/activities` | token | 366 days | `activities`: strap workouts, auto activities, finished phone workouts and manual workouts |
| `POST /api/activities` | `phone` only | none | 200 with the new manual workout row |
| `PATCH /api/activities/{id}` | `phone` only | none | 204 with an empty body |
| `DELETE /api/activities/{id}` | `phone` only | none | 204 with an empty body |
| `POST /api/activities/{id}/restore` | `phone` only | none | 204 with an empty body |
| `POST /api/activities/{id}/keep` | `phone` only | none | 204 with an empty body |
| `GET /api/workout-suggestions` | token | none | `suggestions`: unkept auto activities from the last seven IST days, newest first |
| `POST /api/workout-suggestions/{id}/dismiss` | `phone` only | none | 204 with an empty body |
| `GET /api/activities/{id}` | token | none | One activity's detail: summary row plus zones, splits, load and comparison |
| `GET /api/activities/{id}/route` | token | none | A phone workout's GPS points, segments and per-km splits |
| `GET /api/activities/{id}/route.gpx` | token | none | The same track as a GPX 1.1 download |
| `GET /api/recovery-time` | token | none | One IST day's recovery time from the newest associated workout |
| `GET /api/week-summary` | token | none | Seven days from a Monday, Sunday or Saturday `weekStart`, last week's totals and the busiest day |
| `GET /api/metrics/hr` | token | 31 days | `days`: compact heart rate blocks; single-day reads add `latest`, `minuteSummary`, `secondBySecond`, `spotReadings` |
| `GET /api/metrics/temperature` | token | 31 days | `days`: compact temperature blocks |
| `GET /api/metrics/series` | token | 31 days | `days`: compact blocks with a `metric` key (`hrv`, `stress`, `resp`, `spo2`, `sdnn`) |
| `GET /api/metrics/coverage` | token | no parameters | `hasData`, `lastIngestAt`, `dataThrough`, `types`, `cursors` |
| `GET /api/profile` | token | none | Profile, preferences, extras and sleep need |
| `GET /api/hr-zones` | token | none | `maxHrBpm`, `source`, `zoneStartsPct`, `profileRevision`, `modelVersion` |
| `PUT /api/hr-zones` | `phone` only | none | 200 with the `GET /api/hr-zones` body |
| `GET /api/battery-history` | token | 366 days | `points`, `drainPerDayPct`, `charges14`, `lastFullChargeAt` |
| `PUT /api/profile` | `phone` only | none | 204 with an empty body |
| `GET /api/goals` | token | none | Saved targets, `limits` and `suggested` |
| `PUT /api/goals` | `phone` only | none | 204 with an empty body |
| `GET /api/steps` | token | none | One IST day of hourly steps, goal progress and thirty daily totals |
| `GET /api/distance` | token | none | One IST day of strap and phone route distance and thirty daily totals |
| `GET /api/floors` | token | none | One IST day of hourly floors, goal progress and thirty daily totals |
| `GET /api/on-your-feet` | token | none | One IST day of walking, standing, running and sitting minutes |
| `GET /api/your-normal` | token | none | Overnight signals against their usual band over the last 30 nights |
| `GET /api/bests` | token | none | Personal bests over all stored history |
| `GET /api/breathing` | token | none | One IST night's breathing disturbances, personal band and seven-night series |
| `GET /api/check-ins` | token | none | One IST day's check-in answer |
| `PUT /api/check-ins/{date}` | `phone` only | none | 204 with an empty body |
| `GET /api/journal` | token | 366 days | `days` with tags and text, and `ownTags`. See [journal](journal.md) |
| `PUT /api/journal/{date}` | `phone` only | none | 200 with the stored day |
| `GET /api/journal/effects` | token | none | What usually follows each journal tag |
| `GET /api/briefs` | app only, reads too | none | The morning note and weekly review of one IST day. See [briefs](briefs.md) |
| `PUT /api/workouts/{clientId}` | `phone` only | none | 200 with the stored `workout-session` |
| `GET /api/notes` | token | none | One IST day's note lines by slot |
| `GET /api/sleep-plan` | token | none | The sleep plan computed from goals, profile and stored wake times |
| `PUT /api/sleep-plan` | `phone` only | none | 200 with the stored `sleep-plan` |
| `GET /api/morning-summary` | token | none | One night ending on `date` against its plan |
| `GET /api/wear-segments` | token | 31 days | One IST day, or `days` oldest first, of wear segments |
| `GET /api/regularity` | token | none | Sleep regularity index, seven nights, usual times and thirty-night strip |
| `GET /api/vo2max` | token | none | VO2 max from the strap or the profile, its bands, sources and thirty days |
| `GET /api/habit-age` | token | none | The weekly Habit Age, what moves it, and what is still missing |
| `GET /api/metrics/{metricId}/trend` | token | none | Weekly averages and readiness week counts over the last 12 months |
| `GET /api/compare` | token | none | Two metrics over a period, with per-day state, shared-day count and moved-together count |
| `GET`, `PUT`, `PATCH`, `DELETE /api/ai/settings` | app only, reads too | none | The AI model in use. See [AI settings](ai.md#settings) |
| `POST /api/ai/test` | app only | none | `checks` of the saved model |
| `POST /api/ai/models` | app only | none | `models` of a service |
| `GET /api/ai/chats` | app only, reads too | last 100 | `chats`, newest first. See [chats](ai.md#chats) |
| `POST /api/ai/chats` | app only | none | 202. Asks the first question of a new chat |
| `DELETE /api/ai/chats` | app only | none | 204. Deletes every chat |
| `GET /api/ai/chats/{id}` | app only, reads too | none | One chat with its messages |
| `DELETE /api/ai/chats/{id}` | app only | none | 204 with an empty body |
| `POST /api/ai/chats/{id}/messages` | app only | none | 202. Asks the next question |
| `POST /api/ai/messages/{id}/stop` | app only | none | 204 with an empty body |
| `POST /api/ai/messages/{id}/retry` | app only | none | 202. Answers the last question again |
| `GET /api/ai/messages/{id}/stream` | app only, reads too | none | Server-sent events of one answer. See [the stream](ai.md#the-stream) |
| `POST /api/ai/chatgpt/start`, `POST /api/ai/chatgpt/finish`, `DELETE /api/ai/chatgpt` | app only | none | The ChatGPT sign-in. See [Sign in with ChatGPT](chatgpt-sign-in.md) |
| `POST /api/ingest` | `phone` only | none | The per-type ingest result |
| `POST /mcp` | `mcp` only | per tool | Tools for an AI client over MCP. See [MCP](#mcp) |

An unknown path gets 404 `not_found`. A known path with another method, including `HEAD`, gets 405 `method_not_allowed`. The `Allow` header lists the accepted methods.

No other route exists. The API does not serve separate routes for workout lists, HRV points, resting heart rate points, recovery, strain or reparse. Clients read these values from the daily, sleep, activity or series routes.

## Date ranges

`from` and `to` must appear together, once each, as `YYYY-MM-DD`. Any other form gets 400 `invalid_date`. A `from` after `to` gets 400 `invalid_range`. A range longer than the route cap gets 400 `range_too_large`. Both ends are inclusive. Without both parameters, the range is the last 30 IST days, ending today.

## Day rows

Every key is present. A metric that the store does not hold is null, never zero. `spo2Samples`, `napCount`, `workoutCount` and `autoActivityCount` are counts and are always numbers.

`dayCaloriesKcal` is the rounded whole-day energy estimate for the IST day, null when the profile lacks weight, height or birth date or the day has no eligible energy minute. It is stored separately from `workoutCalories`; no other calorie key is served.

`readiness` is the strap's score for the row's day, null without one. `readinessStatus` is `scored` with a strap score and `no_data` without. `readinessBand` is `good` at 75 or more, `fair` at 60 to 74, `low` below 60, and null without a score. Clients do not compute the band. `readinessComponents` is always `{status,baselineNights,components,flags}`: `status` repeats `readinessStatus`, and `components` is empty when the day has no stored readings. See [readiness](readiness-score.md).

`verdict` is `Push` at 88 or more, `Train` from 75 to 87, `Easy` from 60 to 74 and `Rest` below 60, null without a score. `recoveryBaseline` is `{average,nightsScored}` over the scored readiness days in the 30 IST days before the row's day; `average` is rounded half up and null when `nightsScored` is 0. `sleepDebtMin` is `max(0, target - asleep minutes of all the day's night sessions and naps)`, where `target` is the saved `sleep_min` goal, else the profile sleep need; it is null when the target or sleep is missing.

Each `readinessComponents.components` entry has `name`, `value`, `x`, `center`, `sd`, `n`, `nights` and `z`, and adds `series7` (the contributor's `value` for the seven IST days ending on the row's day, oldest first, null where missing), `delta` (`value - center` in the units of `value`, null if either is null; `hrv` has its `center` in ln(ms), so its delta is `value - exp(center)` in ms) and `effect`. `effect` orients `z` toward benefit: `hrv` and `hrv_balance` higher helps; `sleeping_hr` and `resp_rate` higher holds back; `skin_temp` is two-sided (`-abs(z)`). Oriented z `>= 0.5` is `helping`, `> -0.5` and `< 0.5` is `normal`, `> -1` and `<= -0.5` is `holdingBackALittle`, and `<= -1` is `holdingBack`; a null `z` or an unmapped contributor is null.

Only IST days with stored measurements or a strap score appear. A day with only a strap score has null readings. A calendar gap has no row. Clients draw a gap as a gap, never as a zero or a `no_data` day. The sleep, activity and series routes follow the same rule.

`GET /api/activities` serves `sportName` for a `workout` row from its stored `sportType` id, not from the stored label, so a corrected name list changes served rows without a replay. Id 0 is `Workout`, an id outside the list is `Activity <id>`, and 223 is `Activity`. An `auto` row keeps its stored label. The stored `sport_name` column is still filled at ingest.

A compact block has `dayKey`, `startTime`, `offsets` in seconds and `values`. A client adds each offset to `startTime` to get the time of the matching value. The `sdnn` blocks hold eligible SDNN samples in milliseconds.

`hrvSdnn` carries the SDNN summary for each row. It is null when the day has no eligible SDNN value in its 30-day window. Otherwise it has `todayMs` (the last eligible sample on that day, null when the day has none), `avg7Ms`, `min7Ms`, `max7Ms`, `days7` over daily means in the seven IST days ending on the row's day, and the same 30-day fields over the thirty IST days ending on that day. Days with no SDNN value are skipped, never zero. `usualLow7Ms` and `usualHigh7Ms` are the 25th and 75th daily-value percentiles when at least 5 of the 7 days have a value; `usualLow30Ms` and `usualHigh30Ms` use the same 14-day minimum as the other normal bands. SDNN never changes `hrvRmssd` or readiness.

`strapReadiness` is the strap's own score for the row's day, from `ch0049_08`: `{dayKey,score,sleepHrvMs,sleepRhrBpm,components:{hrv,skinTemp,restingHr,breathing},holdingBack}`. It is null when the strap sent no eligible score; a sub-score the strap left unset is null. `sleepHrvMs` is also null when the strap measured no HRV that night. `holdingBack` lists the parts below 60, in the order of `components`, and is empty when there are none.

## Heart rate

`GET /api/metrics/hr` keeps `days` unchanged: the compact `0x01` packets, with `offsets` identifying each real sample rather than a fixed one-second grid. A range over more than one IST day returns only `days`. A single IST day (`from` equal to `to`) also returns:

- `latest`: `{sampledAt,bpm,source}` from the newest eligible continuous reading (`0x57`, `0x4C` or `0x55`), or the newest minute reading when no continuous source recorded the day. Null with neither.
- `minuteSummary`: `{avgBpm,minBpm,maxBpm,pointCount}` over the one-per-minute values (one source per minute, `0x57` then `0x4C` then `0x55` then `0x01`). Null without minute data. `avgBpm` is rounded.
- `spotReadings`: `{kind,sampledAt,value,source,unit}` for each unflagged manual reading: `heartRate` from `0x02` in `bpm`, `stress` from `0x12` as `score`. Always an array, empty when none. Spots never enter the continuous series and never change the `0x13` daily average; zero stress is a valid spot.
- `secondBySecond`: only with paired `detailFrom`/`detailTo`. `{from,to,minBpm,maxBpm,points}`, each point `{sampledAt,bpm,source}`.

`detailFrom` and `detailTo` are RFC3339 timestamps forming the half-open window `[detailFrom, detailTo)`. They must appear together, inside one requested IST day, and span at most 600 seconds; the exclusive next midnight is a valid end. Unpaired or unparseable values get 400 `invalid_date`. Reversed bounds, a multi-day range or a window outside the day get 400 `invalid_range`. A window over 600 seconds gets 400 `range_too_large`. Detail keeps one reading per exact second, preferring `0x57` then `0x4C` then `0x55`; an ineligible source never hides a valid lower-priority one. Gaps stay gaps. An empty window returns `points: []` with null `minBpm` and `maxBpm`. `0x02` is served only as a spot, and `0x46` is never served here.

## Sleep

`GET /api/sleep` returns one entry per stored IST sleep day, with `main` (or null) and `naps` (an array, empty when none). Every served main and nap carries an `id`: an opaque URL-safe string derived from the sleep day, the kind (`m` main, `n` nap) and the original start instant, for example `s20260621m1782066600`. The same session gets the same id after re-upload and rebuild. A nap's `score` is null. A nap can have no stages: `stages` is `[]`, `stagesTruncated` is true, `totalMins` is the strap's own minutes, and `deepMins`, `remMins`, `lightMins` and `wakeMins` are 0 because they were not measured.

A sleep day is the IST date of the record's belong time (offset 4) plus 2 hours. Minute fields count from the IST midnight of that day minus 24 hours, so raw minute 1440 is that day's midnight and 1500 is 01:00 IST. An interval longer than 20 hours or ending at or before its start is not served. One eligible night record wins each sleep day as a group: the last eligible record in one upload, then the greatest `(observed_at, session_id)` across uploads. A winning group without naps removes the earlier naps, a valid nap-only group can win, and a record with no eligible session never replaces an earlier group.

The served session is the strap row with its edit applied. `GET /api/sleep/{id}` returns `id`, `dayKey`, `nap`, `start`, `end`, `originalStart`, `originalEnd`, `edited`, `score`, `efficiencyPct` and `stageMin {deep,rem,light,wake}`. `start` and `end` are the served bounds and the original fields are the strap bounds. The id always derives from the strap row, never from edited bounds. A trimmed session clips its stages to the new bounds, recomputes stage minutes, `total = deep + rem + light` and efficiency, and has a null `score`; a session with no stages keeps its strap minute totals and only changes bounds, except that a nap with no stages never reports more minutes than its new window. `efficiencyPct` is `round(100 * total / (total + wake))` and null when time in bed is zero or for a nap with no stages.

`PATCH /api/sleep/{id}` accepts a strict JSON object with only `start` and `end` as RFC 3339 UTC instants. Missing, extra or malformed fields get 400 `invalid_body`. `start` must be before `end`, and both must lie inside the original bounds; otherwise 422 `invalid_range` and nothing changes. Setting the original bounds clears the edit. A deleted session answers 404 `not_found`.

`DELETE /api/sleep/{id}` soft deletes a session and `POST /api/sleep/{id}/restore` clears the delete within seven days. Both are idempotent 204 writes: a repeated delete keeps `deletedAt`, and restoring a session that is not deleted changes nothing. Restoring once `deletedAt + 7 days` has passed gets 409 `restore_expired`. Unknown or deleted ids answer 404 `not_found` on PATCH, and unknown ids answer 404 on DELETE and restore. Deleting removes the session from `GET /api/sleep` and from daily totals; restoring puts it back. Every write reruns the rollup for the session's sleep day in the same transaction.

`GET /api/sleep/deleted` returns `count` and `items` for soft deleted sessions whose `deletedAt + 7 days` is still after now, ordered by `dayKey` descending then served `start` descending. Each item has `id`, `dayKey`, `start`, `end`, `nap`, `score`, `deletedAt` and `restoreUntil`. `start` and `end` are the served bounds, and `score` is null for naps or when absent.

## Activities

`GET /api/activities` returns `activities`, oldest first by `startedAt`, then `kind` (`auto` before `workout`) and `id`. Every row has `id`: a phone workout uses its server id (`act_` plus 16 lowercase hex characters), a manual workout uses its server id (`man_` plus 16 lowercase hex characters), and a strap or auto row derives it from `kind` and `started_at`, for example `w1782066600` for a workout or `u1782066600` for an auto activity. The id is stable across rebuilds and is never derived from trimmed bounds.

### One workout, two copies

The app can record a workout on the phone and on the strap at once. A strap `workout` and a finished phone workout are one when their original starts, before any trim, are at most 2 seconds apart. Nothing else joins them. A strap copy joins at most one phone workout and a phone workout takes at most one strap copy: the nearest start first, ties to the earlier one. Auto activities are never joined, and the join is made on every read, so upload order does not matter.

The pair is served once, with the phone id, sport, times, route, pauses and distance. The strap copy fills `trainingEffect`, `recoveryHours`, and the steps, average, maximum and minimum heart rate the phone lacks. A phone workout without heart-rate samples takes the strap's workout samples for zones, training load and estimated calories. The strap's calories, when it has them, are the pair's `calories` in the list and the detail (`caloriesEstimated` false) and count in the day's `workoutCalories` and energy; a trim keeps them whole, as for a strap workout.

The phone workout's edits cover the pair: a delete hides both copies, also when the strap copy syncs later, a restore brings the one entry back, and a trim also bounds the strap figures. Edits stored on the strap id before the join are ignored. The strap id of a pair is not served: detail and every write on it answer 404 `not_found`. While the phone workout is unfinished, the strap copy is listed on its own; it joins when the phone workout finishes.

The strap sends a step total only for some sports, such as walks and runs. For any other strap workout, the list and the detail serve `steps` as the sum of the stored step minutes inside its served bounds, or null when no minute is stored there.

A finished phone workout appears once as kind `workout` with `sportId` from the phone and `distanceM` when set. Unfinished phone workouts are not listed. A manual workout appears the same way: kind `workout`, `sportType` 0, empty `sportName`, `sportId` set, null calories and no `steps` or `distanceM`. Its `avgHr`, `maxHr` and `minHr` come from the strap's `0x01` minute readings inside the served bounds, and `hasDetail` is true when there is one; without a reading they are null and false. They are read on every request, so readings that sync later fill them in. Other activity rows keep `sportType`, `sportName`, `hasDetail` and the stored metrics; phone rows carry `steps` from the snapshot, `avgHr` (rounded mean), `maxHr` and `minHr` from the HR samples inside the served bounds (null without HR), `hasDetail` true when any sample lies inside those bounds, `sportType` 0, empty `sportName` (the app titles phone rows from `sportId`) and null calories unless a strap copy has them. Every row has `auto`, true for kind `auto` and false otherwise, plus `trainingLoad` (the workout's rounded TRIMP from HR samples inside its served bounds, null without HR or profile inputs) and `loadVsUsual` (`trainingLoad / loadUsual`, rounded to two decimals, null when either is null or `loadUsual` is 0). Load inputs for the whole list are batched, not fetched per row.

The optional query parameters `sport` and `sportType` filter the list. `sport` is an app sport id and matches phone or manual rows by `sportId`; `sportType` is an integer and matches strap rows by `sportType`; a row with `sportType` 0 whose detected label is `Walk` or `Run` (auto rows, kept or not) matches as strap sport 3 or 1. With both, a row matching either is listed. A repeated or empty `sport`, or a `sportType` that is not an integer or repeats, gets 400 `invalid_parameter` and lists nothing. The server keeps no copy of the app sport catalog.

`POST /api/activities` accepts one strict JSON object with `dayKey`, `start`, `end` and `sportId`. `start` and `end` are RFC 3339 instants with `start` before `end`, `end` not in the future, and `dayKey` equal to the IST day of `start`. Any other value gets 400 `invalid_body` with a message and stores nothing. Success returns 200 with the new manual workout row.

The activity overlay is user-owned and keyed by the served activity id; strap and phone source rows never change and rebuild copies the overlay. `PATCH /api/activities/{id}` accepts a strict JSON object with only `start` and `end` as RFC 3339 instants. Missing, extra or malformed fields get 400 `invalid_body`. `start` must be before `end` and both must lie inside the original bounds; otherwise 400 `invalid_range` and nothing changes. Replies carry whole seconds, so a bound equal to the original's whole second counts as that original. Writing the original bounds clears the trim. `DELETE /api/activities/{id}` soft deletes an activity and `POST /api/activities/{id}/restore` clears the delete; both are idempotent 204 writes. `POST /api/activities/{id}/keep` marks an `auto` activity as kept so it is served as kind `workout`; it is idempotent 204, and a non-auto row gets 409 `activity_not_auto`. PATCH and keep on a deleted activity answer 404. Unknown ids answer 404 on every write.

Every overlay write except dismiss reruns the rollup for every IST day touched by the activity's old and new bounds in the same transaction. A trimmed row serves its trimmed `startedAt`, `endedAt` and `durationSec`; a phone workout's `durationSec` leaves out the pauses inside its served bounds, in the list, the detail and the comparison pace; a strap workout's `endedAt` includes its pauses and its `durationSec` is the strap's active time, capped at the served span; a deleted row is omitted; a kept auto row serves kind `workout`. Phone workouts and manual workouts are served on their own IST day, so a trimmed row moves to the IST day of its trimmed start. List, detail, recovery, distance, energy and rollup readers share the same overlay path: deleted rows, and deleted phone workouts from distance and load comparisons, are omitted; sample windows for zones, splits, loads, recovery spans and phone distance routes are clipped to served bounds, so trimmed-out samples and metres are dropped and trimmed coverage never suppresses a strap minute.

`GET /api/activities/{id}` accepts exactly the ids `/api/activities` serves: the phone server id, a manual `man_` id, or a `w`/`u` strap or auto id. Any other id, a deleted id and any missing row gets 404 `not_found`. Summary fields match the list row, plus `sportId` (the phone or manual sport id, null for strap and auto rows) and `originalStart`/`originalEnd` (the recorded bounds before any trim, equal to `startedAt`/`endedAt` when untrimmed; PATCH must stay inside them); `source` is `recorded` for a workout and `auto` for an auto activity, and `caloriesEstimated` is true for a phone workout without strap calories and false otherwise. Such a phone workout's detail `calories` is estimated from its HR samples inside the served bounds, pauses excluded, with the Keytel formula the app uses while recording; it is null without HR samples or without a profile weight, birth date and sex. The list row keeps `calories` null for such a phone workout, and the day's `workoutCalories` does not include it. A kept auto row serves detail as kind `workout` with source `recorded`; a manual row serves its summary fields with `zones` `[]`, null HR/load/effect/recovery/split/set/round fields, and `compareToLast`/`weekSessions` matched by `sportId`.

`zones` are ordinals 0 to 5 ascending, all six present when there is at least one heart-rate sample and `[]` when none. Bounds are `round(maxHrBpm * pct / 100)` for the five zone start percentages from the max-HR resolver; a sample is in the highest zone whose bound it reaches, and zone 0 is below the first bound. Each sample counts seconds to the next sample clamped to 0 to 5, and the last sample counts 1 s. Strap workouts use linked valid `0x06` samples; phone workouts use `samples.hr`. Manual workouts use the `0x01` minute readings, clamped to 0 to 60 seconds instead of 5. Samples outside the served `[startedAt, endedAt]` bounds never count.

`trainingLoad` applies the daily TRIMP formula, without the daily minimum of 720 minutes, to the workout's served-window HR samples with the day's resting-HR baseline (null without HR, or missing profile inputs). `loadUsual` is the rounded mean of `trainingLoad` over served, undeleted workouts started in the 30 days before this one with served-window samples and a load, null if none. `trainingEffect` is the strap record's `aerobic_te` when within 0 to 5, else null. `recoveryHours` and `hrDropBpm` are described under recovery time; `recoveryHours` is null for auto rows and for phone rows without a strap copy.

`compareToLast` is the latest served, undeleted earlier workout of the same sport using served bounds: `id`, `dayKey`, `distanceM`, `paceDeltaSec` (this pace minus that pace in s/km, null when either lacks distance) and `avgHrDelta` (null when either lacks average HR).

`splits` exists only for phone workouts with distance samples: for each whole kilometre reached, `sec` is active time from the previous mark to the first distance sample at or past the mark, and `zone` is the zone of the mean HR of distance-bearing samples inside the split, null without HR.

### Route and GPX

`GET /api/activities/{id}/route` and `GET /api/activities/{id}/route.gpx` serve a finished phone workout that has at least one sample with a position inside its served (trimmed) bounds. Every other id, including strap, auto and manual activities, deleted and unknown ids, gets 404 `not_found`. Samples outside the served bounds or without a position are left out.

The JSON reply is `{points, splits, gpxUrl}`. `points` are in time order, each `{ts, lat, lng, hr, zone, accM, segment}`; `ts` is RFC 3339 with the stored precision, `hr`, `zone` and `accM` are null when unknown, and `zone` uses the same max heart rate and zone starts as the detail. When the phone recorded no heart rate inside the bounds, each point takes the strap workout's nearest sample at most 5 seconds away. `gpxUrl` is the path of the GPX route.

`segment` starts at 0 and rises by one before a point when a pause overlaps the time since the previous point, when the previous point is more than 30 seconds older and more than 50 metres away, or when the position moved more than 3 metres while `distanceM` did not grow. Standing still does not start a segment.

`splits` are `{km, sec, hr}`, one for each whole km of distance covered inside segments; the distance and time between two segments count for neither. The instant a km is crossed is interpolated between two points, `sec` is rounded to whole seconds, and `hr` is the rounded mean of the point heart rates in that km, null without any. It is `[]` when the points carry no distance or cover less than 1 km. These splits are computed separately from the detail's `splits`.

The GPX reply is `application/gpx+xml` with `creator="Heliolytics"`, one track, one `trkseg` per segment, and on each `trkpt` its `time` and, when known, the heart rate as a Garmin TrackPointExtension v1 `gpxtpx:hr`. It is sent as an attachment named after the workout's IST day.

## Workout suggestions

`GET /api/workout-suggestions` returns `suggestions`, newest first by `start` then `id`: each unkept, undeleted, undismissed `auto` activity started in the seven IST days ending today (today included). Each entry is `{id, start, end, sportId}` where `id` is the activity id, `start` and `end` use the served bounds and `sportId` is null. Older activities, auto activities that are kept, deleted or dismissed, and non-auto activities are excluded.

`POST /api/workout-suggestions/{id}/dismiss` records the dismissal in the activity overlay and returns 204. It is idempotent and keeps the first dismissal time; an unknown activity id gets 404, and a web key gets 403.

## Workouts

`PUT /api/workouts/{clientId}` stores the phone's live workout snapshot. The body is a strict JSON object: `clientId` (must equal the path value), `sportId`, `sportFamily`, `state` (`recording`, `paused` or `finished`), `startedAt`, optional `endedAt`, `distanceM`, `paceSecPerKm`, `elapsedSec`, `steps`, and arrays `pauses` and `samples`. Each `samples` entry has `ts` and either GPS `lat`/`lng` (with optional `accM`, `hr`, `distanceM`) or a heart-rate `hr` reading. Missing or malformed fields, a mismatched `clientId`, or a finished state without `endedAt > startedAt` get 400 `invalid_body` and change nothing.

The first successful write assigns one server `id` for the `clientId`; later writes for that `clientId` replace the whole snapshot and keep the same id. A byte-identical retry returns the stored snapshot without changing rows. After `state` is `finished`, any later non-finished snapshot changes nothing and returns the finished snapshot. The response has the server `id` and the stored session fields: GPS samples as `gps` and heart-rate-only samples as `hrSamples` (an empty array `[]` when none, never omitted). Coordinates are never logged or returned in errors.

Finishing a workout or replacing a finished one reruns the rollup for its IST days in the same transaction. During a finished phone workout, minutes with heart rate use `METhr = 1 + hrr * (35 / 3.5 - 1)` without the six-MET cap, the 20-step test or the five-minute run; minutes without heart rate use the normal awake minute rules. A minute also inside a strap workout uses the strap workout rule.

## Recovery time

`GET /api/recovery-time?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. Every key is present: `dayKey`, `hoursLeft`, `readyAt`, `workoutId`, `recovered` and `windowHours`.

A `workout_effects` row joins a served, undeleted canonical strap workout, or the strap copy of a phone workout (served under the phone id), when it fits that workout: the served start is at or before its `end_time`, and `end_time` is not before the first of the workout's linked valid `0x06` heart-rate samples and at most 122 seconds after the last one, both ends inclusive, with the samples clipped to the served start and to the strap record's end. The strap stamps samples from the start time the phone gave it and `end_time` with its own clock, one second after the summary end, so after a late start of up to 120 seconds `end_time` follows the samples by that delay. A trim that moves the end earlier clips the samples to it and allows 2 seconds instead of 122. An effect that fits several workouts goes to the one whose clipped sample span ends nearest to `end_time`, and to none when two are equally near. A trimmed workout's served start decides its IST day. Several effects on one workout give the latest `end_time`; otherwise the row is unassociated. Flagged rows are excluded. The route takes the most recent associated workout on `date` by workout start. Without one, every field but `dayKey` is null.

For that workout, `readyAt` is `end_time` plus `recovery_min`, `windowHours` is `recovery_min` divided by 60 rounded up, and `hoursLeft` is the remaining time until `readyAt` rounded up in whole hours at request time: 0 with `recovered` true at or after `readyAt`. For activity detail, `recoveryHours` is `windowHours`.

`hrDropBpm` in activity detail does not need a `workout_effects` row, because the strap keeps only its latest one. It is the heart rate 60 seconds before the workout's served end (the trimmed end after a trim) minus the heart rate 60 seconds after it: positive when it fell, negative when it rose. Each is the all-day high-resolution reading (`0x02`, `0x4C`, `0x55`, `0x57`) nearest to that instant within 2 seconds, ties earlier, preferring `0x57`, then `0x4C`, then `0x55`, then `0x02` at one instant. Without an all-day reading before the end, the workout's own is used: the phone's for a phone workout, else the strap's linked sample. Linked samples are not used after a late strap start, because they run early: that is when an `end_time` follows the last one by more than 2 and at most 122 seconds, or when the phone's workout ends more than 2 seconds after its strap copy. When there is no all-day reading 60 seconds after the end, it comes from the workout's own `0x46` recovery block, and the reading before the end then comes from the workout's own samples too, so both use one clock. The block has no times. Its first byte is taken as 2 seconds after the workout's last linked sample: the block is the next second of the same recording, and linked samples are stamped 1 second behind the all-day readings. The block is not used after a late strap start, or when the last linked sample is more than 2 seconds from the strap record's end. Block bytes outside 30 to 220 are not readings. When the block does not cover the instant, as after a trim, the workout's own reading at that instant is used. It is null when either reading is missing, when the workout is shorter than 60 seconds, and for auto and manual rows.

## Breathing

`GET /api/breathing?date=YYYY-MM-DD` serves the requested IST night, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. Every key is present: `dayKey`, `events`, `perHour`, `band`, `nights7` and `reason`.

An unflagged `0x4A` night joins the requested sleep day when the IST date of `belong_time` plus two hours equals `date`. Exactly one unflagged night gives `events` from its event count, even when the main sleep is missing or trimmed. `perHour` is `events * 60 / asleep minutes`, rounded to one decimal, only with a served main sleep that is not trimmed and has at least 120 asleep minutes; asleep minutes are the served `totalMins`. More than one unflagged night gives null `events` and `perHour` with reason `multiple_nights`.

When `perHour` is null, `reason` is the first match: `no_night` (no unflagged night), `multiple_nights`, `no_main_sleep` (missing or deleted main sleep), `trimmed` (trimmed main sleep) or `short_sleep` (under 120 asleep minutes). It is null when `perHour` has a value. `nights7` lists the seven nights ending on `date`, oldest first, with `perHour` null where missing; the last entry is the requested night. `band` is the 25th and 75th percentile of the prior fourteen nights' `perHour` values (`date - 14` to `date - 1`, nights with a value only), rounded to one decimal, and null with fewer than seven values.

## Sleep score and night vitals

`GET /api/sleep/{date}/score` answers the main sleep of sleep day `date`, after edits. `dayKey` is `date`. `score` is the strap score of that session, null when trimmed or absent; `band` is `good` at 67 or more, `fair` at 34 to 66, `low` at 33 or less, null without a score. `factors` always holds `asleep` and `awakeAfterOnset`, each with `key`, `label`, `value`, `unit` (`min`), `rating` and `need` when one applies. `asleep` has the session's asleep minutes and the target from goals `sleepMin`, else the profile sleep need; its rating is `onTrack` at 90% or more, `holdingBackALittle` at 75% to 89% and `holdingBack` below 75%. `awakeAfterOnset` has the wake minutes after the first asleep stage (light, deep or REM); its rating is `helping` under 20 minutes, `onTrack` up to 30, `holdingBackALittle` up to 45 and `holdingBack` above 45. A factor without the input to rate has a null `rating`. `thresholds` carries the fixed bounds `onTrackPct` 90, `holdingBackPct` 75 and `awake {helpingMaxMin 20, onTrackMaxMin 30, holdingBackMaxMin 45}`. A bad date gets 400 `invalid_date`.

`GET /api/nights/{date}/vitals` answers the same main sleep. `sleepStart` and `sleepEnd` are the served session bounds in UTC. `hrMin`, `hrMinAt` and `hrAvgAsleep` come from minute heart rate from source `0x01` inside asleep stages only, with the earliest minute on a tie. `hrv` is the mean RMSSD of the night's HRV samples. `hrSeries` and `breathSeries` are five-minute UTC bucket means inside asleep stages with no interpolation. A night with no asleep heart rate returns null heart-rate fields and both series as empty arrays. A deleted or absent sleep day returns `dayKey` with every other field null and both series empty. A bad date gets 400 `invalid_date`.

## Coverage

`types` has exactly the eleven measured codes: `0x01`, `0x05`, `0x06`, `0x0D`, `0x13`, `0x25`, `0x2E`, `0x38`, `0x46`, `0x48` and `0x49`. `0x4E` uses cursors only and never appears in `types`. Each value is the watermark of the stored canonical rows, or null when there are none. `0x26` is raw only and never appears. `types["0x06"]` stays null until a workout has linked detail samples. `lastIngestAt` is the time the server received the latest stored session. `dataThrough` is the latest watermark of all types. `cursors` is a separate object of confirmed transfer marks keyed by part key (for example `0x57`), each the RFC3339 next START the phone supplied for a complete transfer. It is `{}` until a mark exists and never depends on `types`. `0x05` and `0x06` share one mark, served under both keys with the same instant: both advance only while their catalog cursors name the same instant, and neither is stored when they disagree. Every other part key keeps its own mark and resume rule.

## Profile and HR zones

`GET /api/profile` returns all 15 keys (`name`, `birthDate`, `sex`, `heightCm`, `weightKg`, `units`, `timeFormat`, `weekStart`, `activityLevel`, `onBetaBlockers`, `pregnant`, `sleepNeedMin`, `sleepNeedSource`, `sleepNeedAgeRangeMin`, `sleepNeedAgeRangeMax`). Absent fields stay null. When `sleepNeedMin` is stored, `sleepNeedSource` is `profile`. Otherwise, when `birthDate` is set, `sleepNeedMin` uses the age guideline midpoint, `sleepNeedSource` is `age`, and `sleepNeedAgeRangeMin`/`Max` carry the guideline bounds. Without either input, all four sleep-need fields stay null.

`GET /api/hr-zones` returns `maxHrBpm` (integer bpm, never null), `source`, `zoneStartsPct` (the five zone lower bounds in percent, `[50, 60, 70, 80, 90]` until custom starts are stored), `profileRevision` and `modelVersion` (`maxhr-1`). `profileRevision` counts successful `PUT /api/profile` and `PUT /api/hr-zones` writes and is 0 before the first one.

`PUT /api/hr-zones` accepts a strict JSON object with `maxHrBpm` and `zoneStartsPct`. `maxHrBpm` is a whole integer from 120 to 230, or null to clear the manual profile maximum. `zoneStartsPct` is five strictly increasing whole percentages from 30 to 99, or null to clear custom starts back to the defaults. The write stores both on the profile, bumps `profileRevision` and returns 200 with the `GET /api/hr-zones` body. Malformed, missing or extra fields, a non-integer or out-of-range maximum, and starts that are missing, not five, not integers, not strictly increasing, start below 30 or end at 100 or above get 400 with a message and change nothing.

The base value is the first match of:

1. `manual`: the profile `maxHr` (120 to 230).
2. `age`: `208 - 0.7 * age` for a completed age from 10 to 100.
3. `strap`: `max_hr` of the latest eligible `pai_records` row, from 140 to 225.
4. `fallback`: 190.

Every base except `manual` can be raised by a learned value. The learned value comes from the `0x01` minute readings of the last 90 days. A minute counts only if another `0x01` reading within 60 seconds is within 10 bpm of it. Each IST day contributes its highest counted minute. The strap `daily_max_hr` of that day replaces it when it is higher and within 10 bpm of it. The learned value is the lower of the first two adjacent daily values, sorted highest first, that are within 3 bpm of each other. When it exceeds the base, the result is the learned value capped at base plus 15 and `source` is `learned`. The result never falls below the base. Arithmetic stays in floating point and rounds half up once at the end.

A `PUT /api/profile` that changes `birthDate`, `sex`, `heightCm`, `weightKg` or `maxHr` reruns the rollup for every stored day in the same transaction. Stored custom zone starts survive rebuild.

## Goals

`GET /api/goals` returns `steps`, `sleepMin`, `activeHours`, `workoutsPerWeek` and `activeKcal`, each null until saved. `limits` always gives `{min,max,step}` for each control:

| Control | Min | Max | Step |
|---|---:|---:|---:|
| `steps` | 1000 | 50000 | 500 |
| `sleepMin` | 300 | 720 | 15 |
| `activeHours` | 1 | 24 | 1 |
| `workoutsPerWeek` | 1 | 14 | 1 |
| `activeKcal` | 100 | 2000 | 50 |

`suggested` is separate from saved targets and uses the previous 30 completed IST days. Steps and sleep are averages over days with a recorded value for that metric, including recorded zeros. Workouts are the recorded workout count multiplied by 7/30, excluding auto activities. A result within its control's bounds rounds to the nearest step, with ties rounded up. Without a result within bounds the suggestion is null; active hours and active kcal are also null because their daily values are not stored. `suggested` itself is null if none are available. Reading suggestions never saves them as targets.

## Check-ins and notes

`GET /api/check-ins?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. An unanswered day returns `{"dayKey":"YYYY-MM-DD"}`. A saved answer returns `dayKey`, `score` from 1 to 5 and `answeredAt` in RFC 3339 UTC.

`PUT /api/check-ins/{date}` accepts `{"score":N}` where `N` is a JSON integer from 1 to 5. Any other score, wrong type, missing or extra key gets 400 `invalid_body`. A malformed or missing date gets 400 `invalid_date`. Success returns 204. The server sets `answeredAt` on the first save and when the score changes; repeating the same score keeps the stored `answeredAt`. A rejected write changes nothing.

`GET /api/notes?date=YYYY-MM-DD` serves one IST day, today when `date` is absent, and validates `date` like check-ins. It returns `dayKey` and `notes`, an object keyed by slot with the text line. The server works the lines out on each request from the values the other routes serve, and stores nothing. A slot whose values are missing has no key, a day without lines returns `notes` as `{}`, and a source that cannot be read only leaves its own lines out.

Slots:

| Slot | Line about |
|---|---|
| `today.today`, `today.related-rows`, `today.your-week.week-story-page` | The day, its HRV night and the running week |
| `day-details.body`, `.day`, `.stress`, `.t3-recovery`, `.t4-night` | Overnight signals out of range, load, stress, recovery and wakes |
| `health-metrics.breathing-disturbances`, `.distance`, `.night-vitals`, `.on-your-feet`, `.regularity`, `.steps`, `.time-to-recover.hours-left` | The matching screen |
| `sleep.morning-summary`, `.sleep-plan`, `.wake-buzz`, `.adjust-sleep.02-nap-trim`, `.what-shaped-the-score.00-time-asleep-staying-asleep-rated` | The night, its plan, a day's only nap and the sleep score factors |
| `trends.<row>.<period>` | A trend row such as `trends-hrv` for `day`, `w`, `m`, `6m` or `y` |
| `workouts.summary.<activityId>` | One activity of the day |

A week needs 4 recorded days and a month 20. The SpO2 lines for `w`, `m` and `6m` read the daily averages, and the `day` line the day's own readings. `6m` compares the last 90 days with the 90 before, and `y` the last 13 weeks with the first 13; each part needs 14 recorded days.

## Sleep plan and morning summary

`GET /api/sleep-plan` returns every key: `sleepNeedMin`, `targetMin`, `targetSource`, `wakeWeekday`, `wakeWeekend`, `daysMask`, `windDownLeadMin`, `bedtime`, `nightsWorn` and `nights`. Without a stored plan every field is null. `sleepNeedMin` is the profile sleep need (explicit or from the age guideline when the profile has a birth date). `targetMin` is the goals sleep target with `targetSource` `goal`, else the profile need with `need`; both are null when neither is known. `bedtime` is tonight's planned lights-out: the wake that applies to the night ending tomorrow IST (`wakeWeekend` when tomorrow is Saturday or Sunday) minus `targetMin` on the 24-hour clock, null when tomorrow is disabled in `daysMask` or `targetMin` is null. `nights` lists the finished nights of the last seven IST days, newest last, each `{dayKey,result}` with `result` `hit` within 15 minutes of the planned bedtime, `near` within 45 and `miss` otherwise. `nightsWorn` is `{n,of}`: main-sleep nights in the last 14 IST days over the 14 nights that settle the plan. `updatedAt` is the stored instant in RFC 3339 UTC.

`PUT /api/sleep-plan` accepts a strict JSON object with `wakeWeekday` and `wakeWeekend` as local `HH:MM` clock times, `daysMask` as seven Monday-first `0`/`1` flags, and an optional integer `windDownLeadMin` from 0 to 1440. An omitted lead keeps the stored one. Malformed JSON, missing, extra or wrong-type keys get 400 `invalid_body`. An invalid time, mask or lead gets 422 `invalid_sleep_plan` and changes nothing. Success returns 200 with the full `sleep-plan`.

`GET /api/morning-summary?date=YYYY-MM-DD` serves the night ending on `date`, today when `date` is absent; a repeated or malformed `date` gets 400 `invalid_date`. `plan` carries the applicable wake time and lights-out time for that date's day type and requirement bit, `sleepNeedMin` the profile need and `targetMin` the minutes the lights-out time counts back (the goals sleep target, else the need); a day the plan does not run has no bed or wake. A weekend date uses `wakeWeekend`. `actual` carries the served main sleep's IST wall-clock `bed` and `wake` and `asleepMin`, or null fields without one. `deltas.bedMin` and `deltas.wakeMin` are actual minus plan in minutes, using the shortest signed difference across midnight. `streak` counts consecutive hit nights ending on `date`. `alarm` is always null.

## Battery history

`GET /api/battery-history?from=YYYY-MM-DD&to=YYYY-MM-DD` reads the strap battery module history, not `sync_sessions.battery_pct`. The range is inclusive IST dates with the same 30-day default and 366-day cap as `/api/activities`. `points` is oldest first, ties broken by session ID then entry index, each with `at` (RFC3339 UTC), `level`, `chargeState`, `batteryLifeMin` and `chargeTimeMin`; absent optionals are null. Flagged readings are excluded.

`drainPerDayPct` is the total level fall over the total elapsed days across adjacent served pairs that have charge state 0 at both ends, non-increasing levels and positive elapsed time. It is null without such a pair. `charges14` counts transitions from 0 to 1 or 2 in the 14 IST dates ending on `to`, using the reading just before the first transition; a missing or flagged state cannot form one. `lastFullChargeAt` is the newest stored last-full-charge time among served points. With no served points the response is `{"points":[],"drainPerDayPct":null,"charges14":null,"lastFullChargeAt":null}`.

## Steps

`GET /api/steps?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. Every key is present:

- `dayKey` is the requested date.
- `hourly` is 24 integers, one per IST hour of the day, summed from eligible step minutes up to the request instant. An empty hour is 0. With no samples the array is `[]`.
- `goal` is the saved steps target, null until saved.
- `goalMetAt` is the instant of the earliest minute whose cumulative steps reach the goal, or null without a crossing. It is recomputed from the stored minutes, so a correction below the goal clears it.
- `usualByNow` is the median cumulative steps through the end of the current IST hour over the recorded days of the previous six weeks, excluding the requested day. For a requested day that has already ended it counts the whole day (through hour 23). It is null without a recorded day.
- `totals30` lists the recorded days of the thirty-day strip ending on the requested day, oldest first, as `{dayKey, steps, classification}`. A day with no eligible observation is omitted. `classification` is `met` at or above the goal, `close` from 80 per cent of it, `low` below, and absent without a saved goal.
- `asOfAt` is the latest eligible minute of the day, or null with no samples.

A zero-step minute is a recorded observation: it sets `asOfAt` and makes the day appear in `totals30`, but it adds nothing to goal progress. Late data moves `asOfAt` only when it is newer.

## Floors

`GET /api/floors?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. Every key is present: `dayKey`, `total`, `goal`, `goalMetAt`, `asOfAt`, `hourly` (`hour`, `floors`) and `totals30` (`dayKey`, `floors`, `classification`). `total`, `goalMetAt` and `asOfAt` can be null.

## On your feet

`GET /api/on-your-feet?date=YYYY-MM-DD` serves one IST day, today when `date` is absent.

- `totals` holds `walkMin`, `standMin`, `runMin`, `sitMin`, `onFeetMin`, `longestSitMin`, `longestSitStartedAt` and `longSit`. It can be null.
- `coverage` holds `recordedMin` and `offWristMin`.
- `offWrist` lists the spans with `startedAt` and `endedAt`.
- `hourly` holds `hour`, `runMin`, `walkMin`, `standMin` and `sitMin`.

## Distance

`GET /api/distance?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. Every key is present: `dayKey`, `totalM`, `hourly`, `routeIds` and `totals30`.

A served finished phone workout covers a minute when the minute overlaps its served `[startedAt, endedAt)`; a deleted workout covers none. A covered minute never counts its `0x58` distance; its strap contribution is zero even when the workout has no GPS samples. Every other served `0x58` minute contributes `distance_cm / 100` to `strapM`. Blank and flagged minutes are never served.

For each pair of consecutive samples of one served finished workout that both carry `distanceM`, a positive delta is spread over the interval between the samples, clipped to the served workout bounds, in proportion to each minute's elapsed overlap after removing paused stretches; metres outside the served bounds are dropped. A pause without `endedAt` runs to the workout end, and metres that fall inside a paused stretch are dropped. Each minute covered by the workout counts its route metres in `routeM`, never in both fields.

- `hourly` lists only the IST hours 0–23 with at least one served `0x58` minute or positive route metres, oldest first, as `{hour, routeM, strapM}`, each rounded to two decimals. An hour with no such source is omitted; `[]` without one.
- `totalM` is the unrounded sum of the day's route and strap metres, rounded to two decimals, and null when the day has no route metres and no served `0x58` minute. A recorded zero stays 0.
- `routeIds` lists the ids of finished phone workouts contributing route metres to the day, sorted; `[]` without one.
- `totals30` lists all thirty IST days ending on `date`, oldest first, as `{dayKey, m, classification}`. `m` is computed the same way and rounded to two decimals, null when the day has neither source. `classification` takes the non-null `m` values, computes the 25th and 75th percentile band with at least 14 values, and reads `short` below the low edge, `long` above the high edge and `usual` otherwise; it is null when the band is absent or `m` is null.

## Floors

`GET /api/floors?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. Every key is present:

- `dayKey` is the requested date.
- `total` is the sum of floors over the day's served `0x58` minutes, or null without one.
- `goal` is always 10.
- `goalMetAt` is the instant of the earliest minute whose cumulative floors reach 10, or null without a crossing. It is recomputed from the stored minutes, so a later backfill of an earlier minute can move it earlier.
- `asOfAt` is the latest served minute of the day, or null without one.
- `hourly` has 24 entries `{hour, floors}` when the day has a served minute, and `[]` without one.
- `totals30` lists the recorded days of the thirty-day strip ending on the requested day, oldest first, as `{dayKey, floors, classification}`. A day with no served minute is omitted. `classification` uses the shared goal bands: `met` at 10 or more, `close` from 80% of the goal (8 or 9 for floors), and `low` below that.

Blank minutes (version `0xff`) are stored but never served. A non-blank minute wins over a blank one for the same instant, and otherwise the newer observation wins.

## On your feet

`GET /api/on-your-feet?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. Every key is present: `dayKey`, `totals`, `coverage`, `offWrist` and `hourly`.

Served `0x58` minutes of the day set one posture class each. A minute that the `0x01` activity minutes mark off-wrist is dropped first and never counts as a class. On each remaining minute, the first field equal to 1 in the order run, walk, stand, sit sets the class. A minute with none equal to 1 is unclassified and contributes to no class.

- `hourly` lists only the IST hours 0–23 with at least one served `0x58` minute that is not marked off-wrist, oldest first, as `{hour, runMin, walkMin, standMin, sitMin}`. An unclassified minute contributes zero class counts; an hour without such a minute is omitted.
- `totals` is null when the day has no classified minute. Otherwise it carries `runMin`, `walkMin`, `standMin`, `sitMin`, `onFeetMin` (run plus walk plus stand), `longestSitMin` and `longestSitStartedAt` (the first minute of the longest uninterrupted sitting run, earliest on ties, null without a sitting minute). A missing, unclassified or off-wrist minute ends a sitting run. `longSit` is true at 60 or more consecutive sitting minutes.
- `coverage` carries `recordedMin`, the count of classified minutes, and `offWristMin`, the count of off-wrist minutes; both are 0 on an empty day.
- `offWrist` lists the merged stretches of adjacent off-wrist minutes as `{startedAt, endedAt}` in RFC 3339 UTC with exclusive ends, oldest first. It is `[]` without an off-wrist minute.

Blank and flagged minutes are never served, and the newer observation wins for the same instant.

## Your normal

`GET /api/your-normal?date=YYYY-MM-DD` serves the requested IST day, today when `date` is absent, and compares four overnight signals with the user's own recent band. A repeated or malformed `date` gets 400 `invalid_date`. `dayKey`, `baseline {nights, of}` and `signals` are always present. `of` is the 14 eligible nights a band needs, and `nights` is the number of nights with a main sleep in the 30-night reference window before `date`.

The reference window is the 30 nights before `date`; the target night never enters it, and later nights do not change it. `low` and `high` are the 25th and 75th percentiles with linear interpolation at p × (n − 1), present only with at least 14 eligible nights. `previousLow` and `previousHigh` use the 30 nights before that window. `nightsCounted` is the nights in the reference window with a value, and `partialNights` is the nights with a main sleep but no value for that signal. A signal absent from today, the reference window and the previous window is omitted.

The four signals, in order, are `hrv` (`HRV`, `hrv_rmssd_ms`), `rhr` (`Resting HR`, `resting_hr`), `breath` (`Breath`, `resp_rate`) and `temp` (`Skin temperature`, `skin_temp_dev_c`). With no stored data, `baseline.nights` is 0 and `signals` is `[]`.

## Personal bests

`GET /api/bests` takes no parameters and computes the bests from the current history on each read. It answers `{"bests": [{kind, value, unit, dayKey, activityId}]}` in this order, leaving out a best that does not exist, so no history gives `[]`: `longestRun` (`m`), `fastest1k`, `fastest5k`, `fastest10k` (`s`) and `mostSteps` (`steps`). Every key is present in an item. `dayKey` is the IST day of the served start, and `activityId` is the served id, null for `mostSteps`. The earlier one wins a tie.

Workouts come from the served list, so deletes, trims and joined strap copies apply. Runs are finished phone workouts with sport `run` or `trail_run`; treadmill distance is a step estimate and is left out.

- `longestRun` is the run's recorded distance, over 0.
- `fastestNk` is the least active time, in whole seconds, over any stretch of at least N km inside one run, from the distance samples inside the served bounds. A distance mark between two samples is interpolated. Paused time does not count, nor do metres gained while paused, and a sample whose distance decreases is ignored.
- `mostSteps` is the highest daily steps total over 0.

## Week summary

`GET /api/week-summary?weekStart=YYYY-MM-DD` requires a Monday, Sunday or Saturday (the profile's `weekStart` choices) and echoes it. A missing, repeated or malformed date, or any other weekday, gets 400 `invalid_date`. `lastWeek` totals the seven days before `weekStart`. `days` always has seven entries oldest first, each with `dayKey`, `recorded`, `steps`, `goalMet`, `activeMin`, `workouts` and `asleepAfter`. A day with canonical data is `recorded` true; an unrecorded day has null measurements. A recorded zero-step day stays `recorded` true with `steps` 0. `goalMet` compares steps with the saved steps goal and is null without steps or a goal.

`activeMin` counts moderate and vigorous minutes. An eligible minute is an observed usable `activity_minutes` minute outside served sleep and not off-wrist. With a valid heart-rate reserve (minute heart rate from `0x57`, `0x4C`, `0x55` then `0x01`; rest is the median `daily_resting_hr` in `[D-90, D)`, falling back to the median served `resting_hr` in that window when none exists; max is the profile `maxHr` or `208 - 0.7 * age`; max above rest), a minute at 40 per cent or more of the reserve is moderate and 60 per cent or more is vigorous; a valid heart rate wins over steps. Without a valid reserve, 100 steps or more is moderate and 130 or more is vigorous. Minutes below the moderate threshold are light and not counted.

`workouts` counts the finished `workout` rows from `/api/activities` for the day. `asleepAfter` is the IST `HH:MM` onset of the main sleep of sleep day `D+1`, null when the night has no main sleep. `lastWeek` gives the sums of `steps`, `activeMin` and `workouts` over the seven days before `weekStart`; it is null when no prior day is recorded, and `steps` is null when none of those days has a steps total. `lastWeek.stepDays` is the number of days summed into `lastWeek.steps`: a day with 0 steps counts, a day without a steps total does not, and it is 0 when no day has one. `busiestDay` is the day with the most steps, earliest on ties, null when no day has steps.

## Wear segments

`GET /api/wear-segments?date=YYYY-MM-DD` serves one IST day. `from` and `to` instead return `{"days":[...]}` oldest first, with the same 30-day default and 31-day cap as `/api/metrics/hr`. `date` with `from` or `to` gets 400 `invalid_date`. Every day is present in a range, including a day with no data.

Each day has `dayKey`, `wornMin`, `partial`, `thresholdMin` (600) and `segments`. Segments come from usable `activity_minutes` rows: not blank and not flagged. A minute is `charging` when its first byte is `0x76`, `off` when it is off wrist (`0x73`, `0x7E`, or low nibble 3 or 6), and `worn` otherwise. Adjacent minutes of one state merge into one segment with IST `HH:MM` `start` and exclusive `end`, clipped to the day; a run ending at midnight ends at `24:00`. A blank, flagged or missing minute ends the segment and is never filled.

`wornMin` is the count of worn minutes: null when the day has no usable minute, and 0 when every usable minute is off or charging. `partial` is true when `wornMin` is null or below `thresholdMin`. With no evidence `segments` is `[]`.

## VO2 max

`GET /api/vo2max?date=YYYY-MM-DD` serves one IST day, today when `date` is absent. A malformed or repeated `date` gets 400 `invalid_date`. Every key is present.

- `source` names where `value` comes from: `strap_workout` is the newest strap workout on or before `date` with a VO2 max, from the workout summary first and otherwise from the sport effect that ended within 12 hours of its start; `strap_last_valid` is the newest carried value the strap sent; `profile` is the estimate below; null means none.
- `low` and `high` are set only for `profile`. `valueDay` is the workout's day, the day the strap sent the carried value, or the profile's `asOf`. `activityId` is set only for `strap_workout`.
- `scale` holds the five bands for the profile's sex and age decade (FRIEND 2022 treadmill percentiles 30, 50, 70 and 90), null without birth date and sex or outside age 20 to 79. `band` is the band of the unrounded value; a value on a cut is in the upper band.
- `profile` is the estimate of the week that starts at `asOf`, by the profile's `weekStart`. It uses the Jurca NASA model with age, sex, height, weight, the activity answer and `restingHrBpm`, the median of the latest seven qualifying nights in 14 days. `low` and `high` are one standard error either side. `fitnessAge` is the age range with that median. `withheld` gives the first missing input as `{reason, have, need}`: `needs_birth_date`, `age_out_of_range`, `needs_sex`, `needs_body`, `confirm_body` (older than 90 days), `needs_activity`, `confirm_activity` (older than 180 days), `not_applicable`, `preparing` or `not_enough_nights`.
- `sources` lists the five newest strap workouts with a value. `totals30` holds 30 days, oldest first, with strap workout values only: `new` on a workout's day, `carried` after it, null before the first.

## Habit Age

`GET /api/habit-age?date=YYYY-MM-DD` serves the Sunday on or before `date`, from the 180 days before that Sunday began. It is an estimate from published associations, not a measured biological age. Every key is present.

- `age`, `low`, `high`, `offsetYears` and `habits` are set once birth date, sex, 30 days of data and enough nights, steps, sleep and regularity exist. Otherwise `withheld` gives the first missing part as `{reason, have, need}` and `coverage` shows every count.
- `habits` holds `resting_hr`, `steps`, `vo2max`, `regularity`, `sleep` and `strength`, largest effect first. `vo2max` needs three strap workouts with a value in 90 days; without them its effect is null.
- `preparing` means the server is still computing the inputs of stored days, after an update. `have` and `need` count those days. No estimate is served or saved until they are done.
- Weekly regularity compares each minute with the same minute a day later, from noon to noon. A noon-to-noon day with no recorded sleep or nap is left out, not counted as awake. A week needs 7,200 comparable minutes. This is separate from the daily [regularity](#regularity).
- `early` means fewer than 180 days of data. `capped` means a limit was reached. `pace` is null before 120 days. `changeFromLastWeek` compares with the estimate saved for the Sunday before.
- A read never writes. The current Sunday is computed on each read. An earlier Sunday returns its saved reply, or is computed when none was saved under the current rules.

## Regularity

`GET /api/regularity?date=YYYY-MM-DD` serves the requested IST day, today when `date` is absent. A repeated or malformed `date` gets 400 `invalid_date`. Sleep days and state days up to and including today IST count; days after today do not. Minutes of today later than the request have no wear data and stay unknown, so they are not compared. Every key is present:

- `dayKey` is the requested date.
- `index` is the Sleep Regularity Index for the last seven sleep days ending on `date`, ignoring days after today, or null with fewer than `minNights` (always 5) main sleeps in those seven days or with no comparable minutes. Naps and deleted sessions never count.
- `nightsUsed` is the number of main sleeps in the last seven days.
- `usual` holds the circular median onset and wake in IST `HH:MM` over the last thirty nights, or null without a main sleep.
- `nights` has one entry per calendar day of the last seven ending on `date`, oldest first, with `dayKey`, nullable `onset`, `wake` and `score`.
- `series30` has one entry per calendar day of the last thirty ending on `date`, oldest first, with `dayKey` and nullable `score`.

Each IST minute of a counted day is asleep inside a served main sleep interval, awake when worn outside sleep, and unknown otherwise. The index and nightly scores compare asleep and awake minutes at the same IST minute 24 hours apart on consecutive days; unknown minutes are skipped. A nightly score uses the pair ending that night and is null without comparable minutes. A score is round half up of `max(0, 200 * matches / compared - 100)`. The band thresholds are regular at 70 or more, fair at 50 to 69, and irregular below 50; the route does not send a band field.

## Year trend

`GET /api/metrics/{metricId}/trend?range=year[&to=YYYY-MM-DD]` serves exactly 52 Monday weeks ending with the week containing `to`, today IST when `to` is absent. `range` must be `year`; a missing or other value gets 400 `invalid_range`. An empty, malformed or repeated `to`, or a `to` after today, gets 400 `invalid_date`. Readings after `to` never count, even within the newest week. To page back, send `to` as the day before the current `from`: the next page is the 52 weeks immediately before, with no gap or overlap. The metric must be `hrv`, `sleepScore`, `restingHr`, `stressAvg`, `steps`, `regularity`, `readiness`, `energy`, `vo2max` or `recoveryTime`; an unknown id gets 400 `invalid_metric`. Every key is present: `metricId`, `range`, `from` (the Monday of the oldest of the 52 weeks, 51 weeks before the current week's Monday), `to` (the requested end, today by default), `label` (`Last 12 months` when `to` is today, otherwise `12 months to YYYY-MM-DD`), `points` and `counts`.

Daily values come from `daily_metrics`: `hrv` is `hrv_rmssd_ms`, `sleepScore` is `sleep_score`, `restingHr` is `resting_hr`, `stressAvg` is `stress_avg`, and `steps` is `steps`. `readiness` is the strap's score. `regularity` is the nightly regularity score for that day, the same score `/api/regularity` reports. `energy`, `vo2max` and `recoveryTime` have no values and return null points.

`points` has exactly 52 entries, one for each Monday week from the week containing `to` back to `from`, newest first. The newest week is partial: it covers its days up to `to`. Each point is `{weekStart, avg, daysWithData}`: `avg` is the mean of the daily values in that week rounded to one decimal, and null for an empty week; `daysWithData` counts the days in the week with a value, 0 for an empty week.

`counts` is `{good, fair, low}`: the number of the same 52 weeks with at least one readiness value, banded by the rounded mean readiness with `readiness.Band` (`good` 75 or more, `fair` 60 to 74, `low` below 60).

## Compare

`GET /api/compare?metrics=A,B&range=day|week|month|6m|year` compares two distinct allowlisted metric ids in the order given. The range covers 1, 7, 30, 180 or 365 IST days ending today; `from` is `to - (days - 1)`. A missing, repeated or unknown `range` gets 400 `invalid_range`; a missing, repeated, malformed or wrong-length metrics list, the same id twice or an unknown id gets 400 `invalid_metric`. The reply echoes `range` and `metrics` in request order and has `sharedDays`, `movedTogetherDays` and `series`.

`series` is oldest first, one entry for each day in the range where at least one metric has a value. Each entry has `dayKey`, `a`, `b` and `state`: `a` and `b` are the daily values of the first and second metric rounded to one decimal, null when that metric has no reading on the day. A metric's band on day D is the 25th and 75th percentile of its values over the 30 days `D-30` to `D-1`, present only with at least 14 values. A value above its band's high is above, below its low is below, otherwise inside. `state` is `together` when both values are outside their bands on the same side, `apart` when they are outside on opposite sides, `mixed` when either value is inside its band, and null when either value or band is missing.

`sharedDays` counts days with both values and both bands, and `movedTogetherDays` counts days with state `together`.

## Writes

`PUT /api/profile` accepts a non-empty JSON object containing any subset of the 13 writable profile fields and preserves omitted fields. Explicit null clears `name`, `birthDate`, `sex`, `heightCm`, `weightKg`, `activityLevel`, `sleepNeedMin` and `maxHr`. `units`, `timeFormat`, `weekStart`, `onBetaBlockers` and `pregnant` must not be null. The rules are:

- `name` is at most 100 characters and has no control characters.
- `birthDate` is after 1900-01-01 and not after today.
- `sex` is `male` or `female`.
- `heightCm` is from 50 to 250.
- `weightKg` is from 20 to 300.
- `units` is `metric` or `imperial`.
- `timeFormat` is `24h` or `12h`.
- `weekStart` is `monday`, `sunday` or `saturday`.
- `activityLevel` is `none`, `light`, `low`, `mid` or `high`.
- `onBetaBlockers` and `pregnant` are JSON booleans (`false` is preserved).
- `sleepNeedMin` is a whole integer from 300 to 720.
- `maxHr` is a whole integer from 120 to 230.

An empty body, empty object `{}`, read-only key, unknown key or wrong JSON type gets 400 `invalid_body`. A rule error gets 422 `invalid_profile`. The server sends the 204 only after the transaction commits. A changed birth date or sex recomputes every stored load and night comparison in the same transaction.

`PUT /api/goals` requires all five targets as JSON integers and replaces them together. Each value must be within the inclusive limits and on its control's step. Missing, null, non-integer, out-of-range or off-step values return 422 `goal_out_of_range` without changing any target. Malformed JSON, duplicate keys and extra keys return 400 `invalid_body`.

`POST /api/ingest` accepts at most 16 MiB (32 MiB for exactly `session`, `catalog` and one `0x07_raw.bin`) and 40 parts. It needs a `session` part, a `catalog` part and at least one non-empty `<key>_raw.bin` part. A part name with a malformed key gets 400 `unknown_part`, and a repeated part gets 400 `invalid_body`. A well-formed key without a parser is stored raw and reported `raw_only`; only an unrecognized key adds `unknown_part` to `warnings`. A catalog or type failure rejects the whole upload with 422 and writes nothing. `0x26` returns `raw_only`. See [ingest and parsing](ingest-and-parsing.md).

## MCP

`POST /mcp` speaks the Model Context Protocol over stateless Streamable HTTP with JSON answers. A request needs `Accept: application/json, text/event-stream`. `GET` and `DELETE` get 405. [Connect an AI client](auth-and-security.md#connect-an-ai-client) explains the token.

| Tool | Arguments | Answers |
|---|---|---|
| `get_profile` | none | Today's date, age, sex, height, weight, goals and sleep need |
| `get_day` | `date`, default today | Recovery and verdict, sleep summary, overnight signals against usual, activity and check-in |
| `get_night` | `date`, default last night | Times, stages, score factors, wakes, vitals, breathing and naps |
| `get_temperature` | `date`, default today; `time`, HH:MM | Skin temperature in °C: the reading nearest the time, the day's lowest, highest and latest, each hour and the night's average |
| `get_days` | `metrics`, `from`, `to` | Up to 8 metrics for each of up to 92 days, with average, lowest and highest |
| `compare_periods` | `metrics`, `from`, `to`, `compareFrom`, `compareTo` | The averages of two ranges of up to 366 days and the change |
| `get_trend` | `metric`, `to`, default today | 52 weekly averages |
| `find_unusual_days` | `metric`, `from`, `to` | Days outside the usual band, up to 92 days |
| `list_workouts` | `from`, `to`, `sport`, `includeDetected` | Up to 60 workouts in 366 days, with totals for each sport |
| `get_workout` | `id` | One workout with zones, kilometre times, load and the change from the last one |
| `get_journal`, `get_journal_effects` | See the [journal](journal.md) | The journal, and what tends to follow each tag |

The numbers come from the same functions as the routes above. Days are IST days and a night belongs to the day it ends. `get_temperature` leaves out readings taken while the strap was off, and the reading for a time is null when the nearest one is more than 30 minutes away. A missing value is null, and results say how many days had data. A result with today in it says so, because today can still grow; today counts in averages, as in the app. The usual band of `find_unusual_days` is the middle half of the 30 days before each day and needs 14 of them.

A result is at most 12 KiB. An argument the tool cannot use gives a tool error with a sentence that says how to fix it. Apart from what the journal notes say, no tool returns the name, the birth date, GPS points, the strap address or whole minute series. `get_temperature` gives single minute readings.

## Request path

Each request passes these layers in order: the access log, the request timeout, panic recovery, the router, then the guard on routes that need a token. [Authentication](auth-and-security.md#guard-order) lists what the guard checks. Then the handler runs.

## Source files

- `internal/api/routes.go`: the route table and the guard setup.
- `internal/api/metrics_common.go`: range rules, the JSON writer and store error mapping.
- `internal/api/metrics_coverage.go`: the coverage shape.
- `internal/api/steps.go` and `internal/steps/steps.go`: the steps day, its buckets and its pure derivation.
- `internal/api/distance.go`, `internal/distance/distance.go` and `internal/store/distance.go`: the distance day, route allocation and its pure derivation.
- `internal/api/recovery_time.go`, `internal/recovery/recovery.go` and `internal/store/recovery.go`: recovery-time route, effect association and heart-rate drop.
- `internal/api/activity_detail.go`, `internal/activitydetail/activitydetail.go` and `internal/store/activity_detail.go`: activity detail route, zones, splits, compare, loads and week count.
- `internal/api/activity_route.go` and `internal/activitydetail/route.go`: the route and GPX replies, segments and route splits.
- `internal/api/ingest.go` and `internal/api/profile.go`: the write bodies.
- `internal/api/workouts.go` and `internal/store/phone_workouts.go`: phone workout snapshots and replies.
- `internal/store/metrics_list.go` and `internal/store/served_activities.go`: stored rows to models and the shared overlay-applied activity path and id parser.
- `internal/store/workout_copies.go`: the join of a workout's phone and strap copies.
- `internal/api/week_summary.go` and `internal/health/intensity.go`: the week summary and minute intensity.
- `internal/api/trends_compare.go`: the year trend and compare routes; `internal/api/regularity.go` shares the nightly regularity score.
- `internal/api/vo2max.go` and `internal/fitness`: the VO2 max route, its reference tables and the profile estimate.
- `internal/api/habit_age.go`, `internal/habitage` and `internal/store/habits.go`: the Habit Age route, its model and its saved weeks.
- `internal/api/ai_tools*.go` and `internal/api/mcp.go`: the tools that an AI model reads with, and the MCP route.

See [the request walkthrough](go-request-walkthrough.md) for a step-by-step example.
