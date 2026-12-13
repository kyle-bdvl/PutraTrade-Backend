package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store/database"
)

// NewsArticle is the app-facing news record (P3: news only, never ML
// evidence). InstrumentIDs are the instruments the article is linked to.
type NewsArticle struct {
	ID            uuid.UUID
	Source        string
	URL           string
	Title         string
	Summary       *string
	PublishedAt   time.Time
	Language      *string
	FetchedAt     time.Time
	InstrumentIDs []uuid.UUID
}

// ListNewsFilter narrows the news list query. A nil InstrumentID and nil
// From/To impose no bound. Cursor is a keyset position on (published_at, id).
type ListNewsFilter struct {
	InstrumentID uuid.UUID
	From         *time.Time
	To           *time.Time
	Cursor       *Cursor
	Limit        int32
}

// UpsertNewsArticleInput is the input for the UpsertNewsArticle write
// mutation, keyed by url. There is no audit row for news (SKILL 4.2 lists
// only prediction/decision/explanation/model), so this write is standalone.
type UpsertNewsArticleInput struct {
	Source      string
	URL         string
	Title       string
	Summary     *string
	PublishedAt time.Time
	Language    *string
}

// validNewsMatchMethods is the news_article_instruments.match_method CHECK set.
var validNewsMatchMethods = map[string]struct{}{
	"provider_tag": {}, "keyword": {}, "manual": {},
}

// newsArticleRecord converts the sqlc model into the app-facing domain.
// InstrumentIDs start empty and are attached by attachNewsInstrumentIDs.
func newsArticleRecord(a database.NewsArticle) NewsArticle {
	return NewsArticle{
		ID:            a.ID,
		Source:        a.Source,
		URL:           a.Url,
		Title:         a.Title,
		Summary:       a.Summary,
		PublishedAt:   a.PublishedAt,
		Language:      a.Language,
		FetchedAt:     a.FetchedAt,
		InstrumentIDs: []uuid.UUID{},
	}
}

// UpsertNewsArticle inserts an article, or returns the existing row when the
// url is already present (ON CONFLICT (url) DO UPDATE SET url = EXCLUDED.url).
func (s *Store) UpsertNewsArticle(ctx context.Context, in UpsertNewsArticleInput) (NewsArticle, error) {
	row, err := s.queries.UpsertNewsArticle(ctx, database.UpsertNewsArticleParams{
		Source:      in.Source,
		Url:         in.URL,
		Title:       in.Title,
		Summary:     in.Summary,
		PublishedAt: in.PublishedAt,
		Language:    in.Language,
	})
	if err != nil {
		return NewsArticle{}, s.MapError(err)
	}
	return newsArticleRecord(row), nil
}

// NewsArticle returns one article by id, with its linked instrument ids.
// Store getters carry no "Get" prefix.
func (s *Store) NewsArticle(ctx context.Context, id uuid.UUID) (NewsArticle, error) {
	row, err := s.queries.GetNewsArticle(ctx, id)
	if err != nil {
		return NewsArticle{}, s.MapError(err)
	}
	out := []NewsArticle{newsArticleRecord(row)}
	if err := s.attachNewsInstrumentIDs(ctx, out); err != nil {
		return NewsArticle{}, err
	}
	return out[0], nil
}

// NewsArticles returns a keyset-paginated article list ordered by
// (published_at, id) descending, plus the next cursor when more rows exist.
// Each article carries its linked instrument ids.
func (s *Store) NewsArticles(ctx context.Context, f ListNewsFilter) ([]NewsArticle, *string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	params := database.ListNewsParams{
		InstrumentID: f.InstrumentID,
		FromAt:       time.Time{},
		ToAt:         time.Time{},
		CursorAt:     time.Time{},
		RowLimit:     limit + 1,
	}
	if f.From != nil {
		params.FromAt = *f.From
	}
	if f.To != nil {
		params.ToAt = *f.To
	}
	if f.Cursor != nil {
		params.CursorAt = f.Cursor.At
		params.CursorID = f.Cursor.ID
	}
	rows, err := s.queries.ListNews(ctx, params)
	if err != nil {
		return nil, nil, s.MapError(err)
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		c := encodePredictionCursor(Cursor{At: last.PublishedAt, ID: last.ID})
		next = &c
	}
	out := make([]NewsArticle, 0, len(rows))
	for _, r := range rows {
		out = append(out, newsArticleRecord(r))
	}
	if err := s.attachNewsInstrumentIDs(ctx, out); err != nil {
		return nil, nil, err
	}
	return out, next, nil
}

// LinkNewsInstrument links an article to an instrument. Re-linking the same
// pair is a no-op (ON CONFLICT DO NOTHING).
func (s *Store) LinkNewsInstrument(ctx context.Context, articleID uuid.UUID, instrumentID uuid.UUID, matchMethod string) error {
	if _, ok := validNewsMatchMethods[matchMethod]; !ok {
		return errs.Invalid(fmt.Sprintf("invalid match_method %q", matchMethod))
	}
	err := s.queries.LinkNewsInstrument(ctx, database.LinkNewsInstrumentParams{
		ArticleID:    articleID,
		InstrumentID: instrumentID,
		MatchMethod:  matchMethod,
	})
	if err != nil {
		return s.MapError(err)
	}
	return nil
}

// attachNewsInstrumentIDs fills InstrumentIDs for every article in one query.
func (s *Store) attachNewsInstrumentIDs(ctx context.Context, articles []NewsArticle) error {
	if len(articles) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(articles))
	for _, a := range articles {
		ids = append(ids, a.ID)
	}
	links, err := s.queries.ListNewsInstrumentIDs(ctx, ids)
	if err != nil {
		return s.MapError(err)
	}
	byArticle := make(map[uuid.UUID][]uuid.UUID, len(articles))
	for _, l := range links {
		byArticle[l.ArticleID] = append(byArticle[l.ArticleID], l.InstrumentID)
	}
	for i := range articles {
		if linked, ok := byArticle[articles[i].ID]; ok {
			articles[i].InstrumentIDs = linked
		}
		if articles[i].InstrumentIDs == nil {
			articles[i].InstrumentIDs = []uuid.UUID{}
		}
	}
	return nil
}
