-- A nap can have the strap's own minutes and no stages. The empty stages array
-- marks the four stage columns as not measured; main sleeps keep the sum rule.
ALTER TABLE sleep_sessions
  DROP CONSTRAINT sleep_sessions_check1,
  ADD CONSTRAINT sleep_sessions_stage_sum CHECK (
    deep_mins + rem_mins + light_mins = total_mins
    OR (is_nap AND stages = '[]'::jsonb
        AND deep_mins = 0 AND rem_mins = 0 AND light_mins = 0 AND wake_mins = 0));

ALTER TABLE sleep_observations
  DROP CONSTRAINT sleep_sessions_check1,
  ADD CONSTRAINT sleep_observations_stage_sum CHECK (
    deep_mins + rem_mins + light_mins = total_mins
    OR (is_nap AND stages = '[]'::jsonb
        AND deep_mins = 0 AND rem_mins = 0 AND light_mins = 0 AND wake_mins = 0));
