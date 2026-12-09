-- name: CreateActionLog :one
INSERT INTO action_logs (
    correlation_id,
    actor_type,
    actor_id,
    event_type,
    entity_type,
    entity_id,
    summary,
    input_snapshot,
    output_snapshot
) VALUES (
    @correlation_id,
    @actor_type,
    @actor_id,
    @event_type,
    @entity_type,
    @entity_id,
    @summary,
    @input_snapshot,
    @output_snapshot
)
RETURNING *;

-- name: GetActionLog :one
SELECT * FROM action_logs
WHERE id = @id
LIMIT 1;

-- name: ListActionLogs :many
SELECT * FROM action_logs
WHERE (@entity_type::text = '' OR entity_type = @entity_type::text)
  AND (@entity_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR entity_id = @entity_id::uuid)
  AND (@event_type::text = '' OR event_type = @event_type::text)
  AND (@from_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz OR occurred_at >= @from_at::timestamptz)
  AND (@to_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz OR occurred_at <= @to_at::timestamptz)
  AND (
      @cursor_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz
      OR (occurred_at, id) < (@cursor_at::timestamptz, @cursor_id::uuid)
  )
ORDER BY occurred_at DESC, id DESC
LIMIT @row_limit;
