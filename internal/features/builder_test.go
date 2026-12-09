package features

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// fakeBarReader serves ticker and benchmark bars from memory.
type fakeBarReader struct {
	bars map[uuid.UUID][]store.MarketBar
	ids  map[string]uuid.UUID
}

func (f fakeBarReader) InstrumentByTicker(_ context.Context, ticker string) (store.Instrument, error) {
	if id, ok := f.ids[ticker]; ok {
		return store.Instrument{ID: id, Ticker: ticker}, nil
	}
	return store.Instrument{}, errs.NotFound("instrument not found")
}

func (f fakeBarReader) ListMarketBars(_ context.Context, in store.ListMarketBarsFilter) ([]store.MarketBar, error) {
	out := []store.MarketBar{}
	for _, b := range f.bars[in.InstrumentID] {
		if !b.TradeDate.Before(in.From) && !b.TradeDate.After(in.To) {
			out = append(out, b)
		}
	}
	return out, nil
}

func makeBars(id uuid.UUID, start time.Time, closes []float64) []store.MarketBar {
	out := make([]store.MarketBar, 0, len(closes))
	for i, c := range closes {
		d := start.AddDate(0, 0, i)
		out = append(out, store.MarketBar{
			InstrumentID: id,
			TradeDate:    d,
			Open:         c,
			High:         c,
			Low:          c,
			Close:        c,
		})
	}
	return out
}

func TestBuildSortsBarsAndComputesFeatures(t *testing.T) {
	tickerID, benchID := uuid.New(), uuid.New()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	closes := make([]float64, 30)
	for i := range closes {
		closes[i] = 100 + float64(i) // 100..129
	}
	tickerBars := makeBars(tickerID, start, closes)
	// Reverse so the builder must sort by trade date itself.
	for i, j := 0, len(tickerBars)-1; i < j; i, j = i+1, j-1 {
		tickerBars[i], tickerBars[j] = tickerBars[j], tickerBars[i]
	}

	benchCloses := make([]float64, 30)
	for i := range benchCloses {
		benchCloses[i] = 1000 // flat benchmark
	}
	benchBars := makeBars(benchID, start, benchCloses)

	b := New(fakeBarReader{
		ids:  map[string]uuid.UUID{"1155.KL": tickerID, "^KLSE": benchID},
		bars: map[uuid.UUID][]store.MarketBar{tickerID: tickerBars, benchID: benchBars},
	})

	asOf := start.AddDate(0, 0, 29)
	feats, err := b.Build(context.Background(), "maybank_xgb", "1155.KL", asOf, []string{"sma_20", "price_to_sma20", "relative_strength_klci"})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if len(feats) != 3 {
		t.Fatalf("feats = %d, want 3", len(feats))
	}
	// sma_20 = mean(110..129) = 119.5
	if math.Abs(feats[0].Value-119.5) > 1e-9 {
		t.Errorf("sma_20 = %f, want 119.5", feats[0].Value)
	}
	// maybank price_to_sma20 = 129/119.5 - 1
	wantRatio := 129.0/119.5 - 1
	if math.Abs(feats[1].Value-wantRatio) > 1e-9 {
		t.Errorf("price_to_sma20 = %f, want %f", feats[1].Value, wantRatio)
	}
	// relative strength = (129/109 - 1) - (flat benchmark 0)
	wantRS := 129.0/109.0 - 1
	if math.Abs(feats[2].Value-wantRS) > 1e-9 {
		t.Errorf("relative_strength_klci = %f, want %f", feats[2].Value, wantRS)
	}
}
