// Package newsfeed holds the news provider types and adapters behind the
// news manager's consumer-side interface ([OPEN] #5: provider undecided).
// No adapter here makes external HTTP calls or uses an API key: the noop
// provider is the default and the fixture provider serves canned articles
// for tests/demo.
package newsfeed

import (
	"context"
	"strings"
	"time"

	"putra-trade/internal/config"
)

// Query is a provider-agnostic news fetch request.
type Query struct {
	Ticker string
	From   time.Time
	To     time.Time
	Limit  int
}

// Article is a provider-agnostic news article. Only titles, summaries and
// URLs are carried, never full article bodies (SKILL 3.5).
type Article struct {
	Source      string
	URL         string
	Title       string
	Summary     string
	PublishedAt time.Time
	Language    string
}

// Provider fetches news articles for a query. It is implemented by the
// adapters in this package and consumed through the news manager's
// unexported newsProvider interface.
type Provider interface {
	Fetch(ctx context.Context, q Query) ([]Article, error)
}

// New returns the provider selected by cfg.Provider ("fixture" or "noop").
// Unknown or empty providers fall back to the noop provider, which is the
// [OPEN] #5 default. cfg.APIKey is unused by any adapter in v1.
func New(cfg config.NewsConfig) Provider {
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "fixture":
		return FixtureProvider{}
	default:
		return NoopProvider{}
	}
}

// NoopProvider is the default provider: it returns no articles and never
// fails, so news search degrades to whatever is already cached.
type NoopProvider struct{}

// Fetch always returns an empty slice.
func (NoopProvider) Fetch(context.Context, Query) ([]Article, error) {
	return []Article{}, nil
}

// FixtureProvider serves deterministic canned articles for tests/demo. Its
// published times are offsets from the query's To (or now), so results land
// inside the requested window. Articles are filtered by ticker keyword,
// window and limit.
type FixtureProvider struct{}

// fixtureArticle builds one canned article relative to the window end.
func fixtureArticle(to time.Time, daysAgo int, source, url, title, summary string) Article {
	return Article{
		Source:      source,
		URL:         url,
		Title:       title,
		Summary:     summary,
		PublishedAt: to.AddDate(0, 0, -daysAgo),
		Language:    "en",
	}
}

// Fetch returns the canned articles matching the ticker and window.
func (FixtureProvider) Fetch(_ context.Context, q Query) ([]Article, error) {
	to := q.To
	if to.IsZero() {
		to = time.Now()
	}
	from := q.From
	if from.IsZero() {
		from = to.AddDate(0, 0, -30)
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}

	// Keywords are matched against the ticker and its code before the dot
	// (e.g. "1155.KL" and "1155").
	candidates := []Article{
		fixtureArticle(to, 1, "fixture",
			"https://fixture.putratrade.local/news/maybank-1155-dividend",
			"Maybank (1155.KL) maintains dividend payout",
			"Maybank (1155.KL) reiterated its dividend policy ahead of the next results announcement."),
		fixtureArticle(to, 2, "fixture",
			"https://fixture.putratrade.local/news/vitrox-0097-results",
			"ViTrox (0097.KL) reports quarterly results",
			"ViTrox (0097.KL) published its latest quarterly results for investors."),
		fixtureArticle(to, 3, "fixture",
			"https://fixture.putratrade.local/news/bursa-market-update",
			"Bursa Malaysia market update: banking and technology stocks in focus",
			"Market participants in Kuala Lumpur watched Maybank (1155.KL) and ViTrox (0097.KL) shares during the session."),
	}

	ticker := strings.ToUpper(strings.TrimSpace(q.Ticker))
	code := ticker
	if i := strings.Index(ticker, "."); i > 0 {
		code = ticker[:i]
	}

	out := make([]Article, 0, len(candidates))
	for _, a := range candidates {
		if a.PublishedAt.Before(from) || a.PublishedAt.After(to) {
			continue
		}
		haystack := strings.ToUpper(a.Title + " " + a.Summary)
		if ticker != "" && !strings.Contains(haystack, ticker) && (code == "" || !strings.Contains(haystack, code)) {
			continue
		}
		out = append(out, a)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
