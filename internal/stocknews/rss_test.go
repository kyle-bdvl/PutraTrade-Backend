package stocknews

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFetchHeadlinesKeepsOnlyExactMYTDay(t *testing.T) {
	// Items: on the target day (MYT), previous day (MYT), and 16:30 UTC on
	// the previous UTC day which is already the target day in MYT (+8).
	rss := `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>News</title>` +
		`<item><title>On day MYT</title><link>https://example.com/1</link>` +
		`<pubDate>Mon, 14 Dec 2026 01:00:00 GMT</pubDate><source>The Edge</source></item>` +
		`<item><title>Previous day MYT</title><link>https://example.com/2</link>` +
		`<pubDate>Sun, 13 Dec 2026 01:00:00 GMT</pubDate><source>Bernama</source></item>` +
		`<item><title>Late UTC, on day MYT</title><link>https://example.com/3</link>` +
		`<pubDate>Sun, 13 Dec 2026 20:00:00 GMT</pubDate><source>Star</source></item>` +
		`</channel></rss>`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		if q == "" {
			t.Errorf("missing q param: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(rss))
	}))
	defer srv.Close()

	old := newsBaseURL
	newsBaseURL = srv.URL
	defer func() { newsBaseURL = old }()

	day := time.Date(2026, 12, 14, 0, 0, 0, 0, myt)
	got, err := fetchHeadlines(context.Background(), "Maybank", day)
	if err != nil {
		t.Fatalf("fetchHeadlines: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("headlines = %+v, want items 1 and 3 only", got)
	}
	if got[0].Title != "On day MYT" || got[0].Source != "The Edge" || got[0].Published != "2026-12-14T09:00:00+08:00" {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].URL != "https://example.com/3" {
		t.Errorf("second = %+v, want MYT-shifted item", got[1])
	}
}
