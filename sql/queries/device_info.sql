-- name: InsertStrapAuthInfo :exec
INSERT INTO strap_auth_info (
    session_id, entry_index, received_at, status, version, api_level,
    allow_local_binding, supports_prepare_bind, bound_app_ids, supports_device_ready,
    new_binding_procedure, unbind_to_system_clean_page, raw, observed_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (session_id, entry_index) DO NOTHING;

-- name: InsertStrapConnectionSize :exec
INSERT INTO strap_connection_size (
    session_id, entry_index, received_at, n, raw, observed_at
) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (session_id, entry_index) DO NOTHING;

-- name: LatestStrapAuthInfo :one
SELECT session_id, entry_index, received_at, status, version, api_level,
       allow_local_binding, supports_prepare_bind, bound_app_ids, supports_device_ready,
       new_binding_procedure, unbind_to_system_clean_page, raw, observed_at
FROM strap_auth_info
ORDER BY received_at DESC, session_id DESC, entry_index DESC
LIMIT 1;

-- name: LatestStrapConnectionSize :one
SELECT session_id, entry_index, received_at, n, raw, observed_at
FROM strap_connection_size
ORDER BY received_at DESC, session_id DESC, entry_index DESC
LIMIT 1;
