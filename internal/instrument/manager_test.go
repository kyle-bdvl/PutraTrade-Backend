package instrument

import (
	"putra-trade/internal/store"
)

// Compile-time check that *store.Store satisfies the instrument manager store
// interface.
var _ instrumentStore = (*store.Store)(nil)
