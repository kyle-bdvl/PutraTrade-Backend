package instrument

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// Compile-time check that *store.Store satisfies the instrument manager store
// interface.
var _ instrumentStore = (*store.Store)(nil)

// fakeInstrumentStore is a scripted instrumentStore with fn fields.
type fakeInstrumentStore struct {
	instrument store.Instrument
	upserts    []store.UpsertMarketBarInput
	upsertErr  error
}

func (f *fakeInstrumentStore) ListInstruments(context.Context, store.ListInstrumentsFilter) ([]store.Instrument, error) {
	return []store.Instrument{f.instrument}, nil
}

func (f *fakeInstrumentStore) Instrument(context.Context, uuid.UUID) (store.Instrument, error) {
	return f.instrument, nil
}

func (f *fakeInstrumentStore) InstrumentByTicker(_ context.Context, ticker string) (store.Instrument, error) {
	if ticker == f.instrument.Ticker {
		return f.instrument, nil
	}
	return store.Instrument{}, errs.NotFound("instrument not found")
}

func (f *fakeInstrumentStore) ListMarketBars(context.Context, store.ListMarketBarsFilter) ([]store.MarketBar, error) {
	return nil, nil
}

func (f *fakeInstrumentStore) LatestMarketBar(context.Context, uuid.UUID) (store.MarketBar, error) {
	return store.MarketBar{}, errs.NotFound("no bars")
}

func (f *fakeInstrumentStore) UpsertMarketBar(_ context.Context, in store.UpsertMarketBarInput) error {
	if f.upsertErr != nil {
		return f.upsertErr
	}
	f.upserts = append(f.upserts, in)
	return nil
}

// fakeBarSource is a scripted market-data source.
type fakeBarSource struct {
	bars []store.MarketBar
	err  error
}

func (f fakeBarSource) FetchBars(context.Context, string, time.Time, time.Time) ([]store.MarketBar, error) {
	return f.bars, f.err
}

func TestIngestBarsUpsertsFetchedBars(t *testing.T) {
	instrumentID := uuid.New()
	s := &fakeInstrumentStore{instrument: store.Instrument{ID: instrumentID, Ticker: "1155.KL", Kind: "stock"}}
	src := fakeBarSource{bars: []store.MarketBar{
		{TradeDate: time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local), Open: 10, High: 11, Low: 9, Close: 10.5, Source: "yahoo", Adjusted: true},
		{TradeDate: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC), Open: 10.5, High: 11, Low: 10, Close: 10.8},
	}}
	m := New(s, Config{BarSource: src})

	count, err := m.IngestBars(context.Background(), "1155.kl ", time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("IngestBars() error = %v", err)
	}
	if count != 2 || len(s.upserts) != 2 {
		t.Fatalf("count/upserts = %d/%d, want 2/2", count, len(s.upserts))
	}
	if s.upserts[0].InstrumentID != instrumentID || s.upserts[0].Source != "yahoo" {
		t.Errorf("first upsert = %+v", s.upserts[0])
	}
	if s.upserts[0].TradeDate.Format("2006-01-02 15:04:05Z07:00") != "2026-11-20 00:00:00Z" {
		t.Errorf("trade date must be date-only UTC, got %v", s.upserts[0].TradeDate)
	}
	if s.upserts[1].Source != "yahoo" {
		t.Errorf("empty source must default to yahoo, got %q", s.upserts[1].Source)
	}
}

func TestIngestBarsWithoutSourceIsUnavailable(t *testing.T) {
	s := &fakeInstrumentStore{instrument: store.Instrument{ID: uuid.New(), Ticker: "1155.KL"}}
	m := New(s, Config{})

	_, err := m.IngestBars(context.Background(), "1155.KL", time.Now().AddDate(0, 0, -1), time.Now())
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindUnavailable {
		t.Fatalf("error = %v, want unavailable", err)
	}
}

func TestIngestBarsAllowsBenchmark(t *testing.T) {
	s := &fakeInstrumentStore{instrument: store.Instrument{ID: uuid.New(), Ticker: "^KLSE", Kind: "index"}}
	src := fakeBarSource{bars: []store.MarketBar{
		{TradeDate: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), Close: 1600, Source: "yahoo"},
	}}
	m := New(s, Config{BarSource: src})

	count, err := m.IngestBars(context.Background(), "^KLSE", time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("IngestBars(^KLSE) error = %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
}
