-- name: UpsertMarketBar :exec
INSERT INTO market_bars (instrument_id, trade_date, open, high, low, close, volume, source, adjusted)
VALUES (@instrument_id, @trade_date, @open, @high, @low, @close, @volume, @source, @adjusted)
ON CONFLICT (instrument_id, trade_date) DO UPDATE SET
    open = EXCLUDED.open,
    high = EXCLUDED.high,
    low = EXCLUDED.low,
    close = EXCLUDED.close,
    volume = EXCLUDED.volume,
    source = EXCLUDED.source,
    adjusted = EXCLUDED.adjusted,
    ingested_at = now();

-- name: ListMarketBars :many
SELECT * FROM market_bars
WHERE instrument_id = @instrument_id
  AND trade_date BETWEEN @from_date AND @to_date
ORDER BY trade_date;

-- name: GetLatestMarketBar :one
SELECT * FROM market_bars
WHERE instrument_id = @instrument_id
ORDER BY trade_date DESC
LIMIT 1;
