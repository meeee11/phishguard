package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
)

type txContextKey struct{}

const maxTxCachedStmts = 64

type txState struct {
	tx    *sql.Tx
	mu    sync.Mutex
	stmts map[string]*sql.Stmt
}

func (ts *txState) prepare(ctx context.Context, query string) (*sql.Stmt, error) {
	if ts == nil || ts.tx == nil || len(query) > 2048 {
		return nil, nil
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if ts.stmts != nil {
		if stmt, ok := ts.stmts[query]; ok {
			return stmt, nil
		}
		if len(ts.stmts) >= maxTxCachedStmts {
			return nil, nil
		}
	}
	stmt, err := ts.tx.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	if ts.stmts == nil {
		ts.stmts = make(map[string]*sql.Stmt, 8)
	}
	ts.stmts[query] = stmt
	return stmt, nil
}

func (ts *txState) closeStmts() {
	if ts == nil {
		return
	}
	ts.mu.Lock()
	for k, stmt := range ts.stmts {
		_ = stmt.Close()
		delete(ts.stmts, k)
	}
	ts.mu.Unlock()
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
	if txFromContext(ctx) != nil {
		return fn(ctx)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	ts := &txState{tx: tx}
	defer func() {
		ts.closeStmts()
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
	ts := &txState{tx: tx}
	defer func() {
		ts.closeStmts()
		_ = tx.Rollback()
	}()
	return fn(contextWithTxState(ctx, ts))
}
