-- +goose Up
-- Cache for the get_stock_news agent endpoint: one sentiment analysis per
-- (company, calendar day, Malaysia time). A hit skips the LLM entirely.
CREATE TABLE stock_news_analyses (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    company           text NOT NULL,
    company_key       text NOT NULL,
    news_date         date NOT NULL,
    overall_sentiment text NOT NULL CHECK (overall_sentiment IN ('positive', 'neutral', 'negative')),
    summary           text NOT NULL DEFAULT '',
    headlines         jsonb NOT NULL DEFAULT '[]',
    fetched_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (company_key, news_date)
);

-- +goose Down
DROP TABLE IF EXISTS stock_news_analyses;
