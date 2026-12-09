-- +goose Up
CREATE TABLE prediction_shap_values (
    prediction_id uuid NOT NULL REFERENCES predictions (id) ON DELETE CASCADE,
    shap_class text NOT NULL,
    feature_key text NOT NULL,
    shap_value double precision NOT NULL,
    feature_value double precision,
    rank smallint NOT NULL,
    PRIMARY KEY (prediction_id, shap_class, feature_key)
);

-- +goose Down
DROP TABLE IF EXISTS prediction_shap_values;
