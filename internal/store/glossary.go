package store

import (
	"context"
	"time"

	"putra-trade/internal/store/database"
)

// GlossaryTerm is the app-facing glossary term domain record.
type GlossaryTerm struct {
	Key                 string
	Title               string
	Category            string
	BeginnerDescription string
	HowToRead           *string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// glossaryTermRecord converts the sqlc glossary term model into the app-facing
// glossary domain.
func glossaryTermRecord(t database.GlossaryTerm) GlossaryTerm {
	return GlossaryTerm{
		Key:                 t.Key,
		Title:               t.Title,
		Category:            t.Category,
		BeginnerDescription: t.BeginnerDescription,
		HowToRead:           t.HowToRead,
		CreatedAt:           t.CreatedAt,
		UpdatedAt:           t.UpdatedAt,
	}
}

// ListGlossaryTerms returns the education glossary terms ordered by key.
func (s *Store) ListGlossaryTerms(ctx context.Context) ([]GlossaryTerm, error) {
	terms, err := s.queries.ListGlossaryTerms(ctx)
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]GlossaryTerm, 0, len(terms))
	for _, t := range terms {
		out = append(out, glossaryTermRecord(t))
	}
	return out, nil
}

// GlossaryTerm fetches a single glossary term by key. Store getters carry no
// "Get" prefix.
func (s *Store) GlossaryTerm(ctx context.Context, key string) (GlossaryTerm, error) {
	t, err := s.queries.GetGlossaryTerm(ctx, key)
	if err != nil {
		return GlossaryTerm{}, s.MapError(err)
	}
	return glossaryTermRecord(t), nil
}
