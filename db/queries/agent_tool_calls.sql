-- name: CreateToolCall :one
INSERT INTO agent_tool_calls (
    session_id,
    message_id,
    tool_name,
    arguments,
    status,
    error_kind,
    result,
    evidence_refs,
    duration_ms
) VALUES (
    @session_id,
    @message_id,
    @tool_name,
    @arguments,
    @status,
    @error_kind,
    @result,
    @evidence_refs,
    @duration_ms
)
RETURNING *;

-- name: ListToolCallsBySession :many
SELECT * FROM agent_tool_calls
WHERE session_id = @session_id
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;
