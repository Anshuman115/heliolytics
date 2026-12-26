-- name: SelectAISettings :one
SELECT enabled, briefs, service, base_url, model, format, secret, key_hint, tested_at, updated_at
FROM ai_settings
WHERE singleton;

-- name: UpsertAISettings :exec
-- A first save turns AI on, and a later one keeps both switches. But OpenAI
-- wants express consent before background use of a ChatGPT plan, so a change to
-- chatgpt turns briefs off until the owner turns them on.
INSERT INTO ai_settings (service, base_url, model, format, secret, key_hint, tested_at, briefs)
VALUES (sqlc.arg(service), sqlc.arg(base_url), sqlc.arg(model), sqlc.arg(format),
        sqlc.narg(secret), sqlc.narg(key_hint), sqlc.arg(tested_at), sqlc.arg(service) <> 'chatgpt')
ON CONFLICT (singleton) DO UPDATE
SET service = EXCLUDED.service,
    base_url = EXCLUDED.base_url,
    model = EXCLUDED.model,
    format = EXCLUDED.format,
    secret = EXCLUDED.secret,
    key_hint = EXCLUDED.key_hint,
    tested_at = EXCLUDED.tested_at,
    briefs = ai_settings.briefs AND (EXCLUDED.briefs OR ai_settings.service = 'chatgpt'),
    updated_at = clock_timestamp();

-- name: UpdateAITested :exec
-- Settings saved while the test ran keep their own result.
UPDATE ai_settings
SET format = sqlc.arg(format), tested_at = sqlc.arg(tested_at)
WHERE updated_at = sqlc.arg(saved_at);

-- name: UpdateAISwitches :execrows
UPDATE ai_settings
SET enabled = coalesce(sqlc.narg(enabled)::boolean, enabled),
    briefs = coalesce(sqlc.narg(briefs)::boolean, briefs);

-- name: DeleteAISettings :exec
DELETE FROM ai_settings;

-- name: ListAIChats :many
SELECT id, title, updated_at
FROM ai_chats
ORDER BY updated_at DESC, id
LIMIT sqlc.arg(max_rows);

-- name: SelectAIChatTitle :one
SELECT title FROM ai_chats WHERE id = sqlc.arg(id);

-- name: InsertAIChat :exec
INSERT INTO ai_chats (id, title) VALUES (sqlc.arg(id), sqlc.arg(title));

-- name: TouchAIChat :execrows
-- Also locks the chat, so its questions are saved one at a time.
UPDATE ai_chats SET updated_at = now() WHERE id = sqlc.arg(id);

-- name: DeleteAIChat :execrows
DELETE FROM ai_chats WHERE id = sqlc.arg(id);

-- name: DeleteAllAIChats :exec
DELETE FROM ai_chats;

-- name: ListAIMessages :many
SELECT id, chat_id, role, text, status, error, sources, created_at
FROM ai_messages
WHERE chat_id = sqlc.arg(chat_id)
ORDER BY seq;

-- name: SelectAIAnswer :one
SELECT id, chat_id, role, text, status, error, sources, created_at
FROM ai_messages
WHERE id = sqlc.arg(id) AND role = 'assistant';

-- name: InsertAIQuestion :one
INSERT INTO ai_messages (id, chat_id, role, text, status)
VALUES (sqlc.arg(id), sqlc.arg(chat_id), 'user', sqlc.arg(text), 'done')
RETURNING seq::bigint AS seq;

-- name: InsertAIAnswer :exec
INSERT INTO ai_messages (id, chat_id, role, text, status, model)
VALUES (sqlc.arg(id), sqlc.arg(chat_id), 'assistant', '', 'running', sqlc.arg(model)::text);

-- name: RestartAIAnswer :execrows
UPDATE ai_messages m
SET status = 'running', text = '', error = NULL, sources = '[]', model = sqlc.arg(model)::text,
    input_tokens = 0, output_tokens = 0, finished_at = NULL
WHERE m.id = sqlc.arg(id) AND m.status IN ('failed', 'stopped')
  AND NOT EXISTS (SELECT 1 FROM ai_messages later WHERE later.chat_id = m.chat_id AND later.seq > m.seq);

-- name: SelectAIQuestionOf :one
SELECT q.id, q.text, q.seq::bigint AS seq
FROM ai_messages q
JOIN ai_messages a ON a.chat_id = q.chat_id AND a.seq > q.seq
WHERE a.id = sqlc.arg(answer_id) AND q.role = 'user'
ORDER BY q.seq DESC
LIMIT 1;

-- name: ListAIHistory :many
-- Newest first. An answer that failed before its first word says nothing.
SELECT role, text
FROM ai_messages
WHERE chat_id = sqlc.arg(chat_id) AND seq < sqlc.arg(before_seq)::bigint AND text <> ''
ORDER BY seq DESC
LIMIT sqlc.arg(max_rows);

-- name: CountAIAnswer :execrows
INSERT INTO ai_usage_days AS u (day_key, answers)
VALUES (sqlc.arg(day)::date, 1)
ON CONFLICT (day_key) DO UPDATE SET answers = u.answers + 1
WHERE u.answers < sqlc.arg(max_answers)::int;

-- name: SaveAIProgress :exec
UPDATE ai_messages
SET text = sqlc.arg(text), sources = sqlc.arg(sources)
WHERE id = sqlc.arg(id) AND status = 'running';

-- name: FinishAIAnswer :exec
-- A deleted answer has no row left, which is not an error.
UPDATE ai_messages
SET status = sqlc.arg(status), error = sqlc.narg(error), text = sqlc.arg(text), sources = sqlc.arg(sources),
    input_tokens = sqlc.arg(input_tokens), output_tokens = sqlc.arg(output_tokens), finished_at = now()
WHERE id = sqlc.arg(id) AND status = 'running';

-- name: InterruptAIAnswers :exec
UPDATE ai_messages
SET status = 'failed', error = sqlc.arg(error)::text, finished_at = now()
WHERE status = 'running';
