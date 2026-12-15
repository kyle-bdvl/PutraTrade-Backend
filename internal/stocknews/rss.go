package stocknews

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Google indexes the edgeMalaysia for us alreadywaa
// newsBaseURL is a var so tests can point the fetcher at a local server.
var newsBaseURL = "https://news.google.com/rss/search"

var defaultNewsClient = &http.Client{Timeout: 15 * time.Second}

type rssFeed struct {
	Channel struct {
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
			Source  string `xml:"source"`
		} `xml:"item"`
	} `xml:"channel"`
}

// fetchHeadlines is the body of get_stock_news: Google News RSS headlines
// for a company on one exact Malaysia-time calendar day, at most 15.
func fetchHeadlines(ctx context.Context, company string, day time.Time) ([]Headline, error) {
	// Google News' after:/before: operators are day-granular and their
	// boundaries are fuzzy, so widen by a day each side and filter precisely
	// on pubDate below.
	q := fmt.Sprintf(`"%s" after:%s before:%s`, company,
		day.AddDate(0, 0, -1).Format(dateLayout), day.AddDate(0, 0, 2).Format(dateLayout))
	u := newsBaseURL + "?" + url.Values{
		"q": {q}, "hl": {"en-MY"}, "gl": {"MY"}, "ceid": {"MY:en"},
	}.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("create news request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (stocknews-demo)")
	resp, err := defaultNewsClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch news feed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("news feed returned %s", resp.Status)
	}
	var feed rssFeed
	if err := xml.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return nil, fmt.Errorf("parse news feed: %w", err)
	}

	out := []Headline{}
	for _, it := range feed.Channel.Items {
		t, err := time.Parse(time.RFC1123, it.PubDate)
		if err != nil {
			if t, err = time.Parse(time.RFC1123Z, it.PubDate); err != nil {
				continue
			}
		}
		t = t.In(myt)
		if t.Format(dateLayout) != day.Format(dateLayout) { // keep only that exact day
			continue
		}
		out = append(out, Headline{
			Title:     it.Title,
			Source:    it.Source,
			Published: t.Format(time.RFC3339),
			URL:       it.Link,
		})
		if len(out) == maxHeadlines {
			break
		}
	}
	return out, nil
}
