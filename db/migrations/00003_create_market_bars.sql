-- +goose Up
CREATE TABLE market_bars (
    instrument_id UUID NOT NULL REFERENCES instruments (id),
    trade_date    DATE NOT NULL,
    open          NUMERIC(18,6),
    high          NUMERIC(18,6),
    low           NUMERIC(18,6),
    close         NUMERIC(18,6),
    volume        BIGINT,
    source        TEXT NOT NULL DEFAULT 'yahoo',
    adjusted      BOOLEAN NOT NULL DEFAULT true,
    ingested_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (instrument_id, trade_date)
);

-- +goose Down
DROP TABLE IF EXISTS market_bars;
