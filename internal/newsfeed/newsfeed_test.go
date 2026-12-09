package newsfeed

import (
	"context"
	"strings"
	"testing"
	"time"

	"putra-trade/internal/config"
)

var _ Provider = NoopProvider{}
var _ Provider = FixtureProvider{}

func testWindow() (from, to time.Time) {
	to = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	return to.AddDate(0, 0, -30), to
}

func TestNoopProviderReturnsEmpty(t *testing.T) {
	from, to := testWindow()
	got, err := NoopProvider{}.Fetch(context.Background(), Query{Ticker: "1155.KL", From: from, To: to, Limit: 10})
	if err != nil {
		t.Fatalf("Fetch error = %v, want nil", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("Fetch = %v, want empty non-nil slice", got)
	}
}

func TestFixtureProviderFiltersByTickerWindowAndLimit(t *testing.T) {
	from, to := testWindow()
	p := FixtureProvider{}

	got, err := p.Fetch(context.Background(), Query{Ticker: "1155.KL", From: from, To: to, Limit: 10})
	if err != nil {
		t.Fatalf("Fetch error = %v, want nil", err)
	}
	if len(got) != 2 {
		t.Fatalf("Maybank articles = %d, want 2 (maybank + market update): %+v", len(got), got)
	}
	for _, a := range got {
		if !strings.Contains(strings.ToUpper(a.Title+" "+a.Summary), "1155") {
			t.Errorf("article not about 1155: %+v", a)
		}
		if a.PublishedAt.Before(from) || a.PublishedAt.After(to) {
			t.Errorf("article outside window: %+v", a)
		}
	}

	got, err = p.Fetch(context.Background(), Query{Ticker: "0097.KL", From: from, To: to, Limit: 1})
	if err != nil {
		t.Fatalf("Fetch error = %v, want nil", err)
	}
	if len(got) != 1 {
		t.Errorf("limit=1 articles = %d, want 1", len(got))
	}

	// An unknown ticker matches no canned article.
	got, err = p.Fetch(context.Background(), Query{
		Ticker: "6742.KL",
		From:   from,
		To:     to,
		Limit:  10,
	})
	if err != nil {
		t.Fatalf("Fetch error = %v, want nil", err)
	}
	if len(got) != 0 {
		t.Errorf("unknown-ticker articles = %d, want 0", len(got))
	}
}

func TestNewProviderSwitch(t *testing.T) {
	from, to := testWindow()
	q := Query{Ticker: "1155.KL", From: from, To: to, Limit: 10}

	fixture := New(config.NewsConfig{Provider: "fixture"})
	got, err := fixture.Fetch(context.Background(), q)
	if err != nil || len(got) == 0 {
		t.Errorf("fixture provider = %v, %v; want articles, nil", got, err)
	}

	for _, name := range []string{"noop", "", "unknown-provider"} {
		got, err := New(config.NewsConfig{Provider: name}).Fetch(context.Background(), q)
		if err != nil || len(got) != 0 {
			t.Errorf("provider %q = %v, %v; want empty, nil", name, got, err)
		}
	}
}
