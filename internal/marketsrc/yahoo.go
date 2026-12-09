// Package marketsrc fetches OHLCV market bars from a public market-data
// provider. It sits behind instrument.barSource so the provider can change.
package marketsrc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// defaultBaseURL is the Yahoo Finance chart endpoint base.
const defaultBaseURL = "https://query1.finance.yahoo.com"

// Client fetches daily bars from Yahoo Finance.
type Client struct {
	httpClient *http.Client
	baseURL    string
}

// Option configures the market data client.
type Option func(*Client)

// WithHTTPClient overrides the HTTP client (used by tests).
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// WithBaseURL overrides the provider base URL (used by tests).
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		if strings.TrimSpace(baseURL) != "" {
			c.baseURL = strings.TrimRight(baseURL, "/")
		}
	}
}

// New returns a Yahoo Finance market data client.
func New(opts ...Option) *Client {
	c := &Client{
		httpClient: &http.Client{Timeout: 20 * time.Second},
		baseURL:    defaultBaseURL,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// FetchBars downloads daily bars for the ticker in the given date range. The
// returned bars carry no instrument ID; the caller resolves and sets it.
func (c *Client) FetchBars(ctx context.Context, ticker string, from time.Time, to time.Time) ([]store.MarketBar, error) {
	symbol := url.PathEscape(strings.ToUpper(strings.TrimSpace(ticker)))
	if symbol == "" {
		return nil, errs.Invalid("ticker is required")
	}
	if to.Before(from) {
		return nil, errs.Invalid("to date must not be before from date")
	}

	endpoint := fmt.Sprintf(
		"%s/v8/finance/chart/%s?period1=%d&period2=%d&interval=1d&events=div%%2Csplit&includeAdjustedClose=true",
		c.baseURL,
		symbol,
		from.UTC().Unix(),
		to.Add(24*time.Hour).UTC().Unix(),
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errs.Internal("failed to build market data request")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PutraTrade/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, errs.Unavailable("market data provider is unavailable")
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, errs.NotFound("market data symbol %s was not found", ticker)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errs.Unavailable("market data provider returned status %d", resp.StatusCode)
	}

	var payload chartResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, errs.Unavailable("market data provider returned an invalid response")
	}
	return payload.bars(ticker)
}

// chartResponse is the subset of the Yahoo chart JSON used by the adapter.
type chartResponse struct {
	Chart struct {
		Result []struct {
			Timestamp  []int64 `json:"timestamp"`
			Indicators struct {
				Quote []struct {
					Open   []*float64 `json:"open"`
					High   []*float64 `json:"high"`
					Low    []*float64 `json:"low"`
					Close  []*float64 `json:"close"`
					Volume []*int64   `json:"volume"`
				} `json:"quote"`
				AdjClose []struct {
					AdjClose []*float64 `json:"adjclose"`
				} `json:"adjclose"`
			} `json:"indicators"`
		} `json:"result"`
		Error *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}

// bars converts the provider payload into market-bar domain records.
func (p chartResponse) bars(ticker string) ([]store.MarketBar, error) {
	if p.Chart.Error != nil && p.Chart.Error.Code != "" {
		if strings.EqualFold(p.Chart.Error.Code, "Not Found") {
			return nil, errs.NotFound("market data symbol %s was not found", ticker)
		}
		return nil, errs.Unavailable("market data provider rejected the request")
	}
	if len(p.Chart.Result) == 0 {
		return nil, errs.NotFound("market data symbol %s was not found", ticker)
	}

	result := p.Chart.Result[0]
	if len(result.Indicators.Quote) == 0 {
		return nil, errs.Unavailable("market data provider returned no quote data")
	}
	quote := result.Indicators.Quote[0]

	var adjusted []*float64
	if len(result.Indicators.AdjClose) > 0 {
		adjusted = result.Indicators.AdjClose[0].AdjClose
	}

	out := make([]store.MarketBar, 0, len(result.Timestamp))
	for i, timestamp := range result.Timestamp {
		closePrice := valueAt(quote.Close, i)
		if closePrice == nil {
			continue
		}
		bar := store.MarketBar{
			TradeDate: time.Unix(timestamp, 0).UTC(),
			Open:      floatAt(quote.Open, i, *closePrice),
			High:      floatAt(quote.High, i, *closePrice),
			Low:       floatAt(quote.Low, i, *closePrice),
			Close:     *closePrice,
			Volume:    intAt(quote.Volume, i),
			Source:    "yahoo",
			Adjusted:  valueAt(adjusted, i) != nil,
		}
		// Apply the adjusted-close factor (adjclose / close) to the whole
		// OHLC bar, not just Close, so one bar never mixes adjusted and
		// unadjusted prices.
		if adjClose := valueAt(adjusted, i); adjClose != nil && *closePrice != 0 {
			factor := *adjClose / *closePrice
			bar.Open *= factor
			bar.High *= factor
			bar.Low *= factor
			bar.Close = *adjClose
		}
		out = append(out, bar)
	}
	return out, nil
}

// valueAt returns the value at index or nil when the provider omitted it.
func valueAt(values []*float64, index int) *float64 {
	if index < 0 || index >= len(values) {
		return nil
	}
	return values[index]
}

// intAt returns the value at index or nil when the provider omitted it.
func intAt(values []*int64, index int) *int64 {
	if index < 0 || index >= len(values) {
		return nil
	}
	return values[index]
}

// floatAt returns the value at index, falling back to fallback when missing.
func floatAt(values []*float64, index int, fallback float64) float64 {
	if value := valueAt(values, index); value != nil {
		return *value
	}
	return fallback
}
