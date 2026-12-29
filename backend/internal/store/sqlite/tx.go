package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type txContextKey struct{}

type txState struct {
	tx       *sql.Tx
	readOnly bool
}

type sqlExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

func contextWithTxState(ctx context.Context, ts *txState) context.Context {
	return context.WithValue(ctx, txContextKey{}, ts)
}

func txStateFromContext(ctx context.Context) *txState {
	ts, _ := ctx.Value(txContextKey{}).(*txState)
	return ts
}

func txFromContext(ctx context.Context) *sql.Tx {
	if ts := txStateFromContext(ctx); ts != nil {
		return ts.tx
	}
	return nil
}

func (s *Store) executor(ctx context.Context) sqlExecutor {
	if tx := txFromContext(ctx); tx != nil {
		return tx
	}
	return s.db
}

func (s *Store) reader(ctx context.Context) sqlExecutor {
	if tx := txFromContext(ctx); tx != nil {
		return tx
	}
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

// RunInTx executes fn inside a transaction, joining any ambient tx in ctx.
func RunInTx(ctx context.Context, db *sql.DB, fn func(ctx context.Context) error) (err error) {
	if ts := txStateFromContext(ctx); ts != nil {
		if ts.readOnly {
			return errors.New("sqlite: cannot start write transaction inside RunInReadTx")
		}
		return fn(ctx)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	ts := &txState{tx: tx}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback()
		} else {
			err = tx.Commit()
		}
	}()
	return fn(contextWithTxState(ctx, ts))
}

func (s *Store) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return RunInTx(ctx, s.db, fn)
}

// RunInReadTx runs fn inside a read-only snapshot transaction (joining any ambient tx)
// so multi-query dumps and paginated exports observe a single consistent point-in-time snapshot.
func (s *Store) RunInReadTx(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if txFromContext(ctx) != nil {
		return fn(ctx)
	}
	db := s.readDB
	if db == nil {
		db = s.db
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("begin read transaction: %w", err)
	}
	ts := &txState{tx: tx, readOnly: true}
	defer func() {
		_ = tx.Rollback()
	}()
	return fn(contextWithTxState(ctx, ts))
}
