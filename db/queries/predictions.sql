-- name: CreatePrediction :one
INSERT INTO predictions (
    instrument_id,
    model_id,
    as_of_date,
    horizon_days,
    predicted_class,
    raw_top_class,
    probabilities,
    confidence_threshold_applied,
    features,
    ml_metadata,
    shap_class,
    shap_base_value,
    source,
    requested_by
) VALUES (
    @instrument_id,
    @model_id,
    @as_of_date,
    @horizon_days,
    @predicted_class,
    @raw_top_class,
    @probabilities,
    @confidence_threshold_applied,
    @features,
    @ml_metadata,
    @shap_class,
    @shap_base_value,
    @source,
    @requested_by
)
RETURNING *;

-- name: GetPrediction :one
SELECT * FROM predictions
WHERE id = @id
LIMIT 1;

-- name: GetPredictionByModelAndDate :one
SELECT * FROM predictions
WHERE model_id = @model_id
  AND as_of_date = @as_of_date
LIMIT 1;

-- name: ListPredictions :many
SELECT p.* FROM predictions p
JOIN instruments i ON i.id = p.instrument_id
WHERE (@ticker::text = '' OR i.ticker = @ticker::text)
  AND (@from_date::date = '0001-01-01'::date OR p.as_of_date >= @from_date::date)
  AND (@to_date::date = '0001-01-01'::date OR p.as_of_date <= @to_date::date)
  AND (
      @cursor_at::date = '0001-01-01'::date
      OR (p.as_of_date, p.id) < (@cursor_at::date, @cursor_id::uuid)
  )
ORDER BY p.as_of_date DESC, p.id DESC
LIMIT @row_limit;

-- name: GetLatestPredictionForInstrument :one
SELECT * FROM predictions
WHERE instrument_id = @instrument_id
ORDER BY as_of_date DESC, created_at DESC
LIMIT 1;

-- name: CreateShapValue :exec
INSERT INTO prediction_shap_values (
    prediction_id,
    shap_class,
    feature_key,
    shap_value,
    feature_value,
    rank
) VALUES (
    @prediction_id,
    @shap_class,
    @feature_key,
    @shap_value,
    @feature_value,
    @rank
);

-- name: ListShapValues :many
SELECT * FROM prediction_shap_values
WHERE prediction_id = @prediction_id
ORDER BY rank ASC, abs(shap_value) DESC;
