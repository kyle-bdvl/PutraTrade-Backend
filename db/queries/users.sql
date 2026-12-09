-- name: CreateUser :one
INSERT INTO users (email, password_hash, display_name, experience_level, role)
VALUES (@email, @password_hash, @display_name, @experience_level, @role)
RETURNING *;

-- name: GetUserByID :one
SELECT * FROM users
WHERE id = @id
LIMIT 1;

-- name: GetUserByEmail :one
SELECT * FROM users
WHERE lower(email) = lower(@email)
LIMIT 1;
