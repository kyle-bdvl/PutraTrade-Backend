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
