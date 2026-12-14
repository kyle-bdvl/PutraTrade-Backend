-- name: GetStockNewsAnalysis :one
SELECT *
FROM stock_news_analyses
WHERE company_key = $1
  AND news_date = $2;

-- name: UpsertStockNewsAnalysis :one
INSERT INTO stock_news_analyses (
    company, company_key, news_date, overall_sentiment, summary, headlines
)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (company_key, news_date) DO UPDATE SET
    company = EXCLUDED.company,
    overall_sentiment = EXCLUDED.overall_sentiment,
    summary = EXCLUDED.summary,
    headlines = EXCLUDED.headlines,
    fetched_at = now()
RETURNING *;
