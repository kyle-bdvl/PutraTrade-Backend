package store

import (
	"context"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"putra-trade/internal/store/database"
)

// MarketBar is the app-facing market bar (OHLCV) domain record.
type MarketBar struct {
	InstrumentID uuid.UUID
	TradeDate    time.Time
	Open         float64
	High         float64
	Low          float64
	Close        float64
	Volume       *int64
	Source       string
	Adjusted     bool
	IngestedAt   time.Time
}

// UpsertMarketBarInput is the input for the UpsertMarketBar write mutation.
type UpsertMarketBarInput struct {
	InstrumentID uuid.UUID
	TradeDate    time.Time
	Open         float64
	High         float64
	Low          float64
	Close        float64
	Volume       *int64
	Source       string
	Adjusted     bool
}

// ListMarketBarsFilter narrows the market bar range query.
type ListMarketBarsFilter struct {
	InstrumentID uuid.UUID
	From         time.Time
	To           time.Time
}

// marketBarRecord converts the sqlc market bar model into the app-facing
// market bar domain.
func marketBarRecord(b database.MarketBar) MarketBar {
	return MarketBar{
		InstrumentID: b.InstrumentID,
		TradeDate:    b.TradeDate,
		Open:         numericValue(b.Open),
		High:         numericValue(b.High),
		Low:          numericValue(b.Low),
		Close:        numericValue(b.Close),
		Volume:       int64Pointer(b.Volume),
		Source:       b.Source,
		Adjusted:     b.Adjusted,
		IngestedAt:   b.IngestedAt,
	}
}

// UpsertMarketBar upserts an OHLCV bar for an instrument and trade date. It is
// a write mutation on the store facade (idempotent on conflict).
func (s *Store) UpsertMarketBar(ctx context.Context, in UpsertMarketBarInput) error {
	err := s.queries.UpsertMarketBar(ctx, database.UpsertMarketBarParams{
		InstrumentID: in.InstrumentID,
		TradeDate:    in.TradeDate,
		Open:         newNumeric(in.Open),
		High:         newNumeric(in.High),
		Low:          newNumeric(in.Low),
		Close:        newNumeric(in.Close),
		Volume:       newInt8(in.Volume),
		Source:       in.Source,
		Adjusted:     in.Adjusted,
	})
	if err != nil {
		return s.MapError(err)
	}
	return nil
}

// ListMarketBars returns the bars of an instrument within the date range.
func (s *Store) ListMarketBars(ctx context.Context, in ListMarketBarsFilter) ([]MarketBar, error) {
	bars, err := s.queries.ListMarketBars(ctx, database.ListMarketBarsParams{
		InstrumentID: in.InstrumentID,
		FromDate:     in.From,
		ToDate:       in.To,
	})
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]MarketBar, 0, len(bars))
	for _, b := range bars {
		out = append(out, marketBarRecord(b))
	}
	return out, nil
}

// LatestMarketBar returns the most recent bar for an instrument. Store
// getters carry no "Get" prefix.
func (s *Store) LatestMarketBar(ctx context.Context, instrumentID uuid.UUID) (MarketBar, error) {
	b, err := s.queries.GetLatestMarketBar(ctx, instrumentID)
	if err != nil {
		return MarketBar{}, s.MapError(err)
	}
	return marketBarRecord(b), nil
}

// numericValue converts a nullable sqlc numeric into a float64 value.
func numericValue(n pgtype.Numeric) float64 {
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return 0
	}
	return f.Float64
}

// newNumeric builds a valid pgtype.Numeric from a float64 value.
func newNumeric(v float64) pgtype.Numeric {
	n := pgtype.Numeric{Valid: true}
	_ = n.Scan(strconv.FormatFloat(v, 'f', -1, 64))
	return n
}

// newInt8 builds a valid pgtype.Int8 from a nullable int64 value.
func newInt8(v *int64) pgtype.Int8 {
	if v == nil {
		return pgtype.Int8{}
	}
	return pgtype.Int8{Int64: *v, Valid: true}
}

// int64Pointer converts a nullable pgtype.Int8 into a *int64.
func int64Pointer(i pgtype.Int8) *int64 {
	if !i.Valid {
		return nil
	}
	v := i.Int64
	return &v
}
