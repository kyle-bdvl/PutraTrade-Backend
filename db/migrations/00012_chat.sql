-- +goose Up
-- Pulled forward from Phase 8 (SKILL 3.7) so that 00013_agent_tool_calls can
-- carry real foreign keys to chat_sessions/chat_messages. Goose orders
-- numerically, so on a fresh DB 00012 still applies before 00013; the Phase 8
-- agent store/manager/handlers are not part of this change.
CREATE TABLE chat_sessions (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES users (id),
    title         text NOT NULL DEFAULT '',
    instrument_id uuid REFERENCES instruments (id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX chat_sessions_user_created_idx ON chat_sessions (user_id, created_at DESC);

CREATE TABLE chat_messages (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id     uuid NOT NULL REFERENCES chat_sessions (id) ON DELETE CASCADE,
    seq            int NOT NULL,
    role           text NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    content        text NOT NULL DEFAULT '',
    tool_calls     jsonb,
    tool_call_id   text,
    llm_provider   text,
    llm_model      text,
    prompt_version text,
    input_tokens   int,
    output_tokens  int,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (session_id, seq)
);

CREATE INDEX chat_messages_session_seq_idx ON chat_messages (session_id, seq);

-- +goose Down
DROP INDEX IF EXISTS chat_messages_session_seq_idx;
DROP TABLE IF EXISTS chat_messages;
DROP INDEX IF EXISTS chat_sessions_user_created_idx;
DROP TABLE IF EXISTS chat_sessions;
