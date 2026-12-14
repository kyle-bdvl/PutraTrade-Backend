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

func TestFixtureProviderDynamicTitlesAndNarrowWindow(t *testing.T) {
	p := FixtureProvider{}

	// Q1 date -> reports 4QFY2024 and Feb 2025.
	toQ1 := time.Date(2025, 2, 20, 0, 0, 0, 0, time.UTC)
	gotQ1, err := p.Fetch(context.Background(), Query{
		Ticker: "1155.KL",
		From:   toQ1.AddDate(0, 0, -14),
		To:     toQ1,
		Limit:  10,
	})
	if err != nil || len(gotQ1) != 2 {
		t.Fatalf("Q1 fetch = %d, %v; want 2, nil", len(gotQ1), err)
	}
	if !strings.Contains(gotQ1[0].Title, "4QFY2024") {
		t.Errorf("Q1 Maybank title = %q, want 4QFY2024", gotQ1[0].Title)
	}
	if !strings.Contains(gotQ1[1].Title, "Feb 2025") {
		t.Errorf("Q1 Bernama title = %q, want Feb 2025", gotQ1[1].Title)
	}

	// Q2 date -> reports 1QFY2026 and May 2026.
	toQ2 := time.Date(2026, 5, 15, 0, 0, 0, 0, time.UTC)
	gotQ2, err := p.Fetch(context.Background(), Query{
		Ticker: "0097.KL",
		From:   toQ2.AddDate(0, 0, -14),
		To:     toQ2,
		Limit:  10,
	})
	if err != nil || len(gotQ2) != 2 {
		t.Fatalf("Q2 fetch = %d, %v; want 2, nil", len(gotQ2), err)
	}
	if !strings.Contains(gotQ2[0].Title, "1QFY2026") {
		t.Errorf("Q2 ViTrox title = %q, want 1QFY2026", gotQ2[0].Title)
	}
	if !strings.Contains(gotQ2[1].Title, "May 2026") {
		t.Errorf("Q2 Bernama title = %q, want May 2026", gotQ2[1].Title)
	}

	// Single-day window (from == to) still returns articles clamped inside [from, to].
	single := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	gotSingle, err := p.Fetch(context.Background(), Query{
		Ticker: "1155.KL",
		From:   single,
		To:     single,
		Limit:  10,
	})
	if err != nil || len(gotSingle) != 2 {
		t.Fatalf("single-day fetch = %d, %v; want 2, nil", len(gotSingle), err)
	}
	for _, a := range gotSingle {
		if a.PublishedAt.Before(single) || a.PublishedAt.After(single) {
			t.Errorf("single-day article PublishedAt = %v, want %v", a.PublishedAt, single)
		}
	}
}
