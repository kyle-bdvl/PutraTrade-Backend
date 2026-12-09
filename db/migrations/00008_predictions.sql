-- +goose Up
CREATE TABLE predictions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    instrument_id uuid NOT NULL REFERENCES instruments (id),
    model_id uuid NOT NULL REFERENCES ml_models (id),
    as_of_date date NOT NULL,
    horizon_days int NOT NULL,
    predicted_class text NOT NULL,
    raw_top_class text,
    probabilities jsonb NOT NULL,
    confidence_threshold_applied double precision,
    features jsonb NOT NULL,
    ml_metadata jsonb NOT NULL DEFAULT '{}',
    shap_class text,
    shap_base_value double precision,
    source text NOT NULL CHECK (source IN ('api', 'scheduler')),
    requested_by uuid REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (model_id, as_of_date)
);

CREATE INDEX predictions_instrument_as_of_idx ON predictions (instrument_id, as_of_date DESC);

-- +goose Down
DROP TABLE IF EXISTS predictions;
