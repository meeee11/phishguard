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

	"fishtool/internal/api"
	"fishtool/internal/api/shared"
	"fishtool/internal/config"
	"fishtool/internal/crypto"
	"fishtool/internal/graceful"
	"fishtool/internal/logutil"
	"fishtool/internal/store"
	"fishtool/internal/store/sqlite"
	"fishtool/internal/updater"
	"fishtool/internal/util"
	"fishtool/internal/version"
	"fishtool/pkg/i18n"
	"fishtool/pkg/proxytrust"
)

var logger *logutil.Logger

const bannerArt = `╭──────────────────────────────────────────────────────────────╮
│                                                              │
│      ______ _____ _____ _   _ _____ _____  _____ _           │
│      |  ___|_   _/  ___| | | |_   _|  _  ||  _  | |        │
│      | |_    | | \ ` + "`" + `--.| |_| | | | | | | || | | | |        │
│      |  _|   | |  ` + "`" + `--. \  _  | | | | | | || | | | |        │
│      | |    _| |_/\__/ / | | | | | \ \_/ /\ \_/ / |____    │
│      \_|    \___/\____/\_| |_/ \_/  \___/  \___/\_____/     │
│                                                              │
╰──────────────────────────────────────────────────────────────╯`

func printBanner(scheme, addr, adminPath, adminUser, adminPassword, dataDir string) {
	const cCyan, cDim, cBold, cGreen, cYellow, cReset = "\033[1;36m", "\033[2m", "\033[1m", "\033[1;32m", "\033[33m", "\033[0m"
	host, port, _ := net.SplitHostPort(addr)
	var urls [][2]string
	if host == "0.0.0.0" || host == "" {
		urls = append(urls, [2]string{"本机 Local", fmt.Sprintf("%s://127.0.0.1:%s%s/", scheme, port, adminPath)})
		ifaces, _ := net.Interfaces()
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, a := range addrs {
				if ip, _, _ := net.ParseCIDR(a.String()); ip != nil && ip.IsGlobalUnicast() && !ip.IsLoopback() {
					urls = append(urls, [2]string{"局域网 LAN", fmt.Sprintf("%s://%s:%s%s/", scheme, ip.String(), port, adminPath)})
				}
			}
		}
	} else {
		urls = append(urls, [2]string{"地址 Address", fmt.Sprintf("%s://%s%s/", scheme, addr, adminPath)})
	}
	var lines []string
	lines = append(lines, "")
	for _, row := range strings.Split(bannerArt, "\n") {
		lines = append(lines, "  "+cCyan+row+cReset)
	}
	lines = append(lines,
		"   "+cDim+fmt.Sprintf("企业钓鱼演练与安全意识培训平台 · %s", version.Get().BannerLabel())+cReset,
		"   "+cDim+"Enterprise Phishing Drill & Security Awareness Training"+cReset, "",
		"  "+cBold+"▸ 管理控制台 / Admin Console"+cReset,
	)
	for _, u := range urls {
		lines = append(lines, fmt.Sprintf("      %s%-14s%s %s", cDim, u[0], cReset, u[1]))
	}
	if adminPassword != "" {
		lines = append(lines, "",
			"  "+cBold+"▸ 首次运行凭据 / First-run credentials"+cReset+"  "+cYellow+"仅显示一次，请立即保存 / shown once"+cReset,
			fmt.Sprintf("      %s用户名 User:%s   %s%s%s\n      %s密码 Password:%s %s%s%s", cDim, cReset, cGreen, adminUser, cReset, cDim, cReset, cGreen, adminPassword, cReset),
		)
	} else {
		lines = append(lines, "", fmt.Sprintf("  %s▸ 当前用户 / User:%s %s%s%s", cBold, cReset, cGreen, adminUser, cReset))
	}
	lines = append(lines, "", fmt.Sprintf("  %s▸ 数据目录 Data:%s  %s", cBold, cReset, filepath.Clean(dataDir)), "",
		"  "+cYellow+"本工具仅限合法授权的企业安全培训与钓鱼演练，严禁用于未授权用途。"+cReset,
		"  "+cDim+"For AUTHORIZED enterprise security training and phishing drills ONLY."+cReset, "",
	)
	for _, line := range lines {
		fmt.Fprintln(os.Stderr, line)
	}
	logger.Infof("PHISHGUARD %s started (admin user=%s, data_dir=%s; credentials and admin path printed to stderr only)",
		version.Get().BannerLabel(), adminUser, filepath.Clean(dataDir))
}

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
	addr := flag.String("addr", "0.0.0.0:8080", "HTTP listen address")
	dataDir := flag.String("data-dir", "data", "directory for runtime state")
	dbPath := flag.String("db-path", "", "SQLite database path; defaults to <data-dir>/fishtool.db")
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
	if *waitPID > 0 {
		updater.WaitForProcessExit(*waitPID, 15*time.Second)
	}
	updater.CleanupStaleFiles()

	mustStd := func(label string, err error) {
		if err != nil {
			log.Fatalf("%s: %v", label, err)
		}
	}
	serveHTTPS, err := resolveTLS(*tlsCert, *tlsKey)
	mustStd("tls", err)
	mustStd("create data dir", os.MkdirAll(*dataDir, 0700))
	rw, err := logutil.NewRotatingWriter(*dataDir, "fishtool", 30)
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
		resolvedDBPath = filepath.Join(*dataDir, "fishtool.db")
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
	printBanner(scheme, *addr, cfg.AdminPath, adminUser, adminPassword, *dataDir)

	server := api.NewServerWithStore(cfg.AdminPath, s, masterKey, *dataDir)
	server.SetGuardMaxBuckets(cfg.GuardMaxBuckets)
	server.SetDev(*dev)
	server.SetDataDir(*dataDir)
	server.SetListenAddr(*addr)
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
	go server.RunScheduler(schedCtx)

	httpServer := &http.Server{
		Addr: *addr, Handler: server,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second,
	}
	if !serveHTTPS {
		if host, _, err := net.SplitHostPort(*addr); err == nil && !isLoopbackHost(host) {
			logger.Warnf("listening on %s without TLS: session cookie sent without Secure flag unless fronted by HTTPS proxy setting X-Forwarded-Proto: https", *addr)
		}
	}
	logger.Infof("listening on %s (%s)", *addr, scheme)

	serverErr := make(chan error, 1)
	go func() {
		if serveHTTPS {
			serverErr <- httpServer.ListenAndServeTLS(*tlsCert, *tlsKey)
		} else {
			serverErr <- httpServer.ListenAndServe()
		}
	}()

	shutdownCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	util.SurviveConsoleClose(func() { logger.Infof("terminal closed; continuing to run in the background") })
	fmt.Fprint(os.Stderr, "\033[1;32m  ● 服务已启动 / running\033[0m  \033[2mCtrl+C 退出 · 回车隐藏窗口 · 关闭终端不影响后台运行 / Ctrl+C to stop\033[0m\n\n")

	enterPressed := make(chan struct{}, 1)
	go func() {
		if _, err := fmt.Scanln(); err == nil {
			enterPressed <- struct{}{}
		}
	}()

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
	if restartExe != "" && strings.TrimSpace(os.Getenv("FISHTOOL_EXTERNAL_SUPERVISOR")) == "" {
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
// FISHTOOL_MEM_LIMIT accepts byte counts or suffixes (e.g. 512MiB, 1GiB, off).
func applySoftMemoryLimit() {
	if strings.TrimSpace(os.Getenv("GOMEMLIMIT")) != "" {
		return
	}
	const defaultLimit int64 = 512 << 20 // 512 MiB
	const minLimit int64 = 64 << 20      // 64 MiB floor to avoid GC thrash
	raw := strings.TrimSpace(os.Getenv("FISHTOOL_MEM_LIMIT"))
	if raw == "" {
		debug.SetMemoryLimit(defaultLimit)
		return
	}
	if strings.EqualFold(raw, "off") || raw == "0" {
		return
	}
	limit, err := parseByteLimit(raw)
	if err != nil || limit < minLimit {
		logger.Warnf("invalid FISHTOOL_MEM_LIMIT=%q (need >=64MiB or off); using default 512MiB", raw)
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
