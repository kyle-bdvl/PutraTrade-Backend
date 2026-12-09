-- name: CreateUser :one
INSERT INTO users (email, password_hash, display_name, experience_level, role)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = @id
LIMIT 1;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE lower(email) = lower(@email)
LIMIT 1;
