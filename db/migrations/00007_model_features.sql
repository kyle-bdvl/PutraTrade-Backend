-- +goose Up
CREATE TABLE model_features (
    model_id uuid NOT NULL REFERENCES ml_models (id) ON DELETE CASCADE,
    feature_key text NOT NULL,                          -- e.g. 'price_to_sma20'
    ordinal int NOT NULL,                               -- expected feature order
    display_name text NOT NULL,
    category text NOT NULL,
    formula text NOT NULL,
    glossary_key text REFERENCES glossary_terms (key),
    PRIMARY KEY (model_id, feature_key),
    UNIQUE (model_id, ordinal)
);

-- +goose Down
DROP TABLE IF EXISTS model_features;
