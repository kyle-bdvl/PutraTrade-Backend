-- +goose Up
CREATE TABLE news_articles (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source       text NOT NULL,
    url          text NOT NULL UNIQUE,
    title        text NOT NULL,
    summary      text,
    published_at timestamptz NOT NULL,
    language     text,
    fetched_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX news_articles_published_at_idx ON news_articles (published_at DESC);

CREATE TABLE news_article_instruments (
    article_id    uuid NOT NULL REFERENCES news_articles (id) ON DELETE CASCADE,
    instrument_id uuid NOT NULL REFERENCES instruments (id),
    match_method  text NOT NULL CHECK (match_method IN ('provider_tag', 'keyword', 'manual')),
    PRIMARY KEY (article_id, instrument_id)
);

-- +goose Down
DROP TABLE IF EXISTS news_article_instruments;
DROP INDEX IF EXISTS news_articles_published_at_idx;
DROP TABLE IF EXISTS news_articles;
