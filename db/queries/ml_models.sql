-- name: CreateModel :one
INSERT INTO ml_models (
    name,
    version,
    instrument_id,
    horizon_days,
    classes,
    confidence_threshold,
    target_definition,
    training_info,
    evaluation_info,
    feature_schema_hash,
    status
) VALUES (
    @name,
    @version,
    @instrument_id,
    @horizon_days,
    @classes,
    @confidence_threshold,
    @target_definition,
    @training_info,
    @evaluation_info,
    @feature_schema_hash,
    'staging'
)
ON CONFLICT (name, version) DO UPDATE SET
    instrument_id = EXCLUDED.instrument_id,
    horizon_days = EXCLUDED.horizon_days,
    classes = EXCLUDED.classes,
    confidence_threshold = EXCLUDED.confidence_threshold,
    target_definition = EXCLUDED.target_definition,
    training_info = EXCLUDED.training_info,
    evaluation_info = EXCLUDED.evaluation_info,
    feature_schema_hash = EXCLUDED.feature_schema_hash
RETURNING *;

-- name: GetModel :one
SELECT * FROM ml_models
WHERE id = @id
LIMIT 1;

-- name: ListModels :many
SELECT * FROM ml_models
WHERE (sqlc.arg(status)::text = '' OR status = sqlc.arg(status)::text)
ORDER BY name, version;

-- name: GetActiveModelForInstrument :one
SELECT * FROM ml_models
WHERE instrument_id = @instrument_id
  AND status = 'active'
  AND (sqlc.narg(horizon_days)::int IS NULL OR horizon_days = sqlc.narg(horizon_days)::int)
ORDER BY registered_at DESC
LIMIT 1;

-- name: SetModelStatus :exec
UPDATE ml_models
SET status = @status
WHERE id = @id;

-- name: RetireActiveModels :exec
UPDATE ml_models
SET status = 'retired'
WHERE instrument_id = @instrument_id
  AND horizon_days = @horizon_days
  AND status = 'active'
  AND id <> @id;

-- name: DeleteModelFeatures :exec
DELETE FROM model_features
WHERE model_id = @model_id;

-- name: CreateModelFeature :exec
INSERT INTO model_features (
    model_id,
    feature_key,
    ordinal,
    display_name,
    category,
    formula,
    glossary_key
) VALUES (
    @model_id,
    @feature_key,
    @ordinal,
    @display_name,
    @category,
    @formula,
    @glossary_key
);

-- name: ListModelFeatures :many
SELECT * FROM model_features
WHERE model_id = @model_id
ORDER BY ordinal;
