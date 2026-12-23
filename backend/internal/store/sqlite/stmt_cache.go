package sqlite

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
)

const (
	maxCachedStmts     = 2048
	maxCachedStmtBytes = 2048
)

// stmtCache caches lazily prepared *sql.Stmt instances per *sql.DB pool (lock-free fast path).
type stmtCache struct {
	db    *sql.DB
	m     sync.Map
	mu    sync.Mutex
	count atomic.Int32
}

func newStmtCache(db *sql.DB) *stmtCache {
	if db == nil {
		return nil
	}
	return &stmtCache{db: db}
}

func (c *stmtCache) lookup(query string) *sql.Stmt {
	if c == nil || len(query) > maxCachedStmtBytes {
		return nil
	}
	if v, ok := c.m.Load(query); ok {
		return v.(*sql.Stmt)
	}
	return nil
}

func (c *stmtCache) get(ctx context.Context, query string) (*sql.Stmt, error) {
	if c == nil || c.db == nil || len(query) > maxCachedStmtBytes {
		return nil, nil
	}
	if v, ok := c.m.Load(query); ok {
		return v.(*sql.Stmt), nil
	}
	if c.count.Load() >= maxCachedStmts {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.m.Load(query); ok {
		return v.(*sql.Stmt), nil
	}
	if c.count.Load() >= maxCachedStmts {
		return nil, nil
	}
	stmt, err := c.db.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	c.m.Store(query, stmt)
	c.count.Add(1)
	return stmt, nil
}

func (c *stmtCache) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m.Range(func(k, v any) bool {
		if stmt, ok := v.(*sql.Stmt); ok && stmt != nil {
			_ = stmt.Close()
		}
		c.m.Delete(k)
		return true
	})
	c.count.Store(0)
}

func (s *Store) cachedQueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	if ts := txStateFromContext(ctx); ts != nil {
		if stmt, err := ts.prepare(ctx, query); err == nil && stmt != nil {
			return stmt.QueryRowContext(ctx, args...)
		}
		return ts.tx.QueryRowContext(ctx, query, args...)
	}
	if stmt, err := s.activeReadCache().get(ctx, query); err == nil && stmt != nil {
		return stmt.QueryRowContext(ctx, args...)
	}
	return s.reader(ctx).QueryRowContext(ctx, query, args...)
}

func (s *Store) cachedQuery(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if ts := txStateFromContext(ctx); ts != nil {
		if stmt, err := ts.prepare(ctx, query); err == nil && stmt != nil {
			return stmt.QueryContext(ctx, args...)
		}
		return ts.tx.QueryContext(ctx, query, args...)
	}
	if stmt, err := s.activeReadCache().get(ctx, query); err == nil && stmt != nil {
		return stmt.QueryContext(ctx, args...)
	}
	return s.reader(ctx).QueryContext(ctx, query, args...)
}

func (s *Store) cachedExec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if ts := txStateFromContext(ctx); ts != nil {
		if stmt, err := ts.prepare(ctx, query); err == nil && stmt != nil {
			return stmt.ExecContext(ctx, args...)
		}
		return ts.tx.ExecContext(ctx, query, args...)
	}
	if stmt, err := s.writeStmts.get(ctx, query); err == nil && stmt != nil {
		return stmt.ExecContext(ctx, args...)
	}
	return s.executor(ctx).ExecContext(ctx, query, args...)
}

func (s *Store) activeReadCache() *stmtCache {
	if s.readDB != nil {
		return s.readStmts
	}
	return s.writeStmts
}
