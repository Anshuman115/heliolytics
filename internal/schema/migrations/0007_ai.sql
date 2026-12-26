-- A token for an outside assistant opens /mcp only.
ALTER TABLE devices DROP CONSTRAINT devices_client_check;
ALTER TABLE devices ADD CONSTRAINT devices_client_check CHECK (client IN ('app', 'dashboard', 'mcp'));

-- secret holds the key and the extra headers, encrypted. It is NULL for a
-- service without either, and for a ChatGPT sign-in.
CREATE TABLE ai_settings (
  singleton   BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
  enabled     BOOLEAN NOT NULL DEFAULT TRUE,
  briefs      BOOLEAN NOT NULL DEFAULT TRUE,
  service     TEXT NOT NULL,
  base_url    TEXT NOT NULL,
  model       TEXT NOT NULL,
  format      TEXT NOT NULL CHECK (format IN ('responses', 'chat')),
  secret      BYTEA,
  key_hint    TEXT,
  tested_at   TIMESTAMPTZ NOT NULL,
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- host_id outlives a sign-out: OpenAI wants one stable ID for each server.
CREATE TABLE ai_chatgpt (
  singleton      BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),
  host_id        TEXT NOT NULL,
  client_id      TEXT,
  subject        TEXT,
  email          TEXT,
  secret         BYTEA,
  expires_at     TIMESTAMPTZ,
  needs_sign_in  BOOLEAN NOT NULL DEFAULT FALSE,
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE ai_chats (
  id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  title       TEXT NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ai_chats_updated ON ai_chats (updated_at DESC);

CREATE TABLE ai_messages (
  id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  chat_id        UUID NOT NULL REFERENCES ai_chats(id) ON DELETE CASCADE,
  seq            BIGINT GENERATED ALWAYS AS IDENTITY,
  role           TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
  text           TEXT NOT NULL,
  status         TEXT NOT NULL CHECK (status IN ('running', 'done', 'stopped', 'failed')),
  error          TEXT,
  sources        JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(sources) = 'array'),
  model          TEXT,
  input_tokens   BIGINT NOT NULL DEFAULT 0,
  output_tokens  BIGINT NOT NULL DEFAULT 0,
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at    TIMESTAMPTZ
);
CREATE INDEX ai_messages_chat ON ai_messages (chat_id, seq);
CREATE UNIQUE INDEX ai_messages_one_running ON ai_messages (chat_id) WHERE status = 'running';

-- Counts every answer asked for, so deleting a chat does not reset the limit.
CREATE TABLE ai_usage_days (
  day_key  DATE PRIMARY KEY,
  answers  INT NOT NULL DEFAULT 0 CHECK (answers >= 0)
);

-- text is NULL when the brief was refused or failed. attempts limits rewrites.
CREATE TABLE ai_briefs (
  kind        TEXT NOT NULL CHECK (kind IN ('morning', 'week')),
  day_key     DATE NOT NULL,
  text        TEXT,
  input_hash  BYTEA NOT NULL,
  attempts    INT NOT NULL DEFAULT 1 CHECK (attempts >= 1),
  model       TEXT,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (kind, day_key)
);

CREATE TABLE journal_days (
  day_key     DATE PRIMARY KEY,
  tags        TEXT[] NOT NULL DEFAULT '{}' CHECK (cardinality(tags) <= 8),
  text        TEXT NOT NULL DEFAULT '' CHECK (char_length(text) <= 500),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK (cardinality(tags) > 0 OR text <> '')
);

DO $grants$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'heliolytics_app') THEN
    RETURN;
  END IF;

  GRANT SELECT, INSERT, UPDATE, DELETE ON
    ai_settings, ai_chatgpt, ai_chats, ai_messages, ai_usage_days, ai_briefs, journal_days
    TO heliolytics_app;
END
$grants$;
