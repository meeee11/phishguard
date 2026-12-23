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
	tx     *sql.Tx
	cache  *stmtCache
	mu     sync.Mutex
	stmts  map[string]*sql.Stmt
	missed []string
}

func (ts *txState) prepare(ctx context.Context, query string) (*sql.Stmt, error) {
	if ts == nil || ts.tx == nil || len(query) > maxCachedStmtBytes {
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
	var (
		stmt *sql.Stmt
		err  error
	)
	// Lock-free lookup only: never call cache.get() inside an active tx because
	// s.db has MaxOpenConns(1) and preparing on the pool would deadlock.
	// Missed queries are warmed into ts.cache right after tx.Commit() releases the conn.
	if ts.cache != nil {
		if base := ts.cache.lookup(query); base != nil {
			stmt = ts.tx.StmtContext(ctx, base)
		}
	}
	if stmt == nil {
		stmt, err = ts.tx.PrepareContext(ctx, query)
		if err != nil {
			return nil, err
		}
		if ts.cache != nil && len(ts.missed) < maxTxCachedStmts {
			ts.missed = append(ts.missed, query)
		}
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
	return runInTxWithCache(ctx, db, nil, fn)
}

func runInTxWithCache(ctx context.Context, db *sql.DB, cache *stmtCache, fn func(ctx context.Context) error) (err error) {
	if txFromContext(ctx) != nil {
		return fn(ctx)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	ts := &txState{tx: tx, cache: cache}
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
			if err == nil && ts.cache != nil && len(ts.missed) > 0 {
				warmCtx := context.WithoutCancel(ctx)
				for _, q := range ts.missed {
					_, _ = ts.cache.get(warmCtx, q)
				}
			}
		}
	}()
	return fn(contextWithTxState(ctx, ts))
}

func (s *Store) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return runInTxWithCache(ctx, s.db, s.writeStmts, fn)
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
	ts := &txState{tx: tx, cache: s.activeReadCache()}
	defer func() {
		ts.closeStmts()
		_ = tx.Rollback()
	}()
	return fn(contextWithTxState(ctx, ts))
}
