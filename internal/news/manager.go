// Package news owns company news context (P3). News is stored and returned
// in its own envelope, separate from ML evidence: a news record never
// carries prediction fields. Search is cache-first: it serves the stored
// window when covered and only fetches from the provider on a cache miss.
package news

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/newsfeed"
	"putra-trade/internal/store"
)

var (
	errInvalidID      = errs.Invalid("id must be a valid UUID")
	errTickerRequired = errs.Invalid("ticker is required")
	errInvalidTicker  = errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$")
	errInvalidRange   = errs.Invalid("to must not be before from")
	errInvalidWindow  = errs.Invalid("news window must not exceed 90 days")
	errInvalidLimit   = errs.Invalid("limit must not be negative")
	errNotFound       = errs.NotFound("news article not found")
	errUnavailable    = errs.Unavailable("news provider unavailable")
)

// tickerPattern matches tradable Bursa tickers, e.g. '1155.KL'. The ^KLSE
// benchmark is never exposed through news routes.
var tickerPattern = regexp.MustCompile(`^[0-9A-Z]{1,8}\.KL$`)

// maxSearchLimit mirrors the gateway's limit bound (SKILL 7.2: limit <= 20).
const maxSearchLimit = 20

// defaultSearchLimit is applied when the caller passes no limit.
const defaultSearchLimit = 10

// maxWindowDays bounds a single search window.
const maxWindowDays = 90

// newsStore is the consumer-side persistence interface used by the manager.
// It is implemented by *store.Store.
type newsStore interface {
	UpsertNewsArticle(ctx context.Context, in store.UpsertNewsArticleInput) (store.NewsArticle, error)
	NewsArticle(ctx context.Context, id uuid.UUID) (store.NewsArticle, error)
	NewsArticles(ctx context.Context, f store.ListNewsFilter) ([]store.NewsArticle, *string, error)
	LinkNewsInstrument(ctx context.Context, articleID uuid.UUID, instrumentID uuid.UUID, matchMethod string) error
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
}

// newsProvider fetches articles from an external provider. It is implemented
// by the adapters in internal/newsfeed (noop by default, [OPEN] #5).
type newsProvider interface {
	Fetch(ctx context.Context, q newsfeed.Query) ([]newsfeed.Article, error)
}

// Config carries the optional news manager settings. A zero Config selects
// the documented defaults.
type Config struct {
	// Now overrides the search clock (tests); default time.Now.
	Now func() time.Time
}

// Manager searches and reads news articles.
type Manager struct {
	store    newsStore
	provider newsProvider
	now      func() time.Time
}

// New returns a new news manager. A nil provider falls back to the noop
// provider, so search serves only what is already cached. A zero Config
// keeps the default clock.
func New(s newsStore, provider newsProvider, cfg Config) *Manager {
	if provider == nil {
		provider = newsfeed.NoopProvider{}
	}
	m := &Manager{
		store:    s,
		provider: provider,
		now:      time.Now,
	}
	if cfg.Now != nil {
		m.now = cfg.Now
	}
	return m
}

// SearchInput is the validated input for a news search. Zero From/To and a
// zero Limit take the defaults documented on Search.
type SearchInput struct {
	Ticker string
	From   time.Time
	To     time.Time
	Limit  int
}

// Search returns news articles for a ticker in a date window. Defaults:
// To = now, From = To - 30 days, Limit = 10 clamped to 20. If only From is
// given, To = From + 30 days (keeping the window anchored at the caller's
// date instead of stretching to now and breaching the 90-day cap). The
// window must be at most 90 days. The cache is checked first: a non-empty cached window
// is returned without calling the provider. On a cache miss the provider is
// fetched under match_method "provider_tag" and the stored window is
// re-listed. A provider failure with a non-empty cache returns the cache; a
// provider failure with an empty cache is Unavailable (the noop
// provider never fails and yields an empty result).
func (m *Manager) Search(ctx context.Context, in SearchInput) ([]store.NewsArticle, error) {
	ticker, from, to, limit, err := m.validateSearch(in)
	if err != nil {
		return nil, err
	}

	instrument, err := m.store.InstrumentByTicker(ctx, ticker)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return nil, fmt.Errorf("find instrument %s: %w: %w", ticker, errNotFound, err)
		}
		return nil, fmt.Errorf("find instrument %s: %w", ticker, err)
	}

	filter := store.ListNewsFilter{
		InstrumentID: instrument.ID,
		From:         &from,
		To:           &to,
		Limit:        int32(limit),
	}
	cached, _, err := m.store.NewsArticles(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list news articles for %s: %w", ticker, err)
	}
	if len(cached) > 0 {
		return cached, nil
	}

	articles, err := m.provider.Fetch(ctx, newsfeed.Query{
		Ticker: ticker,
		From:   from,
		To:     to,
		Limit:  limit,
	})
	if err != nil {
		if len(cached) > 0 {
			return cached, nil
		}
		return nil, fmt.Errorf("fetch news for %s: %w: %w", ticker, errUnavailable, err)
	}

	for _, a := range articles {
		if strings.TrimSpace(a.URL) == "" || strings.TrimSpace(a.Title) == "" || a.PublishedAt.IsZero() {
			continue
		}
		stored, err := m.store.UpsertNewsArticle(ctx, store.UpsertNewsArticleInput{
			Source:      a.Source,
			URL:         a.URL,
			Title:       a.Title,
			Summary:     stringPointer(a.Summary),
			PublishedAt: a.PublishedAt,
			Language:    stringPointer(a.Language),
		})
		if err != nil {
			// Upsert is idempotent on url; a failure for one article must
			// not lose the rest of the fetched window.
			continue
		}
		if err := m.store.LinkNewsInstrument(ctx, stored.ID, instrument.ID, "provider_tag"); err != nil {
			continue
		}
	}

	fresh, _, err := m.store.NewsArticles(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list news articles for %s: %w", ticker, err)
	}
	if fresh == nil {
		fresh = []store.NewsArticle{}
	}
	return fresh, nil
}

// NewsArticle returns one article by id.
func (m *Manager) NewsArticle(ctx context.Context, id uuid.UUID) (store.NewsArticle, error) {
	if id == uuid.Nil {
		return store.NewsArticle{}, errInvalidID
	}
	article, err := m.store.NewsArticle(ctx, id)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return store.NewsArticle{}, fmt.Errorf("get news article %s: %w: %w", id, errNotFound, err)
		}
		return store.NewsArticle{}, fmt.Errorf("get news article %s: %w", id, err)
	}
	return article, nil
}

// validateSearch normalizes the ticker, applies the window/limit defaults
// and enforces the search contract.
func (m *Manager) validateSearch(in SearchInput) (ticker string, from time.Time, to time.Time, limit int, err error) {
	ticker = normalizeTicker(in.Ticker)
	if ticker == "" {
		return "", time.Time{}, time.Time{}, 0, errTickerRequired
	}
	if !tickerPattern.MatchString(ticker) {
		return "", time.Time{}, time.Time{}, 0, errInvalidTicker
	}

	to = in.To
	from = in.From
	if to.IsZero() && from.IsZero() {
		to = m.now()
	}
	if to.IsZero() {
		// Only From given: anchor the window at From instead of stretching
		// it to now (which would breach the 90-day cap for old dates).
		to = from.AddDate(0, 0, 30)
	}
	if from.IsZero() {
		from = to.AddDate(0, 0, -30)
	}
	if to.Before(from) {
		return "", time.Time{}, time.Time{}, 0, errInvalidRange
	}
	if to.Sub(from) > maxWindowDays*24*time.Hour {
		return "", time.Time{}, time.Time{}, 0, errInvalidWindow
	}

	if in.Limit < 0 {
		return "", time.Time{}, time.Time{}, 0, errInvalidLimit
	}
	limit = in.Limit
	if limit == 0 {
		limit = defaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	return ticker, from, to, limit, nil
}

// normalizeTicker trims and uppercases the ticker.
func normalizeTicker(ticker string) string {
	return strings.ToUpper(strings.TrimSpace(ticker))
}

// stringPointer returns nil for an empty string, else a pointer to a copy.
func stringPointer(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}
