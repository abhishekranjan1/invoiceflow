package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type txKey struct{}

// ContextWithTx returns ctx carrying tx. TxManager does this; tests may too.
func ContextWithTx(ctx context.Context, tx pgx.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

// TxFromContext returns the transaction that WithTx put in ctx.
func TxFromContext(ctx context.Context) (pgx.Tx, bool) {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	return tx, ok && tx != nil
}

// QuerierFromContext returns the context's transaction when there is one, otherwise fallback
// (normally the pool). Repositories and the outbox call this for every statement, so all
// their writes in one WithTx land in the same transaction.
func QuerierFromContext(ctx context.Context, fallback Querier) Querier {
	if tx, ok := TxFromContext(ctx); ok {
		return tx
	}
	return fallback
}

// TxManager runs functions in a transaction.
type TxManager struct{ b Beginner }

// NewTxManager returns a manager that begins transactions on b (usually the pool).
func NewTxManager(b Beginner) *TxManager { return &TxManager{b: b} }

// WithTx begins a transaction, calls fn with a context that carries it, and commits when fn
// returns nil. It rolls back when fn returns an error or panics (the panic continues). When
// ctx already carries a transaction, fn joins it and the outer call decides commit or rollback.
func (m *TxManager) WithTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if _, ok := TxFromContext(ctx); ok {
		return fn(ctx)
	}
	tx, err := m.b.Begin(ctx)
	if err != nil {
		return fmt.Errorf("db: begin: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			// Roll back on a context that survives cancellation, which may be why we panicked.
			_ = tx.Rollback(context.WithoutCancel(ctx))
			panic(p)
		}
	}()
	if err := fn(ContextWithTx(ctx, tx)); err != nil {
		if rbErr := tx.Rollback(context.WithoutCancel(ctx)); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			return errors.Join(err, fmt.Errorf("db: rollback: %w", rbErr))
		}
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("db: commit: %w", err)
	}
	return nil
}
