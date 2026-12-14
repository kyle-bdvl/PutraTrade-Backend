package news

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/newsfeed"
	"putra-trade/internal/store"
)

var _ newsStore = (*store.Store)(nil)
var _ newsProvider = newsfeed.NoopProvider{}

func hasKind(err error, kind errs.Kind) bool {
	classified, ok := errs.Classified(err)
	return ok && classified.Kind == kind
}

// mockStore is a scripted newsStore with fn fields backed by an in-memory
// article list, so upserted articles show up on the re-list.
type mockStore struct {
	byTickerFn func(ctx context.Context, ticker string) (store.Instrument, error)
	listFn     func(ctx context.Context, f store.ListNewsFilter) ([]store.NewsArticle, *string, error)
	articleFn  func(ctx context.Context, id uuid.UUID) (store.NewsArticle, error)
	upsertFn   func(ctx context.Context, in store.UpsertNewsArticleInput) (store.NewsArticle, error)

	instrument store.Instrument
	articles   []store.NewsArticle
	upserts    []store.UpsertNewsArticleInput
	links      []mockLink
	lastFilter store.ListNewsFilter
	listCalls  int
}

type mockLink struct {
	articleID    uuid.UUID
	instrumentID uuid.UUID
	method       string
}

func (s *mockStore) InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error) {
	if s.byTickerFn != nil {
		return s.byTickerFn(ctx, ticker)
	}
	if s.instrument.ID == uuid.Nil {
		s.instrument = store.Instrument{ID: uuid.New(), Ticker: ticker, Kind: "stock"}
	}
	return s.instrument, nil
}

func (s *mockStore) NewsArticles(ctx context.Context, f store.ListNewsFilter) ([]store.NewsArticle, *string, error) {
	s.listCalls++
	s.lastFilter = f
	if s.listFn != nil {
		return s.listFn(ctx, f)
	}
	out := make([]store.NewsArticle, 0, len(s.articles))
	for _, a := range s.articles {
		if a.PublishedAt.Before(*f.From) || a.PublishedAt.After(*f.To) {
			continue
		}
		out = append(out, a)
		if f.Limit > 0 && int32(len(out)) >= f.Limit {
			break
		}
	}
	return out, nil, nil
}

func (s *mockStore) UpsertNewsArticle(ctx context.Context, in store.UpsertNewsArticleInput) (store.NewsArticle, error) {
	s.upserts = append(s.upserts, in)
	if s.upsertFn != nil {
		return s.upsertFn(ctx, in)
	}
	for _, a := range s.articles {
		if a.URL == in.URL {
			return a, nil
		}
	}
	a := store.NewsArticle{
		ID:            uuid.New(),
		Source:        in.Source,
		URL:           in.URL,
		Title:         in.Title,
		Summary:       in.Summary,
		PublishedAt:   in.PublishedAt,
		Language:      in.Language,
		FetchedAt:     fixedNow(),
		InstrumentIDs: []uuid.UUID{},
	}
	s.articles = append(s.articles, a)
	return a, nil
}

func (s *mockStore) LinkNewsInstrument(_ context.Context, articleID uuid.UUID, instrumentID uuid.UUID, method string) error {
	s.links = append(s.links, mockLink{articleID: articleID, instrumentID: instrumentID, method: method})
	for i := range s.articles {
		if s.articles[i].ID == articleID {
			s.articles[i].InstrumentIDs = append(s.articles[i].InstrumentIDs, instrumentID)
		}
	}
	return nil
}

func (s *mockStore) NewsArticle(ctx context.Context, id uuid.UUID) (store.NewsArticle, error) {
	if s.articleFn != nil {
		return s.articleFn(ctx, id)
	}
	for _, a := range s.articles {
		if a.ID == id {
			return a, nil
		}
	}
	return store.NewsArticle{}, errs.NotFound("news article not found")
}

// mockProvider is a scripted news provider.
type mockProvider struct {
	fn    func(ctx context.Context, q newsfeed.Query) ([]newsfeed.Article, error)
	calls int
	last  newsfeed.Query
}

func (p *mockProvider) Fetch(ctx context.Context, q newsfeed.Query) ([]newsfeed.Article, error) {
	p.calls++
	p.last = q
	if p.fn != nil {
		return p.fn(ctx, q)
	}
	return []newsfeed.Article{}, nil
}

func fixedNow() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }

func cachedArticle(published time.Time) store.NewsArticle {
	summary := "cached summary"
	return store.NewsArticle{
		ID:            uuid.New(),
		Source:        "cached",
		URL:           "https://example.test/cached",
		Title:         "Cached Maybank headline",
		Summary:       &summary,
		PublishedAt:   published,
		InstrumentIDs: []uuid.UUID{},
	}
}

func TestSearchCacheHitSkipsProvider(t *testing.T) {
	s := &mockStore{articles: []store.NewsArticle{cachedArticle(fixedNow().AddDate(0, 0, -1))}}
	p := &mockProvider{fn: func(context.Context, newsfeed.Query) ([]newsfeed.Article, error) {
		return nil, errors.New("provider must not be called")
	}}
	m := New(s, p, Config{Now: fixedNow})

	got, err := m.Search(context.Background(), SearchInput{Ticker: "1155.KL"})
	if err != nil {
		t.Fatalf("Search error = %v, want nil", err)
	}
	if len(got) != 1 || got[0].URL != "https://example.test/cached" {
		t.Errorf("Search = %+v, want the cached article", got)
	}
	if p.calls != 0 {
		t.Errorf("provider calls = %d, want 0 on cache hit", p.calls)
	}
	// Defaults: To = now, From = To - 30d, Limit = 10.
	if !s.lastFilter.To.Equal(fixedNow()) || !s.lastFilter.From.Equal(fixedNow().AddDate(0, 0, -30)) {
		t.Errorf("filter window = [%v, %v], want defaults around fixed now", s.lastFilter.From, s.lastFilter.To)
	}
	if s.lastFilter.Limit != 10 {
		t.Errorf("filter limit = %d, want default 10", s.lastFilter.Limit)
	}
}

// TestSearchOnlyFromDefaultsToFromPlus30 pins the dynamic window: with only
// From given (e.g. back in 2023), To defaults to From+30d rather than now,
// which would breach the 90-day window cap.
func TestSearchOnlyFromDefaultsToFromPlus30(t *testing.T) {
	s := &mockStore{}
	p := &mockProvider{fn: func(context.Context, newsfeed.Query) ([]newsfeed.Article, error) {
		return nil, nil
	}}
	m := New(s, p, Config{Now: fixedNow})

	from := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := m.Search(context.Background(), SearchInput{Ticker: "1155.KL", From: from}); err != nil {
		t.Fatalf("Search error = %v, want nil", err)
	}
	wantTo := from.AddDate(0, 0, 30)
	if !p.last.From.Equal(from) || !p.last.To.Equal(wantTo) {
		t.Errorf("provider window = [%v, %v], want [%v, %v]", p.last.From, p.last.To, from, wantTo)
	}
	if s.lastFilter.From == nil || s.lastFilter.To == nil || !s.lastFilter.From.Equal(from) || !s.lastFilter.To.Equal(wantTo) {
		t.Errorf("filter window = [%v, %v], want [%v, %v]", s.lastFilter.From, s.lastFilter.To, from, wantTo)
	}
}

func TestSearchCacheMissFetchesLinksAndRelists(t *testing.T) {
	s := &mockStore{}
	published := fixedNow().AddDate(0, 0, -2)
	p := &mockProvider{fn: func(context.Context, newsfeed.Query) ([]newsfeed.Article, error) {
		return []newsfeed.Article{
			{Source: "provider", URL: "https://example.test/a", Title: "A", Summary: "sa", PublishedAt: published, Language: "en"},
			{Source: "provider", URL: "https://example.test/b", Title: "B", PublishedAt: published.AddDate(0, 0, -1)},
			// Invalid rows are skipped, not upserted.
			{Source: "provider", URL: "", Title: "no url", PublishedAt: published},
		}, nil
	}}
	m := New(s, p, Config{Now: fixedNow})

	got, err := m.Search(context.Background(), SearchInput{Ticker: "1155.KL", Limit: 5})
	if err != nil {
		t.Fatalf("Search error = %v, want nil", err)
	}
	if len(got) != 2 {
		t.Fatalf("Search = %d articles, want 2 re-listed: %+v", len(got), got)
	}
	if p.calls != 1 {
		t.Errorf("provider calls = %d, want 1", p.calls)
	}
	if p.last.Ticker != "1155.KL" || p.last.Limit != 5 || !p.last.To.Equal(fixedNow()) {
		t.Errorf("provider query = %+v, want ticker/window/limit defaults", p.last)
	}
	if len(s.upserts) != 2 {
		t.Fatalf("upserts = %d, want 2 valid articles", len(s.upserts))
	}
	if s.upserts[0].Summary == nil || *s.upserts[0].Summary != "sa" || s.upserts[0].Language == nil || *s.upserts[0].Language != "en" {
		t.Errorf("upsert[0] = %+v, want summary/language pointers", s.upserts[0])
	}
	if s.upserts[1].Summary != nil || s.upserts[1].Language != nil {
		t.Errorf("upsert[1] = %+v, want nil summary/language for empty provider fields", s.upserts[1])
	}
	if len(s.links) != 2 {
		t.Fatalf("links = %d, want 2", len(s.links))
	}
	for _, l := range s.links {
		if l.method != "provider_tag" || l.instrumentID != s.instrument.ID {
			t.Errorf("link = %+v, want provider_tag to the resolved instrument", l)
		}
	}
	if s.listCalls != 2 {
		t.Errorf("list calls = %d, want cache check + re-list", s.listCalls)
	}
}

func TestSearchProviderDownWithCacheReturnsCache(t *testing.T) {
	article := cachedArticle(fixedNow().AddDate(0, 0, -1))
	s := &mockStore{articles: []store.NewsArticle{article}}
	p := &mockProvider{fn: func(context.Context, newsfeed.Query) ([]newsfeed.Article, error) {
		return nil, errors.New("provider down")
	}}
	m := New(s, p, Config{Now: fixedNow})

	got, err := m.Search(context.Background(), SearchInput{Ticker: "1155.KL"})
	if err != nil {
		t.Fatalf("Search error = %v, want nil (cache served)", err)
	}
	if len(got) != 1 || got[0].ID != article.ID {
		t.Errorf("Search = %+v, want cached article", got)
	}
}

func TestSearchProviderDownEmptyCacheIsUnavailable(t *testing.T) {
	s := &mockStore{}
	p := &mockProvider{fn: func(context.Context, newsfeed.Query) ([]newsfeed.Article, error) {
		return nil, errors.New("provider down")
	}}
	m := New(s, p, Config{Now: fixedNow})

	_, err := m.Search(context.Background(), SearchInput{Ticker: "1155.KL"})
	if !hasKind(err, errs.KindUnavailable) {
		t.Errorf("Search error = %v, want Unavailable", err)
	}
}

func TestSearchNoopProviderReturnsEmpty(t *testing.T) {
	m := New(&mockStore{}, newsfeed.NoopProvider{}, Config{Now: fixedNow})

	got, err := m.Search(context.Background(), SearchInput{Ticker: "1155.KL"})
	if err != nil {
		t.Fatalf("Search error = %v, want nil", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("Search = %v, want empty non-nil slice", got)
	}
}

func TestSearchClampsLimitTo20(t *testing.T) {
	s := &mockStore{}
	p := &mockProvider{}
	m := New(s, p, Config{Now: fixedNow})

	if _, err := m.Search(context.Background(), SearchInput{Ticker: "1155.KL", Limit: 100}); err != nil {
		t.Fatalf("Search error = %v, want nil", err)
	}
	if p.last.Limit != 20 {
		t.Errorf("provider limit = %d, want clamp to 20", p.last.Limit)
	}
	if s.lastFilter.Limit != 20 {
		t.Errorf("filter limit = %d, want 20", s.lastFilter.Limit)
	}
}

func TestSearchValidation(t *testing.T) {
	m := New(&mockStore{}, &mockProvider{}, Config{Now: fixedNow})
	tooWideTo := fixedNow()
	tests := []struct {
		name string
		in   SearchInput
	}{
		{name: "empty ticker", in: SearchInput{}},
		{name: "benchmark rejected", in: SearchInput{Ticker: "^KLSE"}},
		{name: "missing suffix", in: SearchInput{Ticker: "1155"}},
		{name: "lowercase ticker normalized, bad window rejected", in: SearchInput{Ticker: "1155.kl", From: fixedNow(), To: fixedNow().AddDate(0, 0, -1)}},
		{name: "to before from", in: SearchInput{Ticker: "1155.KL", From: fixedNow(), To: fixedNow().AddDate(0, 0, -1)}},
		{name: "window over 90 days", in: SearchInput{Ticker: "1155.KL", From: tooWideTo.AddDate(0, 0, -91), To: tooWideTo}},
		{name: "negative limit", in: SearchInput{Ticker: "1155.KL", Limit: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := m.Search(context.Background(), tt.in); !hasKind(err, errs.KindInvalid) {
				t.Errorf("Search error = %v, want Invalid", err)
			}
		})
	}
}

func TestSearchInstrumentNotFoundPassthrough(t *testing.T) {
	s := &mockStore{byTickerFn: func(context.Context, string) (store.Instrument, error) {
		return store.Instrument{}, errs.NotFound("instrument not found")
	}}
	m := New(s, &mockProvider{}, Config{Now: fixedNow})

	if _, err := m.Search(context.Background(), SearchInput{Ticker: "9999.KL"}); !hasKind(err, errs.KindNotFound) {
		t.Errorf("Search error = %v, want NotFound", err)
	}
}

func TestNewsArticlePassthrough(t *testing.T) {
	article := cachedArticle(fixedNow())
	s := &mockStore{articles: []store.NewsArticle{article}}
	m := New(s, &mockProvider{}, Config{Now: fixedNow})

	got, err := m.NewsArticle(context.Background(), article.ID)
	if err != nil || got.ID != article.ID {
		t.Errorf("NewsArticle = %+v, %v; want the stored article", got, err)
	}
	if _, err := m.NewsArticle(context.Background(), uuid.New()); !hasKind(err, errs.KindNotFound) {
		t.Errorf("missing NewsArticle error = %v, want NotFound", err)
	}
	if _, err := m.NewsArticle(context.Background(), uuid.Nil); !hasKind(err, errs.KindInvalid) {
		t.Errorf("nil NewsArticle error = %v, want Invalid", err)
	}
}
