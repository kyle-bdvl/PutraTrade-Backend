-- +goose Up
CREATE TABLE agent_tool_calls (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    session_id    uuid NOT NULL REFERENCES chat_sessions (id) ON DELETE CASCADE,
    message_id    uuid REFERENCES chat_messages (id) ON DELETE SET NULL,
    tool_name     text NOT NULL,
    arguments     jsonb NOT NULL,
    status        text NOT NULL CHECK (status IN ('ok', 'error', 'denied', 'timeout')),
    error_kind    text,
    result        jsonb,
    evidence_refs jsonb NOT NULL DEFAULT '[]',
    duration_ms   int NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX agent_tool_calls_session_created_idx ON agent_tool_calls (session_id, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS agent_tool_calls_session_created_idx;
DROP TABLE IF EXISTS agent_tool_calls;
