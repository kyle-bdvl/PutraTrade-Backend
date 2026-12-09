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
// must be atomic (e.g. prediction + SHAP rows + audit log).
func (s *Store) ExecTx(ctx context.Context, fn func(q *database.Queries) error) error {
	tx, err := s.dbPool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	qtx := s.queries.WithTx(tx)
	if err := fn(qtx); err != nil {
		return fmt.Errorf("transaction failed: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	return s.dbPool.Ping(ctx)
}

// Close releases the connection pool.
func (s *Store) Close() error {
	s.dbPool.Close()
	return nil
}

// MapError translates database and context errors into classified backend
// errors.
func (s *Store) MapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.NotFound("record not found")
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505", "23503":
			return errs.Conflict("resource conflict")
		case "23514":
			return errs.Invalid("invalid value")
		}
	}
	return fmt.Errorf("database operation: %w", err)
}
