package store

import (
	"context"
	"errors"
	"fmt"

	"putra-trade/internal/errs"
	"putra-trade/internal/store/database"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound, ErrConflict and ErrInvalid are the classified store errors.
// Managers match them with errors.Is; the raw driver error is always kept in
// the chain alongside them by mapError.
var (
	ErrNotFound = errs.NotFound("record not found")
	ErrConflict = errs.Conflict("the request conflicts with the current state")
	ErrInvalid  = errs.Invalid("invalid value")
)

// Store is the data-layer facade used by the business managers. It owns the
// pgx pool and the sqlc query set, and exposes transactional write helpers.
type Store struct {
	dbPool  *pgxpool.Pool
	queries *database.Queries
}

// New returns a new Store backed by the given connection pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{
		queries: database.New(pool),
		dbPool:  pool,
	}
}

// ExecTx runs fn against a per-call transaction. It backs write paths that
// must be atomic (e.g. prediction + SHAP rows + audit log). Begin, fn and
// commit errors are routed through mapError with their context preserved, so
// callers return the ExecTx error directly instead of re-mapping it.
func (s *Store) ExecTx(ctx context.Context, fn func(q *database.Queries) error) error {
	tx, err := s.dbPool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", mapError(err))
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	qtx := s.queries.WithTx(tx)
	if err := fn(qtx); err != nil {
		return fmt.Errorf("transaction failed: %w", mapError(err))
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", mapError(err))
	}
	return nil
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	return mapError(s.dbPool.Ping(ctx))
}

// Close releases the connection pool.
func (s *Store) Close() error {
	s.dbPool.Close()
	return nil
}

// MapError translates database and context errors into classified backend
// errors. It is retained for callers that map errors at the store boundary;
// internally it delegates to mapError.
func (s *Store) MapError(err error) error {
	return mapError(err)
}

// mapError maps a raw driver error to a classified store error, keeping the
// raw error in the chain. Already-classified errors and context errors pass
// through unchanged (unmapped errors become 500 at the boundary); everything
// else is wrapped without classification.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errs.Classified(err); ok {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pg.Code {
		case "23505", "23503":
			return fmt.Errorf("constraint %s: %w: %w", pg.ConstraintName, ErrConflict, err)
		case "23514":
			return fmt.Errorf("constraint %s: %w: %w", pg.ConstraintName, ErrInvalid, err)
		}
	}
	return fmt.Errorf("database operation: %w", err)
}
