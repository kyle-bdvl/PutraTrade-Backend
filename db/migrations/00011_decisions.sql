-- +goose Up
CREATE TABLE decisions (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    prediction_id    uuid NOT NULL REFERENCES predictions (id),
    instrument_id    uuid NOT NULL REFERENCES instruments (id),
    action           text NOT NULL CHECK (action IN ('OPEN', 'CLOSE', 'HOLD', 'NO_ACTION')),
    status           text NOT NULL DEFAULT 'proposed'
        CHECK (status IN ('proposed', 'approved', 'executed', 'skipped', 'rejected')),
    rules_version    text NOT NULL,
    rules_evaluated  jsonb NOT NULL,
    reason_codes     text[] NOT NULL DEFAULT '{}',
    summary          text NOT NULL,
    created_by       text NOT NULL DEFAULT 'system',
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX decisions_prediction_idx ON decisions (prediction_id);
CREATE INDEX decisions_instrument_created_idx ON decisions (instrument_id, created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS decisions_instrument_created_idx;
DROP INDEX IF EXISTS decisions_prediction_idx;
DROP TABLE IF EXISTS decisions;
