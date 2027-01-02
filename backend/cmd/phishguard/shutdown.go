package main

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"phishguard/internal/logutil"
)

type shutdownCloser interface{ Close() error }
type shutdownCloserFunc func() error

func (f shutdownCloserFunc) Close() error { return f() }

func httpServerCloser(srv *http.Server) shutdownCloser {
	return shutdownCloserFunc(func() error {
		logutil.Infof("shutting down HTTP server on %s", srv.Addr)
		tctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(tctx)
	})
}

func dbCloser(db *sql.DB) shutdownCloser {
	return shutdownCloserFunc(func() error {
		logutil.Infof("closing database connections")
		return db.Close()
	})
}

func closeGracefully(timeout time.Duration, closers ...shutdownCloser) error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		var firstErr error
		for i := len(closers) - 1; i >= 0; i-- {
			if err := closers[i].Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
		done <- firstErr
	}()
	select {
	case err := <-done:
		logutil.Infof("graceful shutdown complete")
		return err
	case <-shutdownCtx.Done():
		logutil.Warnf("graceful shutdown timed out after %v", timeout)
		return shutdownCtx.Err()
	}
}
