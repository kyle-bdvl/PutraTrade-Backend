package glossary

import (
	"putra-trade/internal/store"
)

// Compile-time check that *store.Store satisfies the glossary manager store
// interface.
var _ glossaryStore = (*store.Store)(nil)
