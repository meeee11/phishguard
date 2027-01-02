package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"phishguard/internal/api"
	"phishguard/internal/api/shared"
	"phishguard/internal/config"
	"phishguard/internal/crypto"
	"phishguard/internal/graceful"
	"phishguard/internal/logutil"
	"phishguard/internal/store"
	"phishguard/internal/store/sqlite"
	"phishguard/internal/updater"
	"phishguard/internal/util"
	"phishguard/internal/version"
	"phishguard/pkg/i18n"
	"phishguard/pkg/proxytrust"
)

var logger *logutil.Logger

func mustLog(label string, err error) {
	if err != nil {
		logger.Fatalf("%s: %v", label, err)
	}
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Println(version.Get().CLIString())
			return
		case "rotate-master-key":
			os.Exit(runRotateMasterKey(os.Args[2:]))
		}
	}
	showVersion := flag.Bool("version", false, "print version information and exit")
	healthcheck := flag.Bool("healthcheck", false, "probe local /healthz endpoint and exit 0 if healthy")
	addr := flag.String("addr", "0.0.0.0:8080", "HTTP listen address")
	dataDir := flag.String("data-dir", "data", "directory for runtime state")
	dbPath := flag.String("db-path", "", "SQLite database path; defaults to <data-dir>/phishguard.db")
	dev := flag.Bool("dev", false, "dev mode: do not serve embedded frontend")
	logLevel := flag.String("log-level", "info", "log level: debug, info, warn, error")
	trustedProxies := flag.String("trusted-proxies", "", "comma-separated IPs/CIDRs of trusted reverse proxies")
	tlsCert := flag.String("tls-cert", "", "TLS certificate (PEM) for the admin listener")
	tlsKey := flag.String("tls-key", "", "TLS private key (PEM) for the admin listener")
	waitPID := flag.Int("wait-pid", 0, "wait for parent PID to exit before starting (used during self-update)")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Get().CLIString())
		return
	}
	if *healthcheck {
		os.Exit(runHealthcheck(*addr, *tlsCert != "" && *tlsKey != ""))
	}
	if *waitPID > 0 {
		updater.WaitForProcessExit(*waitPID, 15*time.Second)
	}

	mustStd := func(label string, err error) {
		if err != nil {
			log.Fatalf("%s: %v", label, err)
		}
	}
	serveHTTPS, err := resolveTLS(*tlsCert, *tlsKey)
	mustStd("tls", err)
	mustStd("create data dir", os.MkdirAll(*dataDir, 0700))
	rw, err := logutil.NewRotatingWriter(*dataDir, "phishguard", 30)
	mustStd("open log", err)
	logger = logutil.New(logutil.ParseLevel(*logLevel), rw)
	logutil.SetDefault(logger)
	log.SetOutput(rw)
	log.SetFlags(log.LstdFlags)
	applySoftMemoryLimit()

	mustLog("i18n", i18n.Load())
	cfg, err := config.LoadOrCreate(*dataDir)
	mustLog("config", err)
	mustLog("timezone", util.SetTimeLocation(cfg.Timezone))
	mustLog("trusted proxies", shared.SetTrustedProxies(*trustedProxies))
	if *trustedProxies != "" {
		if err := proxytrust.ValidateSpec(*trustedProxies); err != nil {
			logger.Warnf("trusted proxies: startup flag is wider than console guardrail allows (%v)", err)
		}
	}
	if !shared.TrustedProxiesConfigured() {
		logger.Warnf("trusted proxies not configured: X-Forwarded-For is ignored; set --trusted-proxies=<proxy IP/CIDR> when running behind a proxy")
	}

	resolvedDBPath := *dbPath
	if resolvedDBPath == "" {
		resolvedDBPath = filepath.Join(*dataDir, "phishguard.db")
		if _, err := os.Stat(resolvedDBPath); os.IsNotExist(err) {
			legacyDB := filepath.Join(*dataDir, "fishtool.db")
			if _, lerr := os.Stat(legacyDB); lerr == nil {
				resolvedDBPath = legacyDB
				logger.Infof("using existing legacy database %s (rename to phishguard.db when convenient)", legacyDB)
			}
		}
	}
	db, err := sqlite.OpenSQLiteAndMigrate(context.Background(), resolvedDBPath)
	mustLog("database migration", err)
	readDB, err := sqlite.OpenSQLiteReader(context.Background(), resolvedDBPath)
	if err != nil {
		_ = db.Close()
		logger.Fatalf("database reader pool: %v", err)
	}
	logger.Infof("database migrated (writer=1, reader=%d WAL split)", sqlite.ReaderMaxConns())

	masterKey, err := crypto.EnsureMasterKey(*dataDir)
	mustLog("master key", err)
	s := sqlite.New(db)
	s.SetReadDB(readDB)
	adminUser, adminPassword, err := s.EnsureAdmin(context.Background())
	if errors.Is(err, store.ErrAdminNotActive) {
		logger.Errorf("admin account unavailable: %v (re-enable via sqlite3 users.status='active')", err)
	} else {
		mustLog("ensure admin", err)
	}

	util.EnableANSIColors()
	scheme := "http"
	if serveHTTPS {
		scheme = "https"
	}

	server := api.NewServerWithStore(cfg.AdminPath, s, masterKey, *dataDir)
	server.SetGuardMaxBuckets(cfg.GuardMaxBuckets)
	server.SetDev(*dev)
	server.InitBeaconKeys()
	restartCh := make(chan string, 1)
	server.SetRestartCallback(func(exe string) {
		select {
		case restartCh <- exe:
		default:
		}
	})
	if err := server.RestoreBeaconListeners(context.Background()); err != nil {
		logger.Warnf("restore beacon listeners: %v", err)
	}
	schedCtx, schedCancel := context.WithCancel(context.Background())
	defer schedCancel()
	s.StartCheckpointer(schedCtx)
	go server.RunScheduler(schedCtx)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "\n  ERROR: failed to listen on %s: %v\n\n", *addr, err)
		logger.Fatalf("listen %s: %v", *addr, err)
	}
	// Only delete the previous .old rollback executable after DB migration and port binding succeed.
	updater.CleanupStaleFiles()
	boundAddr := ln.Addr().String()
	displayAddr := *addr
	if host, port, err := net.SplitHostPort(*addr); err == nil && (port == "0" || port == "") {
		if _, actualPort, err2 := net.SplitHostPort(boundAddr); err2 == nil {
			displayAddr = net.JoinHostPort(host, actualPort)
		}
	}
	server.SetListenAddr(displayAddr)

	httpServer := &http.Server{
		Addr: displayAddr, Handler: server,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 120 * time.Second,
		WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second,
	}
	if !serveHTTPS {
		if host, _, err := net.SplitHostPort(displayAddr); err == nil && !isLoopbackHost(host) {
			logger.Warnf("listening on %s without TLS: session cookie sent without Secure flag unless fronted by HTTPS proxy setting X-Forwarded-Proto: https", displayAddr)
		}
	}
	logger.Infof("listening on %s (%s)", displayAddr, scheme)

	serverErr := make(chan error, 1)
	go func() {
		if serveHTTPS {
			serverErr <- httpServer.ServeTLS(ln, *tlsCert, *tlsKey)
		} else {
			serverErr <- httpServer.Serve(ln)
		}
	}()

	shutdownCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	util.SurviveConsoleClose(func() { logger.Infof("terminal closed; continuing to run in the background") })
	printStartupBanner(scheme, displayAddr, cfg.AdminPath, adminUser, adminPassword, *dataDir)

	enterPressed := make(chan struct{}, 1)
	if util.OwnsConsole() {
		go func() {
			if _, err := fmt.Scanln(); err == nil {
				enterPressed <- struct{}{}
			}
		}()
	}

	var serveErr error
	var restartExe string
waitLoop:
	for {
		select {
		case err := <-serverErr:
			if err != nil && err != http.ErrServerClosed {
				serveErr = err
				logger.Errorf("server error: %v", err)
			}
			break waitLoop
		case exe := <-restartCh:
			restartExe = exe
			logger.Infof("self-update restart triggered for %s", exe)
			break waitLoop
		case <-enterPressed:
			logger.Infof("console hidden by user request; service keeps running")
			util.HideOwnConsole()
		case <-shutdownCtx.Done():
			logger.Infof("shutdown signal received")
			break waitLoop
		}
	}
	stopSignals()
	schedCancel()

	// graceful.Close runs closers in LIFO order: close broker/HTTP/server first,
	// then flush & release SQLite cached prepared statements (s.Close) BEFORE closing db/readDB.
	// Close the rotating log writer AFTER reporting any graceful shutdown error so it is never lost.
	closers := []graceful.Closer{graceful.DBCloser(db)}
	if readDB != nil {
		closers = append(closers, graceful.DBCloser(readDB))
	}
	closers = append(closers,
		graceful.CloserFunc(s.Close),
		graceful.CloserFunc(func() error { server.Close(); return nil }),
		graceful.HTTPServerCloser(httpServer),
		graceful.CloserFunc(func() error { server.CloseBroker(); return nil }),
	)
	if err := graceful.Close(30*time.Second, closers...); err != nil {
		logger.Errorf("graceful shutdown: %v", err)
	}
	_ = rw.Close()
	if restartExe != "" && strings.TrimSpace(os.Getenv("PHISHGUARD_EXTERNAL_SUPERVISOR")) == "" {
		if err := updater.SpawnReplacement(restartExe, os.Args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "self-update: failed to spawn %s: %v\n", restartExe, err)
			os.Exit(1)
		}
		return
	}
	if serveErr != nil {
		os.Exit(1)
	}
}

func resolveTLS(certPath, keyPath string) (bool, error) {
	if certPath == "" && keyPath == "" {
		return false, nil
	}
	if certPath == "" || keyPath == "" {
		return false, errors.New("-tls-cert and -tls-key must be given together")
	}
	_, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return false, fmt.Errorf("load keypair %s + %s: %w", certPath, keyPath, err)
	}
	return true, nil
}

func isLoopbackHost(host string) bool {
	trimmed := strings.Trim(host, "[]")
	ip := net.ParseIP(trimmed)
	return strings.EqualFold(trimmed, "localhost") || (ip != nil && ip.IsLoopback())
}

// applySoftMemoryLimit configures Go's soft memory ceiling so transient peaks
// (PDF exports, EXE builds, bulk CSV) are returned to the OS promptly without
// starving normal workloads. Respects GOMEMLIMIT if set by the operator;
// PHISHGUARD_MEM_LIMIT accepts byte counts or suffixes (e.g. 512MiB, 1GiB, off).
func applySoftMemoryLimit() {
	if strings.TrimSpace(os.Getenv("GOMEMLIMIT")) != "" {
		return
	}
	const defaultLimit int64 = 512 << 20 // 512 MiB
	const minLimit int64 = 64 << 20      // 64 MiB floor to avoid GC thrash
	raw := strings.TrimSpace(os.Getenv("PHISHGUARD_MEM_LIMIT"))
	if raw == "" {
		debug.SetMemoryLimit(defaultLimit)
		return
	}
	if strings.EqualFold(raw, "off") || raw == "0" {
		return
	}
	limit, err := parseByteLimit(raw)
	if err != nil || limit < minLimit {
		logger.Warnf("invalid PHISHGUARD_MEM_LIMIT=%q (need >=64MiB or off); using default 512MiB", raw)
		debug.SetMemoryLimit(defaultLimit)
		return
	}
	debug.SetMemoryLimit(limit)
	logger.Infof("soft memory limit configured: %d MiB", limit>>20)
}

func parseByteLimit(s string) (int64, error) {
	u := strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	for _, suf := range []struct {
		k string
		m int64
	}{
		{"GIB", 1 << 30}, {"GB", 1 << 30}, {"G", 1 << 30},
		{"MIB", 1 << 20}, {"MB", 1 << 20}, {"M", 1 << 20},
		{"KIB", 1 << 10}, {"KB", 1 << 10}, {"K", 1 << 10},
		{"B", 1},
	} {
		if strings.HasSuffix(u, suf.k) {
			u = strings.TrimSpace(strings.TrimSuffix(u, suf.k))
			mult = suf.m
			break
		}
	}
	n, err := strconv.ParseInt(u, 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("invalid byte limit")
	}
	return n * mult, nil
}

func runHealthcheck(addr string, https bool) int {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil || port == "" {
		host, port = "127.0.0.1", "8080"
	} else if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	scheme := "http"
	client := &http.Client{Timeout: 3 * time.Second}
	if https {
		scheme = "https"
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	}
	resp, err := client.Get(scheme + "://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %v\n", err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		fmt.Fprintf(os.Stderr, "healthcheck: status %d\n", resp.StatusCode)
		return 1
	}
	return 0
}
