-- name: CreateDecision :one
INSERT INTO decisions (
    prediction_id,
    instrument_id,
    action,
    status,
    rules_version,
    rules_evaluated,
    reason_codes,
    summary,
    created_by
) VALUES (
    @prediction_id,
    @instrument_id,
    @action,
    @status,
    @rules_version,
    @rules_evaluated,
    @reason_codes,
    @summary,
    @created_by
)
RETURNING *;

-- name: GetDecision :one
SELECT * FROM decisions
WHERE id = @id
LIMIT 1;

-- name: ListDecisions :many
SELECT * FROM decisions
WHERE (@instrument_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR instrument_id = @instrument_id::uuid)
  AND (@status::text = '' OR status = @status::text)
  AND (@from_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz OR created_at >= @from_at::timestamptz)
  AND (@to_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz OR created_at <= @to_at::timestamptz)
  AND (
      @cursor_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz
      OR (created_at, id) < (@cursor_at::timestamptz, @cursor_id::uuid)
  )
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: ListDecisionsByPrediction :many
SELECT * FROM decisions
WHERE prediction_id = @prediction_id
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: UpdateDecisionStatus :execrows
UPDATE decisions
SET status = @status
WHERE id = @id;
