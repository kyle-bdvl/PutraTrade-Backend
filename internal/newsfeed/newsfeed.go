// Package newsfeed holds the news provider types and adapters behind the
// news manager's consumer-side interface ([OPEN] #5: provider undecided).
// No adapter here makes external HTTP calls or uses an API key: the noop
// provider is the default and the fixture provider serves canned articles
// for tests/demo.
package newsfeed

import (
	"context"
	"fmt"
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

// fixtureArticle builds one canned article relative to the window end, clamped
// to [from, to] so narrow (including single-day) windows still receive articles.
func fixtureArticle(from, to time.Time, daysAgo int, source, url, title, summary string) Article {
	pub := to.AddDate(0, 0, -daysAgo)
	if !from.IsZero() && pub.Before(from) {
		pub = from
	}
	return Article{
		Source:      source,
		URL:         url,
		Title:       title,
		Summary:     summary,
		PublishedAt: pub,
		Language:    "en",
	}
}

// previousQuarter returns the most recently completed fiscal quarter relative
// to t (e.g. Q1 2026 -> "4Q", "fourth-quarter", 2025; Q4 2026 -> "3Q",
// "third-quarter", 2026).
func previousQuarter(t time.Time) (short string, long string, year int) {
	switch (t.Month() - 1) / 3 {
	case 0: // Jan-Mar -> 4Q of previous year
		return "4Q", "fourth-quarter", t.Year() - 1
	case 1: // Apr-Jun -> 1Q of current year
		return "1Q", "first-quarter", t.Year()
	case 2: // Jul-Sep -> 2Q of current year
		return "2Q", "second-quarter", t.Year()
	default: // Oct-Dec -> 3Q of current year
		return "3Q", "third-quarter", t.Year()
	}
}

// Fetch returns the canned articles matching the ticker and window. Titles,
// summaries, and publication timestamps are dynamically derived from the
// requested date window so the news context aligns with the user's date.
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

	pub1 := to.AddDate(0, 0, -1)
	if pub1.Before(from) {
		pub1 = from
	}
	q1Short, q1Long, fy1 := previousQuarter(pub1)

	pub2 := to.AddDate(0, 0, -2)
	if pub2.Before(from) {
		pub2 = from
	}
	q2Short, _, fy2 := previousQuarter(pub2)

	pub3 := to.AddDate(0, 0, -3)
	if pub3.Before(from) {
		pub3 = from
	}

	// Keywords are matched against the ticker and its code before the dot
	// (e.g. "1155.KL" and "1155").
	candidates := []Article{
		fixtureArticle(from, to, 1, "The Edge Malaysia",
			"https://theedgemalaysia.com/node/794135",
			fmt.Sprintf("Maybank (1155.KL) grows %sFY%d net profit by 5.7%%, declares 33 sen dividend", q1Short, fy1),
			fmt.Sprintf("Malayan Banking Bhd (1155.KL) reported a 5.7%% increase in %s %d net profit on %s and declared a 33 sen dividend per share.", q1Long, fy1, pub1.Format("2 Jan 2006"))),

		fixtureArticle(from, to, 2, "The Edge Malaysia",
			"https://theedgemalaysia.com/node/824707",
			fmt.Sprintf("ViTrox (0097.KL) posts best %sFY%d quarter since listing as volume surges, sees bright outlook", q2Short, fy2),
			fmt.Sprintf("ViTrox (0097.KL) reported record quarterly performance for %sFY%d on %s, with net profit rising to RM118.6 million amid strong semiconductor and AI infrastructure demand.", q2Short, fy2, pub2.Format("2 Jan 2006"))),

		fixtureArticle(from, to, 3, "Bernama",
			"https://bernama.com/en/news.php?id=2553927",
			fmt.Sprintf("Banking Stocks Lift Bursa Malaysia Ahead Of BNM's %s OPR Decision", pub3.Format("Jan 2006")),
			fmt.Sprintf("Malaysian banking stocks including Maybank (1155.KL) gained on %s ahead of Bank Negara Malaysia's %s overnight policy rate announcement; ViTrox (0097.KL) also rose.", pub3.Format("2 Jan 2006"), pub3.Format("January 2006"))),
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
