-- name: UpsertWorkoutHRSamples :exec
INSERT INTO workout_hr_samples (track_id, sampled_at, bpm, session_id, observed_at, out_of_range)
SELECT v.track_id::bigint, v.sampled_at, v.bpm::smallint, sqlc.arg(session_id)::text,
       sqlc.arg(observed_at)::timestamptz, v.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(track_id)::bigint[]),
  unnest(sqlc.arg(sampled_at)::timestamptz[]),
  unnest(sqlc.arg(bpm)::smallint[]),
  unnest(sqlc.arg(out_of_range)::boolean[])
) AS v(track_id, sampled_at, bpm, out_of_range)
ON CONFLICT (track_id, sampled_at, flag_key) DO UPDATE SET
  bpm = EXCLUDED.bpm,
  session_id = EXCLUDED.session_id,
  observed_at = EXCLUDED.observed_at
WHERE NOT workout_hr_samples.out_of_range
  AND (EXCLUDED.observed_at, EXCLUDED.session_id COLLATE "C")
      >= (workout_hr_samples.observed_at, workout_hr_samples.session_id COLLATE "C");

-- name: ListWorkoutHRSamplesByKeys :many
SELECT s.track_id, s.sampled_at, s.bpm, s.session_id, s.observed_at, s.out_of_range
FROM ROWS FROM (
  unnest(sqlc.arg(track_ids)::bigint[]),
  unnest(sqlc.arg(keys)::timestamptz[])
) AS k(track_id, sampled_at)
JOIN workout_hr_samples s ON s.track_id = k.track_id AND s.sampled_at = k.sampled_at
WHERE (NOT s.out_of_range OR s.session_id = sqlc.arg(session_id)::text)
ORDER BY s.track_id ASC, s.sampled_at ASC;

-- name: LinkWorkoutHRSamples :exec
UPDATE workout_hr_samples s
SET workout_started_at = a.started_at
FROM activities a
WHERE s.track_id = ANY(sqlc.arg(track_ids)::bigint[])
  AND a.kind = 'workout'
  AND a.track_id = s.track_id
  AND s.workout_started_at IS DISTINCT FROM a.started_at;

-- name: UnlinkWorkoutHRSamples :exec
UPDATE workout_hr_samples s
SET workout_started_at = NULL
WHERE s.track_id = ANY(sqlc.arg(track_ids)::bigint[])
  AND s.workout_started_at IS NOT NULL
  AND NOT EXISTS (
    SELECT 1 FROM activities a
    WHERE a.kind = 'workout' AND a.track_id = s.track_id AND a.started_at = s.workout_started_at
  );

-- name: SetWorkoutHasDetail :exec
UPDATE activities a
SET has_detail = EXISTS (
  SELECT 1 FROM workout_hr_samples s WHERE s.track_id = a.track_id
)
WHERE a.kind = 'workout'
  AND a.track_id = ANY(sqlc.arg(track_ids)::bigint[])
  AND a.has_detail IS DISTINCT FROM EXISTS (
    SELECT 1 FROM workout_hr_samples s WHERE s.track_id = a.track_id
  );

-- name: ListCanonicalWorkoutTrackIDs :many
SELECT DISTINCT track_id
FROM activities
WHERE kind = 'workout'
  AND track_id = ANY(sqlc.arg(track_ids)::bigint[]);

-- name: UnlinkWorkoutHRSamplesAt :exec
UPDATE workout_hr_samples
SET workout_started_at = NULL
WHERE workout_started_at = ANY(sqlc.arg(keys)::timestamptz[]);

-- name: UnlinkOrphanedWorkoutHRSamplesAt :exec
UPDATE workout_hr_samples s
SET workout_started_at = NULL
WHERE s.workout_started_at = ANY(sqlc.arg(keys)::timestamptz[])
  AND NOT EXISTS (
    SELECT 1 FROM activities a
    WHERE a.kind = 'workout'
      AND a.started_at = s.workout_started_at
      AND a.track_id = s.track_id
  );

-- name: ListWorkoutSampleSpans :many
SELECT a.started_at,
       MIN(s.sampled_at)::timestamptz AS span_start,
       MAX(s.sampled_at)::timestamptz AS span_end
FROM activities a
JOIN workout_hr_samples s
  ON s.workout_started_at = a.started_at
 AND s.track_id = a.track_id
WHERE a.kind = 'workout'
  AND NOT s.out_of_range
  AND a.started_at <= sqlc.arg(to_at)::timestamptz
GROUP BY a.started_at
HAVING MAX(s.sampled_at) >= sqlc.arg(from_at)::timestamptz
ORDER BY a.started_at ASC;

-- name: ListLinkedWorkoutHRSamples :many
SELECT s.sampled_at, s.bpm
FROM activities a
JOIN workout_hr_samples s
  ON s.workout_started_at = a.started_at
 AND s.track_id = a.track_id
WHERE a.kind = 'workout'
  AND a.started_at = sqlc.arg(started_at)::timestamptz
  AND NOT s.out_of_range
ORDER BY s.sampled_at ASC;

-- name: ListLinkedWorkoutHRSamplesInStartRange :many
SELECT a.started_at, s.sampled_at, s.bpm
FROM activities a
JOIN workout_hr_samples s
  ON s.workout_started_at = a.started_at
 AND s.track_id = a.track_id
WHERE a.kind = 'workout'
  AND a.started_at >= sqlc.arg(from_at)::timestamptz
  AND a.started_at < sqlc.arg(to_at)::timestamptz
  AND NOT s.out_of_range
ORDER BY a.started_at ASC, s.sampled_at ASC;
