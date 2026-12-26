-- name: AddChatGPTHost :exec
INSERT INTO ai_chatgpt (host_id)
VALUES ('urn:uuid:' || gen_random_uuid())
ON CONFLICT (singleton) DO NOTHING;

-- name: SelectChatGPT :one
SELECT host_id, client_id, subject, email, secret, expires_at, needs_sign_in
FROM ai_chatgpt
WHERE singleton;

-- name: UpdateChatGPT :exec
UPDATE ai_chatgpt
SET client_id = $1,
    subject = $2,
    email = $3,
    secret = $4,
    expires_at = $5,
    needs_sign_in = $6,
    updated_at = now()
WHERE singleton;
