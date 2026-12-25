-- Before pairs were joined, the phone and strap copies of one workout were listed
-- apart, so a delete of the phone copy did not cover the strap copy.
ALTER TABLE activity_edits
  ADD COLUMN strap_copy_kept BOOLEAN NOT NULL DEFAULT false,
  ADD CHECK (deleted_at IS NOT NULL OR NOT strap_copy_kept);

UPDATE activity_edits e SET strap_copy_kept = true
FROM phone_workouts p
WHERE p.id = e.activity_id
  AND e.deleted_at IS NOT NULL
  AND EXISTS (
    SELECT 1 FROM activities a
    WHERE a.kind = 'workout'
      AND a.started_at BETWEEN p.started_at - INTERVAL '2 seconds' AND p.started_at + INTERVAL '2 seconds');
