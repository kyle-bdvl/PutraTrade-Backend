-- +goose Up
-- The chat/explanation agent is removed: the LLM no longer owns sessions,
-- predictions or explanations. Its only tool (get_stock_news) is served by
-- the stock-news endpoint and cached in stock_news_analyses (00017).
DROP TABLE IF EXISTS explanations;
DROP TABLE IF EXISTS agent_tool_calls;
DROP TABLE IF EXISTS chat_messages;
DROP TABLE IF EXISTS chat_sessions;

-- +goose Down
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

CREATE TABLE explanations (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        uuid NOT NULL REFERENCES users (id),
    session_id     uuid REFERENCES chat_sessions (id) ON DELETE SET NULL,
    prediction_id  uuid REFERENCES predictions (id),
    decision_id    uuid REFERENCES decisions (id),
    CHECK (prediction_id IS NOT NULL OR decision_id IS NOT NULL),
    body           text NOT NULL,
    evidence       jsonb NOT NULL,
    llm_provider   text NOT NULL,
    llm_model      text NOT NULL,
    prompt_version text NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX explanations_user_created_idx ON explanations (user_id, created_at DESC);
CREATE INDEX explanations_prediction_idx ON explanations (prediction_id);
