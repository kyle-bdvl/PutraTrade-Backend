package glossary

import (
	"context"
	"errors"
	"fmt"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

var errNotFound = errs.NotFound("glossary term not found")

// isNotFound reports whether err is the store's not-found error or any other
// classified not-found error in the chain.
func isNotFound(err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	c, ok := errs.Classified(err)
	return ok && c.Kind == errs.KindNotFound
}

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
	terms, err := m.glossary.ListGlossaryTerms(ctx)
	if err != nil {
		return nil, fmt.Errorf("list glossary terms: %w", err)
	}
	return terms, nil
}

// GetTerm returns a single glossary term by its key.
func (m *Manager) GetTerm(ctx context.Context, key string) (store.GlossaryTerm, error) {
	term, err := m.glossary.GlossaryTerm(ctx, key)
	if err != nil {
		if isNotFound(err) {
			return store.GlossaryTerm{}, fmt.Errorf("get glossary term %s: %w: %w", key, errNotFound, err)
		}
		return store.GlossaryTerm{}, fmt.Errorf("get glossary term %s: %w", key, err)
	}
	return term, nil
}
