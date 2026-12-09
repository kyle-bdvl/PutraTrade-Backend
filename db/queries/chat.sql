-- name: CreateChatSession :one
INSERT INTO chat_sessions (user_id, title, instrument_id)
VALUES (@user_id, @title, @instrument_id)
RETURNING *;

-- name: GetChatSession :one
SELECT * FROM chat_sessions
WHERE id = @id
LIMIT 1;

-- name: ListChatSessions :many
SELECT * FROM chat_sessions
WHERE user_id = @user_id
ORDER BY updated_at DESC, id DESC
LIMIT @row_limit;

-- name: DeleteChatSession :exec
DELETE FROM chat_sessions
WHERE id = @id;

-- name: CreateChatMessage :one
INSERT INTO chat_messages (
    session_id, seq, role, content, tool_calls, tool_call_id,
    llm_provider, llm_model, prompt_version, input_tokens, output_tokens
) VALUES (
    @session_id, @seq, @role, @content, @tool_calls, @tool_call_id,
    @llm_provider, @llm_model, @prompt_version, @input_tokens, @output_tokens
)
RETURNING *;

-- name: ListChatMessages :many
SELECT * FROM chat_messages
WHERE session_id = @session_id
ORDER BY seq ASC;

-- name: NextMessageSeq :one
SELECT COALESCE(MAX(seq), 0) + 1 AS next_seq
FROM chat_messages
WHERE session_id = @session_id;

-- name: LockChatSession :exec
SELECT pg_advisory_xact_lock(hashtext(@session_id::text));
