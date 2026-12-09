package instrument

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// instrumentStore is the consumer-side persistence interface used by the
// instrument manager. It is implemented by *store.Store.
type instrumentStore interface {
	ListInstruments(ctx context.Context, in store.ListInstrumentsFilter) ([]store.Instrument, error)
	Instrument(ctx context.Context, id uuid.UUID) (store.Instrument, error)
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
	ListMarketBars(ctx context.Context, in store.ListMarketBarsFilter) ([]store.MarketBar, error)
	LatestMarketBar(ctx context.Context, instrumentID uuid.UUID) (store.MarketBar, error)
	UpsertMarketBar(ctx context.Context, in store.UpsertMarketBarInput) error
}

// barSource is the optional consumer-side market data source used to fetch
// raw bars for ingestion. It backs the optional IngestBars flow.
type barSource interface {
	FetchBars(ctx context.Context, ticker string, from time.Time, to time.Time) ([]store.MarketBar, error)
}

// Option configures optional instrument manager collaborators.
type Option func(*Manager)

// WithBarSource sets the market-data source used by IngestBars. Without it,
// IngestBars returns errs.Unavailable and read paths are unaffected.
func WithBarSource(source barSource) Option {
	return func(m *Manager) {
		if source != nil {
			m.bars = source
		}
	}
}

// Manager resolves instruments and market bars for the API layer.
type Manager struct {
	instruments instrumentStore
	bars        barSource
}

// New returns a new instrument manager backed by the given store.
func New(s instrumentStore, opts ...Option) *Manager {
	m := &Manager{
		instruments: s,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// ListInstruments returns instruments filtered by kind and active flag.
func (m *Manager) ListInstruments(ctx context.Context, in store.ListInstrumentsFilter) ([]store.Instrument, error) {
	return m.instruments.ListInstruments(ctx, in)
}

// InstrumentByTicker resolves an instrument by ticker, normalizing the input
// (trim + uppercase). The ^KLSE benchmark (kind=index) is not exposed through
// public stock endpoints.
func (m *Manager) InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error) {
	normalized := strings.ToUpper(strings.TrimSpace(ticker))
	instrument, err := m.instruments.InstrumentByTicker(ctx, normalized)
	if err != nil {
		return store.Instrument{}, err
	}
	return instrument, nil
}

// BarsInRange returns the OHLCV bars of an instrument within the date range.
func (m *Manager) BarsInRange(ctx context.Context, ticker string, from time.Time, to time.Time) ([]store.MarketBar, error) {
	instrument, err := m.InstrumentByTicker(ctx, ticker)
	if err != nil {
		return nil, err
	}
	if instrument.Kind == "index" {
		return nil, errs.Forbidden("benchmark instruments are not available via ticker routes")
	}
	if to.Before(from) {
		return nil, errs.Invalid("to date must not be before from date")
	}

	bars, err := m.instruments.ListMarketBars(ctx, store.ListMarketBarsFilter{
		InstrumentID: instrument.ID,
		From:         from,
		To:           to,
	})
	if err != nil {
		return nil, err
	}
	return bars, nil
}

// IngestBars fetches OHLCV bars for the instrument from the configured
// barSource and upserts them idempotently on (instrument_id, trade_date).
// Unlike the public read paths it also accepts the ^KLSE benchmark, because
// feature building needs benchmark bars. It returns the number ingested.
func (m *Manager) IngestBars(ctx context.Context, ticker string, from time.Time, to time.Time) (int, error) {
	normalized := strings.ToUpper(strings.TrimSpace(ticker))
	if normalized == "" {
		return 0, errs.Invalid("ticker is required")
	}
	if to.Before(from) {
		return 0, errs.Invalid("to date must not be before from date")
	}
	if m.bars == nil {
		return 0, errs.Unavailable("market data source is not configured")
	}

	instrument, err := m.instruments.InstrumentByTicker(ctx, normalized)
	if err != nil {
		return 0, err
	}

	fetched, err := m.bars.FetchBars(ctx, normalized, from, to)
	if err != nil {
		return 0, err
	}

	count := 0
	for _, bar := range fetched {
		source := bar.Source
		if source == "" {
			source = "yahoo"
		}
		if err := m.instruments.UpsertMarketBar(ctx, store.UpsertMarketBarInput{
			InstrumentID: instrument.ID,
			TradeDate:    dateOnly(bar.TradeDate),
			Open:         bar.Open,
			High:         bar.High,
			Low:          bar.Low,
			Close:        bar.Close,
			Volume:       bar.Volume,
			Source:       source,
			Adjusted:     bar.Adjusted,
		}); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// dateOnly returns the UTC midnight of the given day.
func dateOnly(value time.Time) time.Time {
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// LatestMarketBar returns the most recent bar for the instrument resolved by
// ticker. The ^KLSE benchmark (kind=index) is not exposed via public endpoints.
func (m *Manager) LatestMarketBar(ctx context.Context, ticker string) (store.MarketBar, error) {
	instrument, err := m.InstrumentByTicker(ctx, ticker)
	if err != nil {
		return store.MarketBar{}, err
	}
	if instrument.Kind == "index" {
		return store.MarketBar{}, errs.Forbidden("benchmark instruments are not available via ticker routes")
	}
	bar, err := m.instruments.LatestMarketBar(ctx, instrument.ID)
	if err != nil {
		return store.MarketBar{}, err
	}
	return bar, nil
}
