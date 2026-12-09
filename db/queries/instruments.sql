-- name: ListInstruments :many
SELECT * FROM instruments
WHERE (kind = @kind OR kind = '') AND is_active = @active
ORDER BY ticker;

-- name: GetInstrument :one
SELECT * FROM instruments
WHERE id = @id
LIMIT 1;

-- name: GetInstrumentByTicker :one
SELECT * FROM instruments
WHERE ticker = @ticker
LIMIT 1;
