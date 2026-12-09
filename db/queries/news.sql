-- name: UpsertNewsArticle :one
INSERT INTO news_articles (
    source,
    url,
    title,
    summary,
    published_at,
    language
) VALUES (
    @source,
    @url,
    @title,
    @summary,
    @published_at,
    @language
)
ON CONFLICT (url) DO UPDATE SET
    source = EXCLUDED.source,
    title = EXCLUDED.title,
    summary = EXCLUDED.summary,
    published_at = EXCLUDED.published_at,
    language = EXCLUDED.language
RETURNING *;

-- name: LinkNewsInstrument :exec
INSERT INTO news_article_instruments (
    article_id,
    instrument_id,
    match_method
) VALUES (
    @article_id,
    @instrument_id,
    @match_method
)
ON CONFLICT DO NOTHING;

-- name: ListNews :many
SELECT a.* FROM news_articles a
WHERE (@instrument_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR EXISTS (
    SELECT 1 FROM news_article_instruments nai
    WHERE nai.article_id = a.id AND nai.instrument_id = @instrument_id::uuid
))
  AND (@from_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz OR a.published_at >= @from_at::timestamptz)
  AND (@to_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz OR a.published_at <= @to_at::timestamptz)
  AND (
      @cursor_at::timestamptz = '0001-01-01 00:00:00+00'::timestamptz
      OR (a.published_at, a.id) < (@cursor_at::timestamptz, @cursor_id::uuid)
  )
ORDER BY a.published_at DESC, a.id DESC
LIMIT @row_limit;

-- name: GetNewsArticle :one
SELECT * FROM news_articles
WHERE id = @id
LIMIT 1;

-- name: ListNewsInstrumentIDs :many
SELECT article_id, instrument_id FROM news_article_instruments
WHERE article_id = ANY(@article_ids::uuid[])
ORDER BY article_id, instrument_id;
