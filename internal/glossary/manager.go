package glossary

import (
	"context"

	"putra-trade/internal/store"
)

// glossaryStore is the consumer-side persistence interface used by the glossary
// manager. It is implemented by *store.Store.
type glossaryStore interface {
	ListGlossaryTerms(ctx context.Context) ([]store.GlossaryTerm, error)
	GlossaryTerm(ctx context.Context, key string) (store.GlossaryTerm, error)
}

// Manager serves the beginner education glossary.
type Manager struct {
	glossary glossaryStore
}

// New returns a new glossary manager backed by the given store.
func New(s glossaryStore) *Manager {
	return &Manager{
		glossary: s,
	}
}

// ListTerms returns the education glossary terms.
func (m *Manager) ListTerms(ctx context.Context) ([]store.GlossaryTerm, error) {
	return m.glossary.ListGlossaryTerms(ctx)
}

// GetTerm returns a single glossary term by its key.
func (m *Manager) GetTerm(ctx context.Context, key string) (store.GlossaryTerm, error) {
	return m.glossary.GlossaryTerm(ctx, key)
}
