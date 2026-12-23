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

// TestBuildModelFeaturesGoldenValues builds the exact 12-feature lists of the
// Maybank and ViTrox models and checks the Maybank values against goldens
// computed with the Python `ta` library (plus pandas rolling/ewm semantics)
// on the identical synthetic series:
//
//	ticker closes[i] = 100 + 0.7i + 3*sin(i),          i = 0..79
//	^KLSE  closes[i] = 1600 + 1.3i + 12*sin(0.9i + 1), i = 0..79
//	ticker volume[i] = 10000 + 137i + 211*(i%7)
//
// Tolerances: 1e-6 absolute for SMA/return/MACD/ADX/volume features, which
// replicate the ta/pandas formulas exactly. RSI features use 0.1 absolute:
// the pre-existing rsi() seeds Wilder averages with the mean of the first 14
// changes, whereas ta seeds its ewm(alpha=1/14, adjust=False) at 0, so the
// two differ by ~0.01-0.04 RSI points on this series (observed diffs are
// logged below). ADX matches ta to ~1e-13 on this series.
func TestBuildModelFeaturesGoldenValues(t *testing.T) {
	tickerID, benchID := uuid.New(), uuid.New()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const n = 80

	tickerCloses := make([]float64, n)
	benchCloses := make([]float64, n)
	for i := range tickerCloses {
		f := float64(i)
		tickerCloses[i] = 100 + 0.7*f + 3*math.Sin(f)
		benchCloses[i] = 1600 + 1.3*f + 12*math.Sin(0.9*f+1)
	}
	tickerBars := makeBars(tickerID, start, tickerCloses)
	for i := range tickerBars {
		volume := int64(10000 + 137*i + 211*(i%7))
		tickerBars[i].Volume = &volume
	}
	benchBars := makeBars(benchID, start, benchCloses)

	b := New(fakeBarReader{
		ids:  map[string]uuid.UUID{"1155.KL": tickerID, "0097.KL": tickerID, "^KLSE": benchID},
		bars: map[uuid.UUID][]store.MarketBar{tickerID: tickerBars, benchID: benchBars},
	})
	asOf := start.AddDate(0, 0, n-1)

	maybankNames := []string{
		"rsi_14", "macd_diff", "price_to_sma20", "sma20_to_sma50", "adx_14",
		"ret_std_10", "volume_sma_ratio", "klci_price_to_sma20", "klci_macd_diff",
		"klci_ret_std_10", "maybank_vs_klci_ret_5d", "maybank_vs_klci_rsi_diff",
	}
	vitroxNames := []string{
		"rsi_14", "macd_diff", "price_to_sma20", "sma20_to_sma50", "adx_14",
		"ret_std_10", "volume_sma_ratio", "klci_price_to_sma20", "klci_macd_diff",
		"klci_ret_std_10", "vitrox_vs_klci_ret_5d", "vitrox_vs_klci_rsi_diff",
	}

	maybank, err := b.Build(context.Background(), "maybank_xgb", "1155.KL", asOf, maybankNames)
	if err != nil {
		t.Fatalf("Build(maybank) error = %v", err)
	}
	vitrox, err := b.Build(context.Background(), "vitrox_xgb", "0097.KL", asOf, vitroxNames)
	if err != nil {
		t.Fatalf("Build(vitrox) error = %v", err)
	}
	if len(maybank) != len(maybankNames) || len(vitrox) != len(vitroxNames) {
		t.Fatalf("len(maybank) = %d, len(vitrox) = %d, want %d each", len(maybank), len(vitrox), len(maybankNames))
	}
	for i := range maybankNames {
		if maybank[i].Name != maybankNames[i] {
			t.Errorf("maybank[%d].Name = %q, want %q", i, maybank[i].Name, maybankNames[i])
		}
		if vitrox[i].Name != vitroxNames[i] {
			t.Errorf("vitrox[%d].Name = %q, want %q", i, vitrox[i].Name, vitroxNames[i])
		}
		// The first ten keys are shared and the *_vs_klci_* formulas only
		// depend on the suffix, so both models must agree exactly here. In
		// particular price_to_sma20 proves the ViTrox ATR special case is gone.
		if math.Abs(vitrox[i].Value-maybank[i].Value) > 1e-12 {
			t.Errorf("[%d] %s: vitrox = %f, maybank = %f, want equal", i, maybankNames[i], vitrox[i].Value, maybank[i].Value)
		}
	}

	// Golden last values from ta/pandas on the series above.
	want := []float64{
		65.50697691383704,    // rsi_14 (ta RSIIndicator)
		0.05476506950465598,  // macd_diff (ta MACD histogram)
		0.03621860070057226,  // price_to_sma20
		0.07542717604567728,  // sma20_to_sma50
		37.28288507225749,    // adx_14 (ta ADXIndicator)
		0.014575320879120345, // ret_std_10 (pandas rolling std, ddof=1)
		0.05410702324542904,  // volume_sma_ratio
		0.008190478617482011, // klci_price_to_sma20
		0.7848036228782469,   // klci_macd_diff
		0.004463496917885167, // klci_ret_std_10
		0.004475511609978833, // maybank_vs_klci_ret_5d
		5.12554317160452,     // maybank_vs_klci_rsi_diff (ta ticker RSI - ta benchmark RSI)
	}
	for i, w := range want {
		tol := 1e-6
		if maybankNames[i] == "rsi_14" || maybankNames[i] == "maybank_vs_klci_rsi_diff" {
			tol = 0.1
		}
		diff := math.Abs(maybank[i].Value - w)
		t.Logf("%s: got %.12f want %.12f diff %.3g (tol %.3g)", maybankNames[i], maybank[i].Value, w, diff, tol)
		if diff > tol {
			t.Errorf("%s = %f, want %f (diff %g > tol %g)", maybankNames[i], maybank[i].Value, w, diff, tol)
		}
	}
}
