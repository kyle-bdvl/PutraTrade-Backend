-- +goose Up
CREATE TABLE action_logs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    correlation_id  UUID NOT NULL,
    occurred_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_type       TEXT NOT NULL CHECK (actor_type IN ('system', 'user', 'agent')),
    actor_id         UUID,
    event_type       TEXT NOT NULL,
    entity_type      TEXT NOT NULL,
    entity_id        UUID,
    summary          TEXT NOT NULL,
    input_snapshot  JSONB NOT NULL DEFAULT '{}',
    output_snapshot JSONB NOT NULL DEFAULT '{}'
);

CREATE INDEX idx_action_logs_entity ON action_logs (entity_type, entity_id, occurred_at DESC);
CREATE INDEX idx_action_logs_occurred ON action_logs (occurred_at DESC, id DESC);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION audit_action_logs_immutable() RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'action_logs is append-only';
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER action_logs_immutable BEFORE UPDATE OR DELETE ON action_logs
    FOR EACH ROW EXECUTE FUNCTION audit_action_logs_immutable();

-- +goose Down
DROP TRIGGER IF EXISTS action_logs_immutable ON action_logs;
DROP FUNCTION IF EXISTS audit_action_logs_immutable();
DROP INDEX IF EXISTS idx_action_logs_occurred;
DROP INDEX IF EXISTS idx_action_logs_entity;
DROP TABLE IF EXISTS action_logs;
