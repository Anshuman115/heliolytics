-- name: InsertBatteryReading :exec
INSERT INTO battery_readings (
    session_id, entry_index, received_at, source, flags, level, charge_state,
    last_full_charge_at, last_charge_at, last_charge_level, battery_life_min,
    charge_time_min, raw, observed_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (session_id, entry_index) DO NOTHING;

-- name: InsertBatteryModuleInfo :exec
INSERT INTO battery_module_info (
    session_id, entry_index, received_at, version, trickle_charge, solar_charge, raw, observed_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (session_id, entry_index) DO NOTHING;

-- name: ListBatteryReadings :many
WITH bounds AS (
    SELECT sqlc.arg(end_at)::timestamptz AS end_at, sqlc.arg(scan_at)::timestamptz AS scan_at
), predecessor AS (
    SELECT p.received_at, p.session_id, p.entry_index, p.level, p.charge_state, p.battery_life_min,
           p.charge_time_min, p.last_full_charge_at, p.out_of_range
    FROM battery_readings AS p, bounds
    WHERE p.received_at < bounds.scan_at
    ORDER BY p.received_at DESC, p.session_id DESC, p.entry_index DESC
    LIMIT 1
)
SELECT r.received_at, r.session_id, r.entry_index, r.level, r.charge_state, r.battery_life_min,
       r.charge_time_min, r.last_full_charge_at, r.out_of_range
FROM battery_readings AS r, bounds
WHERE r.received_at >= bounds.scan_at AND r.received_at < bounds.end_at
UNION ALL
SELECT p.received_at, p.session_id, p.entry_index, p.level, p.charge_state, p.battery_life_min,
       p.charge_time_min, p.last_full_charge_at, p.out_of_range
FROM predecessor AS p
ORDER BY received_at, session_id, entry_index;
