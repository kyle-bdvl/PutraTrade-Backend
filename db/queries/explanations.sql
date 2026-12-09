-- name: CreateExplanation :one
INSERT INTO explanations (
    user_id, session_id, prediction_id, decision_id, body, evidence,
    llm_provider, llm_model, prompt_version
) VALUES (
    @user_id, @session_id, @prediction_id, @decision_id, @body, @evidence,
    @llm_provider, @llm_model, @prompt_version
)
RETURNING *;

-- name: GetExplanation :one
SELECT * FROM explanations
WHERE id = @id
LIMIT 1;

-- name: ListExplanations :many
SELECT * FROM explanations
WHERE user_id = @user_id
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;
