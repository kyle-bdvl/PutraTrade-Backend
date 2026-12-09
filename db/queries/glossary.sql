-- name: ListGlossaryTerms :many
SELECT * FROM glossary_terms
ORDER BY key;

-- name: GetGlossaryTerm :one
SELECT * FROM glossary_terms
WHERE key = @key
LIMIT 1;
