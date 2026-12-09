-- +goose Up
CREATE TABLE ml_models (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL,                                 -- 'maybank_xgb'
    version text NOT NULL,
    instrument_id uuid NOT NULL REFERENCES instruments (id),
    horizon_days int NOT NULL CHECK (horizon_days > 0),
    classes text[] NOT NULL,                            -- e.g. {UP,DOWN,STILL}. NEVER integer labels.
    confidence_threshold double precision,              -- nullable; the ML server applies its own policy
    target_definition jsonb NOT NULL DEFAULT '{}',
    training_info jsonb NOT NULL DEFAULT '{}',
    evaluation_info jsonb NOT NULL DEFAULT '{}',
    feature_schema_hash text NOT NULL,
    status text NOT NULL DEFAULT 'staging' CHECK (status IN ('staging', 'active', 'retired')),
    registered_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (name, version)
);

-- One active model per (instrument, horizon).
CREATE UNIQUE INDEX ml_models_one_active_per_instrument_horizon
    ON ml_models (instrument_id, horizon_days)
    WHERE status = 'active';

-- +goose Down
DROP TABLE IF EXISTS ml_models;
