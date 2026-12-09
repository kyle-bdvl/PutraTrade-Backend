-- +goose Up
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

-- +goose Down
DROP INDEX IF EXISTS explanations_prediction_idx;
DROP INDEX IF EXISTS explanations_user_created_idx;
DROP TABLE IF EXISTS explanations;
