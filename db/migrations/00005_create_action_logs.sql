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

-- Append-only enforcement via rules instead of a PL/pgSQL trigger function.
-- The function body contained internal semicolons, so it needed goose's
-- StatementBegin/StatementEnd wrapping and was misparsed as a syntax error
-- by plain SQL tooling that splits statements on semicolons. Rules rewrite
-- UPDATE/DELETE on action_logs to no-ops (0 rows affected, rows intact);
-- note this silently ignores the attempt rather than raising an exception.
CREATE RULE action_logs_no_update AS ON UPDATE TO action_logs DO INSTEAD NOTHING;
CREATE RULE action_logs_no_delete AS ON DELETE TO action_logs DO INSTEAD NOTHING;

-- +goose Down
DROP RULE IF EXISTS action_logs_no_delete ON action_logs;
DROP RULE IF EXISTS action_logs_no_update ON action_logs;
DROP INDEX IF EXISTS idx_action_logs_occurred;
DROP INDEX IF EXISTS idx_action_logs_entity;
DROP TABLE IF EXISTS action_logs;
