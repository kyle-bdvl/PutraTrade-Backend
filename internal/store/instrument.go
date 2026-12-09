package store

import (
	"context"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/store/database"
)

// Instrument is the app-facing instrument (stock/index) domain record.
type Instrument struct {
	ID          uuid.UUID
	Ticker      string
	Name        string
	Kind        string
	Sector      *string
	Exchange    string
	Profile     *string
	Description *string
	IsActive    bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// ListInstrumentsFilter narrows the instrument list query. An empty Kind lists
// all kinds; Active is the explicit active-only flag.
type ListInstrumentsFilter struct {
	Kind   string
	Active bool
}

// instrumentRecord converts the sqlc instrument model into the app-facing
// instrument domain.
func instrumentRecord(i database.Instrument) Instrument {
	return Instrument{
		ID:          i.ID,
		Ticker:      i.Ticker,
		Name:        i.Name,
		Kind:        i.Kind,
		Sector:      i.Sector,
		Exchange:    i.Exchange,
		Profile:     i.Profile,
		Description: i.Description,
		IsActive:    i.IsActive,
		CreatedAt:   i.CreatedAt,
		UpdatedAt:   i.UpdatedAt,
	}
}

// ListInstruments returns instruments filtered by kind and active flag.
func (s *Store) ListInstruments(ctx context.Context, in ListInstrumentsFilter) ([]Instrument, error) {
	items, err := s.queries.ListInstruments(ctx, database.ListInstrumentsParams{
		Kind:   in.Kind,
		Active: in.Active,
	})
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]Instrument, 0, len(items))
	for _, i := range items {
		out = append(out, instrumentRecord(i))
	}
	return out, nil
}

// Instrument fetches a single instrument by id. Store getters carry no "Get"
// prefix.
func (s *Store) Instrument(ctx context.Context, id uuid.UUID) (Instrument, error) {
	i, err := s.queries.GetInstrument(ctx, id)
	if err != nil {
		return Instrument{}, s.MapError(err)
	}
	return instrumentRecord(i), nil
}

// InstrumentByTicker fetches an instrument by its ticker, e.g. "1155.KL".
func (s *Store) InstrumentByTicker(ctx context.Context, ticker string) (Instrument, error) {
	i, err := s.queries.GetInstrumentByTicker(ctx, ticker)
	if err != nil {
		return Instrument{}, s.MapError(err)
	}
	return instrumentRecord(i), nil
}
