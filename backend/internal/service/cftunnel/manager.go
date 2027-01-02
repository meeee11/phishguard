// Package cftunnel manages per-site Cloudflare Quick/Named Tunnels and on-demand cloudflared downloads.
package cftunnel

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/logutil"
	"phishguard/internal/store"
	"phishguard/pkg/safeweb"
)

const (
	StateStopped        = "stopped"
	StateStarting       = "starting"
	StateRunning        = "running"
	StateError          = "error"
	ModeQuick           = "quick"
	ModeNamed           = "named"
	defaultStartTimeout = 30 * time.Second
	maxBinaryBytes      = 150 << 20
)

var (
	ErrBinaryNotFound       = errors.New("cloudflared binary not found")
	ErrDownloadInProgress   = errors.New("cloudflared download already in progress")
	ErrDownloadUnsupported  = errors.New("automatic cloudflared download is not supported on this OS/architecture")
	ErrTunnelAlreadyRunning = errors.New("cloudflared tunnel is already active for this site")

	quickTunnelURLRE  = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)
	platformDownloads = map[string]string{
		"windows/amd64": "cloudflared-windows-amd64.exe", "windows/386": "cloudflared-windows-386.exe",
		"linux/amd64": "cloudflared-linux-amd64", "linux/arm64": "cloudflared-linux-arm64",
		"linux/386": "cloudflared-linux-386", "linux/arm": "cloudflared-linux-arm",
	}
)

type StartOptions struct {
	Mode          string `json:"mode,omitempty" mcp:"optional;enum=quick|named;desc=Cloudflare tunnel mode (default quick)"`
	SyncPublicURL bool   `json:"sync_public_url" mcp:"optional;desc=Automatically update the site public_url to the tunnel URL"`
	Protocol      string `json:"protocol" mcp:"optional;enum=auto|http2|quic;desc=Transport protocol"`
	TunnelToken   string `json:"tunnel_token,omitempty" mcp:"optional;desc=Named tunnel connector token (optional if stored on site)"`
}

type SiteTunnelStatus struct {
	SiteID            string `json:"site_id"`
	State             string `json:"state"`
	Mode              string `json:"mode,omitempty"`
	PublicURL         string `json:"public_url,omitempty"`
	TargetURL         string `json:"target_url,omitempty"`
	Protocol          string `json:"protocol,omitempty"`
	SyncedPublicURL   bool   `json:"synced_public_url,omitempty"`
	OriginalPublicURL string `json:"original_public_url,omitempty"`
	StartedAt         int64  `json:"started_at,omitempty"`
	Error             string `json:"error,omitempty"`
	BinaryAvailable   bool   `json:"binary_available"`
	BinarySource      string `json:"binary_source,omitempty"`
	BinaryPath        string `json:"binary_path,omitempty"`
	DownloadSupported bool   `json:"download_supported"`
	Downloading       bool   `json:"downloading"`
	DownloadedBytes   int64  `json:"downloaded_bytes,omitempty"`
	TotalBytes        int64  `json:"total_bytes,omitempty"`
	DownloadError     string `json:"download_error,omitempty"`
}

type PublicURLSyncFn func(ctx context.Context, siteID, publicURL string) error
type RuntimeSnapshot struct{ State, Mode, PublicURL string }
type activeTunnel struct {
	SiteTunnelStatus
	cancel context.CancelFunc
	done   chan struct{}
}
type Manager struct {
	mu              sync.RWMutex
	toolsDir        string
	tunnels         map[string]*activeTunnel
	activeSnap      atomic.Pointer[map[string]struct{}]
	onSyncPublicURL PublicURLSyncFn
	vhostPortsFn    func() (int, int)
	dlMu            sync.Mutex
	downloading     bool
	downloadedBytes atomic.Int64
	totalBytes      atomic.Int64
	downloadError   string
	httpClient      *http.Client
	closeCtx        context.Context
	cancel          context.CancelFunc
	closed          bool
	wg              sync.WaitGroup
	binCacheMu      sync.Mutex
	binCachePath    string
	binCacheSrc     string
	binCacheDir     string
	binCacheAt      time.Time
}

func New(toolsDir string) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		toolsDir: toolsDir, tunnels: make(map[string]*activeTunnel), closeCtx: ctx, cancel: cancel,
		httpClient: safeweb.NewOutboundClient(safeweb.OutboundPolicy{
			HTTPSOnly:             true,
			Timeout:               10 * time.Minute,
			ResponseHeaderTimeout: 30 * time.Second,
		}),
	}
}

func (m *Manager) SetPublicURLSync(fn PublicURLSyncFn) {
	if m != nil {
		m.mu.Lock()
		m.onSyncPublicURL = fn
		m.mu.Unlock()
	}
}

func (m *Manager) SetVhostPorts(fn func() (int, int)) {
	if m != nil {
		m.mu.Lock()
		m.vhostPortsFn = fn
		m.mu.Unlock()
	}
}

func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.closed = true
	cancels := make([]context.CancelFunc, 0, len(m.tunnels))
	for _, entry := range m.tunnels {
		if entry != nil && entry.cancel != nil {
			cancels = append(cancels, entry.cancel)
		}
	}
	m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
	for _, c := range cancels {
		c()
	}
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		logutil.Warnf("cftunnel: close timed out waiting for tunnel processes")
	}
}

func (m *Manager) publishActiveLocked() {
	if len(m.tunnels) == 0 {
		m.activeSnap.Store(nil)
		return
	}
	var snap map[string]struct{}
	for id, t := range m.tunnels {
		if t != nil && (t.State == StateRunning || t.State == StateStarting) {
			if snap == nil {
				snap = make(map[string]struct{}, len(m.tunnels))
			}
			snap[id] = struct{}{}
		}
	}
	if len(snap) == 0 {
		m.activeSnap.Store(nil)
		return
	}
	m.activeSnap.Store(&snap)
}

func (m *Manager) IsActive(siteID string) bool {
	if m == nil || siteID == "" {
		return false
	}
	snap := m.activeSnap.Load()
	if snap == nil {
		return false
	}
	_, ok := (*snap)[siteID]
	return ok
}

func (m *Manager) ActiveURL(siteID string) string {
	if m == nil || siteID == "" {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if t, ok := m.tunnels[siteID]; ok && t.State == StateRunning {
		return t.PublicURL
	}
	return ""
}

func (m *Manager) RuntimeSnapshots() map[string]RuntimeSnapshot {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.tunnels) == 0 {
		return nil
	}
	out := make(map[string]RuntimeSnapshot, len(m.tunnels))
	for id, t := range m.tunnels {
		if t.State != StateStopped {
			out[id] = RuntimeSnapshot{t.State, t.Mode, t.PublicURL}
		}
	}
	return out
}

func pickStr(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func downloadURLForPlatform() (string, bool) {
	if name, ok := platformDownloads[runtime.GOOS+"/"+runtime.GOARCH]; ok {
		return "https://github.com/cloudflare/cloudflared/releases/latest/download/" + name, true
	}
	return "", false
}

func (m *Manager) readToolsDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.toolsDir
}

func (m *Manager) invalidateBinaryCache() {
	m.binCacheMu.Lock()
	m.binCacheAt = time.Time{}
	m.binCacheMu.Unlock()
}

func (m *Manager) resolveBinary() (string, string) {
	toolsDir := m.readToolsDir()
	m.binCacheMu.Lock()
	if !m.binCacheAt.IsZero() && m.binCacheDir == toolsDir && time.Since(m.binCacheAt) < 30*time.Second {
		p, s := m.binCachePath, m.binCacheSrc
		m.binCacheMu.Unlock()
		return p, s
	}
	m.binCacheMu.Unlock()

	var binPath, binSrc string
	if toolsDir != "" {
		candidate := filepath.Join(toolsDir, pickStr(runtime.GOOS == "windows", "cloudflared.exe", "cloudflared"))
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
			binPath, binSrc = candidate, "managed"
		}
	}
	if binPath == "" {
		if sysPath, err := exec.LookPath("cloudflared"); err == nil && sysPath != "" {
			binPath, binSrc = sysPath, "system"
		}
	}
	m.binCacheMu.Lock()
	m.binCacheDir, m.binCachePath, m.binCacheSrc, m.binCacheAt = toolsDir, binPath, binSrc, time.Now()
	m.binCacheMu.Unlock()
	return binPath, binSrc
}

func (m *Manager) Status(siteID string) SiteTunnelStatus {
	st := SiteTunnelStatus{SiteID: siteID, State: StateStopped}
	if m == nil {
		return st
	}
	m.mu.RLock()
	if t, ok := m.tunnels[siteID]; ok {
		st = t.SiteTunnelStatus
	}
	m.mu.RUnlock()
	binPath, binSrc := m.resolveBinary()
	_, dlSupported := downloadURLForPlatform()
	m.dlMu.Lock()
	st.BinaryAvailable, st.BinarySource, st.BinaryPath, st.DownloadSupported = binPath != "", binSrc, binPath, dlSupported
	st.Downloading, st.DownloadError = m.downloading, m.downloadError
	m.dlMu.Unlock()
	st.DownloadedBytes, st.TotalBytes = m.downloadedBytes.Load(), m.totalBytes.Load()
	return st
}

func (m *Manager) StartBinaryDownload() error {
	if m == nil {
		return errors.New("tunnel manager unavailable")
	}
	toolsDir := m.readToolsDir()
	url, ok := downloadURLForPlatform()
	if !ok {
		return ErrDownloadUnsupported
	}
	if strings.TrimSpace(toolsDir) == "" {
		return errors.New("tools directory not configured")
	}
	m.mu.RLock()
	if m.closed {
		m.mu.RUnlock()
		return errors.New("tunnel manager closed")
	}
	m.wg.Add(1)
	m.mu.RUnlock()
	m.dlMu.Lock()
	if m.downloading {
		m.dlMu.Unlock()
		m.wg.Done()
		return ErrDownloadInProgress
	}
	m.downloading, m.downloadError = true, ""
	m.downloadedBytes.Store(0)
	m.totalBytes.Store(0)
	m.dlMu.Unlock()
	go func() {
		defer m.wg.Done()
		err := m.runBinaryDownload(toolsDir, url)
		m.dlMu.Lock()
		m.downloading = false
		if err != nil {
			m.downloadError = err.Error()
		}
		m.dlMu.Unlock()
	}()
	return nil
}

type writeFunc func([]byte) (int, error)

func (f writeFunc) Write(p []byte) (int, error) { return f(p) }

func (m *Manager) fetchReleaseAsset(assetName string) (downloadURL, shaHex string, err error) {
	req, err := http.NewRequestWithContext(m.closeCtx, http.MethodGet, "https://api.github.com/repos/cloudflare/cloudflared/releases/latest", nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "phishguard-cloudflared-fetch")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("release metadata HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", "", err
	}
	var rel struct {
		Body   string `json:"body"`
		Assets []struct {
			Name               string `json:"name"`
			Digest             string `json:"digest"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(raw, &rel); err != nil {
		return "", "", err
	}
	for _, a := range rel.Assets {
		if a.Name != assetName {
			continue
		}
		if strings.HasPrefix(strings.ToLower(a.BrowserDownloadURL), "https://") && safeweb.ValidRedirectTarget(a.BrowserDownloadURL) {
			downloadURL = a.BrowserDownloadURL
		}
		if strings.HasPrefix(strings.ToLower(a.Digest), "sha256:") {
			return downloadURL, strings.TrimPrefix(strings.ToLower(a.Digest), "sha256:"), nil
		}
	}
	for _, line := range strings.Split(rel.Body, "\n") {
		if !strings.Contains(line, assetName) {
			continue
		}
		for _, tok := range strings.Fields(strings.NewReplacer(":", " ", "`", " ", "|", " ").Replace(line)) {
			if len(tok) == 64 {
				if _, err := hex.DecodeString(tok); err == nil {
					return downloadURL, strings.ToLower(tok), nil
				}
			}
		}
	}
	return "", "", errors.New("sha256 checksum not found in upstream release metadata")
}

func (m *Manager) runBinaryDownload(toolsDir, fallbackURL string) error {
	if err := os.MkdirAll(toolsDir, 0700); err != nil {
		return fmt.Errorf("create tools dir: %w", err)
	}
	pinnedURL, wantSHA, shaErr := m.fetchReleaseAsset(path.Base(fallbackURL))
	if shaErr != nil {
		return fmt.Errorf("verify cloudflared release checksum: %w", shaErr)
	}
	dlURL := fallbackURL
	if pinnedURL != "" {
		dlURL = pinnedURL
	}
	req, err := http.NewRequestWithContext(m.closeCtx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "phishguard-cloudflared-fetch")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("download cloudflared: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download cloudflared: upstream returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBinaryBytes {
		return fmt.Errorf("cloudflared binary exceeds %d MiB limit", maxBinaryBytes>>20)
	}
	if resp.ContentLength > 0 {
		m.totalBytes.Store(resp.ContentLength)
	}
	tmpFile, err := os.CreateTemp(toolsDir, "cloudflared-dl-*.tmp")
	if err != nil {
		return err
	}
	tmpPath, installed := tmpFile.Name(), false
	defer func() {
		_ = tmpFile.Close()
		if !installed {
			_ = os.Remove(tmpPath)
		}
	}()
	hasher := sha256.New()
	var written int64
	if _, err := io.CopyBuffer(writeFunc(func(b []byte) (int, error) {
		if written+int64(len(b)) > maxBinaryBytes {
			return 0, fmt.Errorf("cloudflared binary exceeds %d MiB limit", maxBinaryBytes>>20)
		}
		n, wErr := tmpFile.Write(b)
		if n > 0 {
			_, _ = hasher.Write(b[:n])
		}
		written += int64(n)
		m.downloadedBytes.Store(written)
		return n, wErr
	}), io.LimitReader(resp.Body, maxBinaryBytes+1), make([]byte, 64*1024)); err != nil {
		return fmt.Errorf("read cloudflared stream: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if written == 0 {
		return errors.New("downloaded cloudflared binary is empty")
	}
	gotSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSHA, wantSHA) {
		return fmt.Errorf("cloudflared sha256 mismatch: got %s, want %s", gotSHA, wantSHA)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpPath, 0755); err != nil {
			return err
		}
	}
	destPath := filepath.Join(toolsDir, pickStr(runtime.GOOS == "windows", "cloudflared.exe", "cloudflared"))
	_ = os.Remove(destPath)
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("install cloudflared: %w", err)
	}
	installed = true
	m.invalidateBinaryCache()
	return nil
}

func buildLocalTargetWithPorts(ss store.SiteService, httpPort, tlsPort int) (string, string, bool, error) {
	insecure := strings.EqualFold(strings.TrimSpace(ss.Scheme), "https")
	scheme := pickStr(insecure, "https", "http")
	if ss.ServingMode == string(domainsite.ServingModeDomain) {
		if len(ss.Hostnames) == 0 || strings.TrimSpace(ss.Hostnames[0]) == "" {
			return "", "", false, errors.New("domain-mode site has no configured hostname")
		}
		if httpPort <= 0 {
			httpPort = 80
		}
		if tlsPort <= 0 {
			tlsPort = 443
		}
		port := httpPort
		if insecure {
			port = tlsPort
		}
		return fmt.Sprintf("%s://127.0.0.1:%d", scheme, port), strings.TrimSpace(ss.Hostnames[0]), insecure, nil
	}
	if ss.Port <= 0 {
		return "", "", false, errors.New("site has no valid port")
	}
	host := strings.TrimSpace(ss.BindAddr)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, strconv.Itoa(ss.Port))), "", insecure, nil
}

func sanitizeSecret(s, tok string) string {
	if tok == "" || s == "" {
		return s
	}
	return strings.ReplaceAll(s, tok, "[REDACTED]")
}

func restorePublicURL(syncFn PublicURLSyncFn, siteID, origURL string) {
	if syncFn == nil {
		return
	}
	rCtx, rCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer rCancel()
	if err := syncFn(rCtx, siteID, origURL); err != nil {
		logutil.Warnf("cftunnel: restore public_url for site %s failed: %v", siteID, err)
	}
}

func (m *Manager) updateEntry(siteID string, entry *activeTunnel, fn func(*activeTunnel) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.tunnels[siteID]; ok && cur == entry {
		changed := fn(cur)
		if changed {
			m.publishActiveLocked()
		}
		return changed
	}
	return false
}

func (m *Manager) Start(ctx context.Context, ss store.SiteService, opts StartOptions) (SiteTunnelStatus, error) {
	if m == nil {
		return SiteTunnelStatus{}, errors.New("tunnel manager unavailable")
	}
	binPath, _ := m.resolveBinary()
	if binPath == "" {
		return m.Status(ss.ID), ErrBinaryNotFound
	}
	tok := strings.TrimSpace(opts.TunnelToken)
	isNamed := tok != ""
	if isNamed && strings.ContainsAny(tok, " \t\r\n\x00") {
		return m.Status(ss.ID), errors.New("invalid Cloudflare Tunnel token")
	}
	httpPort, tlsPort := 80, 443
	m.mu.RLock()
	if m.vhostPortsFn != nil {
		httpPort, tlsPort = m.vhostPortsFn()
	}
	m.mu.RUnlock()
	targetURL, hostHeader, insecureTLS, err := buildLocalTargetWithPorts(ss, httpPort, tlsPort)
	if err != nil && !isNamed {
		return m.Status(ss.ID), err
	}
	protocol := pickStr(strings.EqualFold(strings.TrimSpace(opts.Protocol), "quic"), "quic", "http2")

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return m.Status(ss.ID), errors.New("tunnel manager closed")
	}
	if cur, ok := m.tunnels[ss.ID]; ok && (cur.State == StateStarting || cur.State == StateRunning) {
		m.mu.Unlock()
		return m.Status(ss.ID), ErrTunnelAlreadyRunning
	}
	tunnelCtx, tunnelCancel := context.WithCancel(m.closeCtx)
	entry := &activeTunnel{
		SiteTunnelStatus: SiteTunnelStatus{SiteID: ss.ID, State: StateStarting, Mode: pickStr(isNamed, ModeNamed, ModeQuick), TargetURL: targetURL, Protocol: protocol},
		cancel:           tunnelCancel, done: make(chan struct{}),
	}
	m.tunnels[ss.ID] = entry
	m.publishActiveLocked()
	syncFn := m.onSyncPublicURL
	m.wg.Add(1)
	m.mu.Unlock()

	args := []string{"tunnel", "--no-autoupdate"}
	if isNamed {
		args = append(args, "run", "--protocol", protocol)
	} else {
		args = append(args, "--protocol", protocol, "--url", targetURL)
		if hostHeader != "" {
			args = append(args, "--http-host-header", hostHeader)
		}
		if insecureTLS {
			args = append(args, "--no-tls-verify")
		}
	}

	pr, pw, err := os.Pipe()
	if err != nil {
		m.wg.Done()
		wasCanceled := tunnelCtx.Err() != nil
		entry.cancel()
		close(entry.done)
		if wasCanceled {
			m.mu.Lock()
			if m.tunnels[ss.ID] == entry {
				delete(m.tunnels, ss.ID)
				m.publishActiveLocked()
			}
			m.mu.Unlock()
		} else {
			m.updateEntry(ss.ID, entry, func(c *activeTunnel) bool {
				c.State, c.Error = StateError, sanitizeSecret(err.Error(), tok)
				return true
			})
		}
		return m.Status(ss.ID), err
	}
	cmd := exec.CommandContext(tunnelCtx, binPath, args...)
	configureParentDeath(cmd)
	cmd.WaitDelay = 3 * time.Second
	if isNamed {
		baseEnv := make([]string, 0, len(os.Environ())+1)
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "TUNNEL_TOKEN=") {
				baseEnv = append(baseEnv, kv)
			}
		}
		cmd.Env = append(baseEnv, "TUNNEL_TOKEN="+tok)
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		m.wg.Done()
		_, _ = pw.Close(), pr.Close()
		cleanErr := sanitizeSecret(err.Error(), tok)
		wasCanceled := tunnelCtx.Err() != nil
		entry.cancel()
		close(entry.done)
		if wasCanceled {
			m.mu.Lock()
			if m.tunnels[ss.ID] == entry {
				delete(m.tunnels, ss.ID)
				m.publishActiveLocked()
			}
			m.mu.Unlock()
		} else {
			m.updateEntry(ss.ID, entry, func(c *activeTunnel) bool { c.State, c.Error = StateError, cleanErr; return true })
		}
		return m.Status(ss.ID), fmt.Errorf("start cloudflared: %s", cleanErr)
	}
	attachParentDeath(cmd)
	_ = pw.Close()

	readyCh, lastErrLine := make(chan string, 1), ""
	go func() {
		defer m.wg.Done()
		defer close(entry.done)
		defer pr.Close()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
		sentReady := false
		for sc.Scan() {
			line := sanitizeSecret(strings.TrimSpace(sc.Text()), tok)
			if line == "" {
				continue
			}
			lower := strings.ToLower(line)
			if !sentReady {
				if isNamed && (strings.Contains(lower, "registered tunnel connection") || (strings.Contains(lower, "connection ") && strings.Contains(lower, " registered"))) {
					sentReady = true
					readyCh <- strings.TrimSpace(ss.PublicURL)
				} else if !isNamed {
					if match := quickTunnelURLRE.FindString(line); match != "" {
						sentReady = true
						readyCh <- match
					}
				}
			}
			if strings.Contains(lower, "err") || strings.Contains(lower, "fail") || strings.Contains(lower, "unable") {
				lastErrLine = line
			}
		}
		// Drain and close read end before cmd.Wait() to prevent pipe deadlock on ErrTooLong.
		_, _ = io.Copy(io.Discard, pr)
		_ = pr.Close()
		waitErr := cmd.Wait()
		needRestore, origURL := false, ""
		m.updateEntry(ss.ID, entry, func(cur *activeTunnel) bool {
			if cur.SyncedPublicURL {
				needRestore, origURL, cur.SyncedPublicURL = true, cur.OriginalPublicURL, false
			}
			if tunnelCtx.Err() != nil {
				delete(m.tunnels, ss.ID)
				return true
			}
			cur.State = StateError
			switch {
			case lastErrLine != "":
				cur.Error = sanitizeSecret(lastErrLine, tok)
			case waitErr != nil:
				cur.Error = sanitizeSecret(waitErr.Error(), tok)
			default:
				cur.Error = "cloudflared exited unexpectedly"
			}
			return true
		})
		if needRestore {
			restorePublicURL(syncFn, ss.ID, origURL)
		}
	}()

	timer := time.NewTimer(defaultStartTimeout)
	defer timer.Stop()
	select {
	case publicURL := <-readyCh:
		stillRunning := m.updateEntry(ss.ID, entry, func(cur *activeTunnel) bool {
			if cur.State != StateStarting {
				return false
			}
			cur.State, cur.PublicURL, cur.StartedAt, cur.Error = StateRunning, publicURL, time.Now().UTC().UnixMilli(), ""
			return true
		})
		if !stillRunning {
			st := m.Status(ss.ID)
			if st.Error != "" {
				return st, errors.New(st.Error)
			}
			return st, errors.New("cloudflared exited immediately after startup")
		}
		if !isNamed && opts.SyncPublicURL && syncFn != nil {
			if err := syncFn(ctx, ss.ID, publicURL); err != nil {
				logutil.Warnf("cftunnel: sync public_url for site %s failed: %v", ss.ID, err)
			} else if !m.updateEntry(ss.ID, entry, func(cur *activeTunnel) bool {
				if cur.State != StateRunning {
					return false
				}
				cur.SyncedPublicURL, cur.OriginalPublicURL = true, ss.PublicURL
				return true
			}) {
				restorePublicURL(syncFn, ss.ID, ss.PublicURL)
			}
		}
		return m.Status(ss.ID), nil
	case <-entry.done:
		diag := sanitizeSecret(lastErrLine, tok)
		if diag == "" {
			diag = pickStr(isNamed, "cloudflared exited before registering tunnel connection", "cloudflared exited before returning a trycloudflare.com URL")
		}
		return m.Status(ss.ID), errors.New(diag)
	case <-timer.C:
		m.stopEntry(ss.ID, entry)
		return m.Status(ss.ID), fmt.Errorf("timed out after %s waiting for Cloudflare %s", defaultStartTimeout, pickStr(isNamed, "Named Tunnel connection", "Quick Tunnel URL"))
	case <-ctx.Done():
		m.stopEntry(ss.ID, entry)
		return m.Status(ss.ID), ctx.Err()
	}
}

func (m *Manager) stopEntry(siteID string, target *activeTunnel) {
	if m == nil || siteID == "" || target == nil {
		return
	}
	m.mu.Lock()
	cur, ok := m.tunnels[siteID]
	if !ok || cur != target {
		m.mu.Unlock()
		return
	}
	if cur.State == StateError {
		delete(m.tunnels, siteID)
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	cur.cancel()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-cur.done:
	case <-timer.C:
	}
}

func (m *Manager) Stop(siteID string) SiteTunnelStatus {
	if m == nil || siteID == "" {
		return SiteTunnelStatus{SiteID: siteID, State: StateStopped}
	}
	m.mu.Lock()
	entry, ok := m.tunnels[siteID]
	if ok && entry.State == StateError {
		delete(m.tunnels, siteID)
		ok = false
	}
	m.mu.Unlock()
	if ok {
		entry.cancel()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-entry.done:
		case <-timer.C:
		}
	}
	return m.Status(siteID)
}
