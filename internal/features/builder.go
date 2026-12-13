// Package features computes the engineered model features from stored market
// bars. The Python ML server rejects raw OHLCV, so every prediction request
// carries NamedFeatures produced here, in exactly the order of the model's
// registered feature names.
package features

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"putra-trade/internal/errs"
	"putra-trade/internal/mlclient"
	"putra-trade/internal/store"
)

// benchmarkTicker is the index used by relative-strength features.
const benchmarkTicker = "^KLSE"

// calendarLookbackDays is wide enough to cover a 52-week (252 trading day)
// window without having to model exchange holidays.
const calendarLookbackDays = 420

// barReader is the consumer-side market-bar source used by the builder. It is
// implemented by *store.Store.
type barReader interface {
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
	ListMarketBars(ctx context.Context, in store.ListMarketBarsFilter) ([]store.MarketBar, error)
}

// Builder computes named features from stored market bars.
type Builder struct {
	bars barReader
}

// New returns a new feature builder backed by the given bar reader.
func New(bars barReader) *Builder {
	return &Builder{bars: bars}
}

// Build returns the requested features in the same order as featureNames. The
// modelName selects the per-model formula variant (the same feature key can be
// defined differently by different models).
func (b *Builder) Build(ctx context.Context, modelName string, ticker string, asOf time.Time, featureNames []string) ([]mlclient.Feature, error) {
	if len(featureNames) == 0 {
		return nil, errs.Invalid("model has no feature names")
	}

	ticker = strings.ToUpper(strings.TrimSpace(ticker))
	if ticker == "" {
		return nil, errs.Invalid("ticker is required")
	}

	asOf = dateOnly(asOf)
	from := asOf.AddDate(0, 0, -calendarLookbackDays)

	instrument, err := b.bars.InstrumentByTicker(ctx, ticker)
	if err != nil {
		return nil, err
	}

	bars, err := b.bars.ListMarketBars(ctx, store.ListMarketBarsFilter{
		InstrumentID: instrument.ID,
		From:         from,
		To:           asOf,
	})
	if err != nil {
		return nil, err
	}
	bars = barsUpTo(bars, asOf)
	sortBars(bars)
	if len(bars) == 0 {
		return nil, errs.Unavailable(fmt.Sprintf("no market bars are available for %s", ticker))
	}

	var benchmark []store.MarketBar
	if needsBenchmark(featureNames) {
		benchmark, err = b.benchmarkBars(ctx, from, asOf)
		if err != nil {
			return nil, err
		}
	}

	out := make([]mlclient.Feature, 0, len(featureNames))
	for _, name := range featureNames {
		value, err := computeFeature(modelName, name, bars, benchmark)
		if err != nil {
			return nil, err
		}
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, errs.Internal(fmt.Sprintf("feature %s computed a non-finite value", name))
		}
		out = append(out, mlclient.Feature{Name: name, Value: value})
	}
	return out, nil
}

// benchmarkBars loads the ^KLSE bars used by relative-strength features.
func (b *Builder) benchmarkBars(ctx context.Context, from time.Time, asOf time.Time) ([]store.MarketBar, error) {
	benchmark, err := b.bars.InstrumentByTicker(ctx, benchmarkTicker)
	if err != nil {
		if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindNotFound {
			return nil, fmt.Errorf("%w: %w", errs.Unavailable("benchmark market data is not available"), err)
		}
		return nil, err
	}

	bars, err := b.bars.ListMarketBars(ctx, store.ListMarketBarsFilter{
		InstrumentID: benchmark.ID,
		From:         from,
		To:           asOf,
	})
	if err != nil {
		return nil, err
	}
	bars = barsUpTo(bars, asOf)
	sortBars(bars)
	if len(bars) == 0 {
		return nil, errs.Unavailable("benchmark market data is not available")
	}
	return bars, nil
}

// needsBenchmark reports whether any requested feature needs ^KLSE bars.
func needsBenchmark(featureNames []string) bool {
	for _, name := range featureNames {
		if strings.ToLower(strings.TrimSpace(name)) == "relative_strength_klci" {
			return true
		}
	}
	return false
}

// computeFeature dispatches one feature key to its formula.
func computeFeature(modelName string, rawName string, bars []store.MarketBar, benchmark []store.MarketBar) (float64, error) {
	name := strings.ToLower(strings.TrimSpace(rawName))
	closes := closeSeries(bars)

	switch name {
	case "sma_20":
		return sma(closes, 20)
	case "rsi_14":
		return rsi(closes, 14)
	case "macd":
		return macd(closes)
	case "atr_14":
		return atr(bars, 14)
	case "adx_14":
		return adx(bars, 14)
	case "volatility_20":
		return volatility(closes, 20)
	case "volume_ratio":
		return volumeRatio(bars, 20)
	case "high_52_week_distance":
		return high52WeekDistance(bars)
	case "price_to_sma20":
		return priceToSMA20(modelName, bars)
	case "relative_strength_klci":
		return relativeStrength(bars, benchmark, 20)
	default:
		return 0, errs.Invalid(fmt.Sprintf("feature %s is not supported by the feature builder", rawName))
	}
}

// priceToSMA20 applies the per-model definition of the same feature key.
func priceToSMA20(modelName string, bars []store.MarketBar) (float64, error) {
	closes := closeSeries(bars)
	mean, err := sma(closes, 20)
	if err != nil {
		return 0, err
	}
	closePrice := closes[len(closes)-1]

	if strings.Contains(strings.ToLower(modelName), "vitrox") {
		atrValue, err := atr(bars, 14)
		if err != nil {
			return 0, err
		}
		return (closePrice - mean) / (atrValue + 1e-8), nil
	}
	return closePrice/mean - 1, nil
}

// sma returns the mean of the last period values.
func sma(values []float64, period int) (float64, error) {
	if len(values) < period {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period))
	}
	sum := 0.0
	for _, value := range values[len(values)-period:] {
		sum += value
	}
	return sum / float64(period), nil
}

// rsi computes Wilder's Relative Strength Index over the given period.
func rsi(closes []float64, period int) (float64, error) {
	if len(closes) < period+1 {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period+1))
	}

	gain := 0.0
	loss := 0.0
	for i := 1; i <= period; i++ {
		change := closes[i] - closes[i-1]
		if change >= 0 {
			gain += change
		} else {
			loss -= change
		}
	}
	avgGain := gain / float64(period)
	avgLoss := loss / float64(period)

	for i := period + 1; i < len(closes); i++ {
		change := closes[i] - closes[i-1]
		gain = 0
		loss = 0
		if change >= 0 {
			gain = change
		} else {
			loss = -change
		}
		avgGain = (avgGain*float64(period-1) + gain) / float64(period)
		avgLoss = (avgLoss*float64(period-1) + loss) / float64(period)
	}

	if avgGain == 0 && avgLoss == 0 {
		return 50, nil
	}
	if avgLoss == 0 {
		return 100, nil
	}
	rs := avgGain / avgLoss
	return 100 - (100 / (1 + rs)), nil
}

// macd returns the latest MACD line value: EMA(12) - EMA(26).
func macd(closes []float64) (float64, error) {
	fast, err := ema(closes, 12)
	if err != nil {
		return 0, err
	}
	slow, err := ema(closes, 26)
	if err != nil {
		return 0, err
	}
	return fast - slow, nil
}

// ema returns the latest exponential moving average, seeded with the SMA of
// the first period.
func ema(values []float64, period int) (float64, error) {
	if len(values) < period {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period))
	}
	seed := 0.0
	for _, value := range values[:period] {
		seed += value
	}
	current := seed / float64(period)
	multiplier := 2.0 / float64(period+1)
	for _, value := range values[period:] {
		current = (value-current)*multiplier + current
	}
	return current, nil
}

// atr returns Wilder's Average True Range over the given period.
func atr(bars []store.MarketBar, period int) (float64, error) {
	if len(bars) < period+1 {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period+1))
	}
	trueRanges := make([]float64, 0, len(bars)-1)
	for i := 1; i < len(bars); i++ {
		trueRanges = append(trueRanges, trueRange(bars[i], bars[i-1].Close))
	}
	current := average(trueRanges[:period])
	for _, value := range trueRanges[period:] {
		current = (current*float64(period-1) + value) / float64(period)
	}
	return current, nil
}

// adx returns the 14-period Average Directional Index.
func adx(bars []store.MarketBar, period int) (float64, error) {
	if len(bars) < 2*period+1 {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", 2*period+1))
	}

	plusDM := make([]float64, 0, len(bars)-1)
	minusDM := make([]float64, 0, len(bars)-1)
	trueRanges := make([]float64, 0, len(bars)-1)
	for i := 1; i < len(bars); i++ {
		up := bars[i].High - bars[i-1].High
		down := bars[i-1].Low - bars[i].Low

		pdm := 0.0
		if up > down && up > 0 {
			pdm = up
		}
		mdm := 0.0
		if down > up && down > 0 {
			mdm = down
		}

		plusDM = append(plusDM, pdm)
		minusDM = append(minusDM, mdm)
		trueRanges = append(trueRanges, trueRange(bars[i], bars[i-1].Close))
	}

	plusAverage := wilderAverage(plusDM, period)
	minusAverage := wilderAverage(minusDM, period)
	trueAverage := wilderAverage(trueRanges, period)

	dx := make([]float64, 0, len(plusAverage))
	for i := range plusAverage {
		if trueAverage[i] == 0 {
			dx = append(dx, 0)
			continue
		}
		plusDI := 100 * plusAverage[i] / trueAverage[i]
		minusDI := 100 * minusAverage[i] / trueAverage[i]
		denominator := plusDI + minusDI
		if denominator == 0 {
			dx = append(dx, 0)
			continue
		}
		dx = append(dx, 100*math.Abs(plusDI-minusDI)/denominator)
	}

	adxSeries := wilderAverage(dx, period)
	if len(adxSeries) == 0 {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", 2*period+1))
	}
	return adxSeries[len(adxSeries)-1], nil
}

// volatility returns the population standard deviation of the last period
// simple returns.
func volatility(closes []float64, period int) (float64, error) {
	if len(closes) < period+1 {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period+1))
	}

	returns := make([]float64, 0, len(closes)-1)
	for i := 1; i < len(closes); i++ {
		if closes[i-1] == 0 {
			continue
		}
		returns = append(returns, closes[i]/closes[i-1]-1)
	}
	if len(returns) < period {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period+1))
	}
	recent := returns[len(returns)-period:]
	mean := average(recent)

	variance := 0.0
	for _, value := range recent {
		delta := value - mean
		variance += delta * delta
	}
	variance /= float64(period)
	return math.Sqrt(variance), nil
}

// volumeRatio compares the latest volume to the mean of the last period
// volumes.
func volumeRatio(bars []store.MarketBar, period int) (float64, error) {
	if len(bars) < period {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period))
	}
	volumes := make([]float64, 0, period)
	for _, bar := range bars[len(bars)-period:] {
		if bar.Volume == nil {
			volumes = append(volumes, 0)
			continue
		}
		volumes = append(volumes, float64(*bar.Volume))
	}
	mean := average(volumes)
	if mean == 0 {
		return 0, nil
	}
	return volumes[len(volumes)-1] / mean, nil
}

// high52WeekDistance returns (Close / highest High over 52 weeks) - 1.
func high52WeekDistance(bars []store.MarketBar) (float64, error) {
	const period = 252
	if len(bars) < period {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required", period))
	}
	recent := bars[len(bars)-period:]
	highest := recent[0].High
	for _, bar := range recent[1:] {
		if bar.High > highest {
			highest = bar.High
		}
	}
	if highest == 0 {
		return 0, errs.Unavailable("market bars are missing high prices")
	}
	return recent[len(recent)-1].Close/highest - 1, nil
}

// relativeStrength returns return(ticker, period) - return(^KLSE, period),
// date-aligned: the benchmark closes are taken on or before the ticker's
// window end and window start dates, so a missing benchmark bar on the exact
// ticker date does not shift the comparison window.
func relativeStrength(bars []store.MarketBar, benchmark []store.MarketBar, period int) (float64, error) {
	if len(bars) < period+1 || len(benchmark) < period+1 {
		return 0, errs.Unavailable(fmt.Sprintf("at least %d bars are required for the ticker and benchmark", period+1))
	}
	end := bars[len(bars)-1]
	start := bars[len(bars)-1-period]
	if start.Close == 0 {
		return 0, errs.Unavailable("ticker market bars are missing close prices")
	}
	tickerReturn := end.Close/start.Close - 1

	benchmarkEnd, err := benchmarkCloseOnOrBefore(benchmark, end.TradeDate)
	if err != nil {
		return 0, err
	}
	benchmarkStart, err := benchmarkCloseOnOrBefore(benchmark, start.TradeDate)
	if err != nil {
		return 0, err
	}
	if benchmarkStart == 0 {
		return 0, errs.Unavailable("benchmark market bars are missing close prices")
	}
	benchmarkReturn := benchmarkEnd/benchmarkStart - 1
	return tickerReturn - benchmarkReturn, nil
}

// benchmarkCloseOnOrBefore returns the latest benchmark close on or before
// date. Benchmark bars must already be sorted by trade date.
func benchmarkCloseOnOrBefore(benchmark []store.MarketBar, date time.Time) (float64, error) {
	target := dateOnly(date)
	found := false
	var closePrice float64
	for _, bar := range benchmark {
		if dateOnly(bar.TradeDate).After(target) {
			break
		}
		closePrice = bar.Close
		found = true
	}
	if !found {
		return 0, errs.Unavailable("benchmark market data does not cover the requested window")
	}
	return closePrice, nil
}

// trueRange computes one bar's true range.
func trueRange(bar store.MarketBar, previousClose float64) float64 {
	return math.Max(bar.High-bar.Low, math.Max(math.Abs(bar.High-previousClose), math.Abs(bar.Low-previousClose)))
}

// wilderAverage returns the Wilder-smoothed series for the given period.
func wilderAverage(values []float64, period int) []float64 {
	if len(values) < period {
		return nil
	}
	out := make([]float64, 0, len(values)-period+1)
	current := average(values[:period])
	out = append(out, current)
	for _, value := range values[period:] {
		current = (current*float64(period-1) + value) / float64(period)
		out = append(out, current)
	}
	return out
}

// average returns the arithmetic mean of the given values.
func average(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sum := 0.0
	for _, value := range values {
		sum += value
	}
	return sum / float64(len(values))
}

// closeSeries extracts close prices in ascending trade-date order.
func closeSeries(bars []store.MarketBar) []float64 {
	out := make([]float64, 0, len(bars))
	for _, bar := range bars {
		out = append(out, bar.Close)
	}
	return out
}

// sortBars orders bars ascending by trade date in place. Feature formulas
// (SMA, RSI, EMA, ...) assume chronological series, so the builder never
// trusts the store's row order.
func sortBars(bars []store.MarketBar) {
	sort.SliceStable(bars, func(i, j int) bool {
		return bars[i].TradeDate.Before(bars[j].TradeDate)
	})
}

// barsUpTo keeps the bars whose trade date is on or before asOf.
func barsUpTo(bars []store.MarketBar, asOf time.Time) []store.MarketBar {
	out := make([]store.MarketBar, 0, len(bars))
	for _, bar := range bars {
		if !dateOnly(bar.TradeDate).After(asOf) {
			out = append(out, bar)
		}
	}
	return out
}

// dateOnly returns the UTC midnight of the given day.
func dateOnly(value time.Time) time.Time {
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
