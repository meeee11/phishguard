package mailer

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"fishtool/pkg/safeweb"
)

var allowPrivateRelay atomic.Bool

func init() { allowPrivateRelay.Store(true) }

// SetAllowPrivateRelay toggles whether SMTP relay hosts may resolve to private/loopback IPs.
// Direct-MX lookups always disallow private/loopback/metadata addresses; cloud metadata ranges
// are always blocked regardless of this setting.
func SetAllowPrivateRelay(allow bool) { allowPrivateRelay.Store(allow) }

type smtpSession struct {
	addr, host         string
	port               int
	heloName           string
	from               string
	recipients         []string
	implicitTLS        bool
	startTLS           string
	verifyPeer         bool
	username, password string
	relayHints         bool
	tlsCache           tls.ClientSessionCache
}

func checkAuthTLS(username, password, tlsMode string) error {
	if username != "" && password != "" && tlsMode != "tls" && tlsMode != "starttls" {
		return fmt.Errorf("SMTP认证需要启用TLS或STARTTLS加密，当前tls_mode=%q", tlsMode)
	}
	return nil
}

func defaultHelo(helo string) string {
	if helo == "" {
		return "localhost"
	}
	return helo
}

func cappedDeadline(ctx context.Context, d time.Duration) time.Time {
	deadline := time.Now().Add(d)
	if ctxD, ok := ctx.Deadline(); ok && ctxD.Before(deadline) {
		return ctxD
	}
	return deadline
}

func dialSMTPSession(ctx context.Context, s smtpSession, deadline time.Time) (*smtp.Client, net.Conn, error) {
	dialCtx, dialCancel := context.WithDeadline(ctx, deadline)
	defer dialCancel()

	allowPrivate := s.relayHints && allowPrivateRelay.Load()
	dialHost, dialPort, err := net.SplitHostPort(s.addr)
	if err != nil {
		dialHost = s.host
		dialPort = strconv.Itoa(s.port)
	}
	addrs, err := safeweb.ResolveHost(dialCtx, dialHost, allowPrivate)
	if err != nil {
		return nil, nil, &PreDataError{fmt.Errorf("目标地址被拒绝或解析失败: %w", err)}
	}
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	var conn net.Conn
	var dialErr error
	for _, a := range addrs {
		conn, dialErr = dialer.DialContext(dialCtx, "tcp", net.JoinHostPort(a.String(), dialPort))
		if dialErr == nil {
			break
		}
		if dialCtx.Err() != nil {
			break
		}
	}
	if dialErr != nil || conn == nil {
		if dialErr == nil {
			dialErr = fmt.Errorf("no dialable address for %s", dialHost)
		}
		return nil, nil, &PreDataError{fmt.Errorf("连接失败: %w", dialErr)}
	}
	if err := conn.SetDeadline(deadline); err != nil {
		_ = conn.Close()
		return nil, nil, &PreDataError{fmt.Errorf("设置SMTP超时失败: %w", err)}
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	stopHandled := false
	defer func() {
		if !stopHandled {
			stop()
		}
	}()

	var client *smtp.Client
	if s.implicitTLS {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: s.host, ClientSessionCache: s.tlsCache})
		if err := tlsConn.HandshakeContext(dialCtx); err != nil {
			_ = conn.Close()
			return nil, nil, &PreDataError{fmt.Errorf("TLS直连失败(端口%d通常为STARTTLS而非TLS): %w", s.port, err)}
		}
		client, err = smtp.NewClient(tlsConn, s.host)
	} else {
		client, err = smtp.NewClient(conn, s.host)
	}
	if err != nil {
		_ = conn.Close()
		return nil, nil, &PreDataError{fmt.Errorf("SMTP握手失败: %w", err)}
	}
	fail := func(format string, args ...any) (*smtp.Client, net.Conn, error) {
		_ = client.Close()
		return nil, nil, &PreDataError{fmt.Errorf(format, args...)}
	}
	if err := client.Hello(s.heloName); err != nil {
		return fail("EHLO失败: %w", err)
	}
	switch s.startTLS {
	case "required":
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fail("STARTTLS失败: 服务器未声明支持STARTTLS")
		}
		if err := client.StartTLS(&tls.Config{ServerName: s.host, ClientSessionCache: s.tlsCache}); err != nil {
			return fail("STARTTLS失败: %w", err)
		}
	case "opportunistic":
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: s.host, InsecureSkipVerify: !s.verifyPeer, ClientSessionCache: s.tlsCache}); err != nil {
				return fail("STARTTLS握手失败: %w", err)
			}
		}
	}
	if s.username != "" && s.password != "" {
		if err := client.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
			return fail("认证失败: %w", err)
		}
	}
	stopHandled = true
	if !stop() {
		// Context already canceled; the AfterFunc goroutine may race with future conn reuse.
		_ = client.Close()
		return nil, nil, &PreDataError{cmp.Or(ctx.Err(), context.Canceled)}
	}
	return client, conn, nil
}

func sendPreparedOnOpenClient(client *smtp.Client, s smtpSession, recipients []string, prepared *preparedMIME) error {
	from := BareEmailAddress(s.from)
	// Fast path: RFC 2920 SMTP PIPELINING collapses MAIL FROM + RCPT TO + DATA
	// from 3 serial network RTTs down to 1 single flush for single-recipient mail.
	if len(recipients) == 1 && client.Text != nil {
		if ok, _ := client.Extension("PIPELINING"); ok {
			rcpt := BareEmailAddress(recipients[0])
			return sendPreparedPipelined(client, s, from, rcpt, prepared)
		}
	}
	if err := client.Mail(from); err != nil {
		if s.relayHints {
			return &PreDataError{fmt.Errorf("MAIL FROM失败(请检查发件人地址是否与SMTP用户名一致): %w", err)}
		}
		return &PreDataError{fmt.Errorf("MAIL FROM失败: %w", err)}
	}
	for _, recipient := range recipients {
		rcpt := BareEmailAddress(recipient)
		if err := client.Rcpt(rcpt); err != nil {
			var tpErr *textproto.Error
			if errors.As(err, &tpErr) && tpErr.Code >= 500 && tpErr.Code < 600 {
				return &RecipientError{
					Code:      tpErr.Code,
					ServerMsg: tpErr.Msg,
					Err:       fmt.Errorf("RCPT TO <%s>失败: %w", rcpt, err),
				}
			}
			return &PreDataError{fmt.Errorf("RCPT TO <%s>失败: %w", rcpt, err)}
		}
	}
	w, err := client.Data()
	if err != nil {
		return &PreDataError{fmt.Errorf("DATA命令失败: %w", err)}
	}
	if err := prepared.writeTo(w); err != nil {
		// NEVER call w.Close() on write failure: net/smtp's DataCloser.Close() transmits
		// "\r\n.\r\n", committing a blank or truncated email to the recipient. Let the
		// caller abort the connection via client.Close() instead.
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}
	return nil
}

func sendPreparedPipelined(client *smtp.Client, s smtpSession, from, rcpt string, prepared *preparedMIME) error {
	if strings.ContainsAny(from, "\r\n") || strings.ContainsAny(rcpt, "\r\n") {
		return &PreDataError{errors.New("invalid CRLF in SMTP address")}
	}
	mailCmd := "MAIL FROM:<" + from + ">"
	if ok, _ := client.Extension("8BITMIME"); ok {
		mailCmd += " BODY=8BITMIME"
	}
	if ok, _ := client.Extension("SMTPUTF8"); ok {
		mailCmd += " SMTPUTF8"
	}
	// Queue all 3 commands in one buffered TCP write (RFC 2920 §3.1).
	bw := client.Text.W
	if _, err := bw.WriteString(mailCmd + "\r\nRCPT TO:<" + rcpt + ">\r\nDATA\r\n"); err != nil {
		return &PreDataError{fmt.Errorf("SMTP流水线写入失败: %w", err)}
	}
	if err := bw.Flush(); err != nil {
		return &PreDataError{fmt.Errorf("SMTP流水线发送失败: %w", err)}
	}
	_, _, mailErr := client.Text.ReadResponse(250)
	_, _, rcptErr := client.Text.ReadResponse(25)
	_, _, dataErr := client.Text.ReadResponse(354)
	if mailErr != nil {
		if s.relayHints {
			return &PreDataError{fmt.Errorf("MAIL FROM失败(请检查发件人地址是否与SMTP用户名一致): %w", mailErr)}
		}
		return &PreDataError{fmt.Errorf("MAIL FROM失败: %w", mailErr)}
	}
	if rcptErr != nil {
		var tpErr *textproto.Error
		if errors.As(rcptErr, &tpErr) && tpErr.Code >= 500 && tpErr.Code < 600 {
			return &RecipientError{
				Code:      tpErr.Code,
				ServerMsg: tpErr.Msg,
				Err:       fmt.Errorf("RCPT TO <%s>失败: %w", rcpt, rcptErr),
			}
		}
		return &PreDataError{fmt.Errorf("RCPT TO <%s>失败: %w", rcpt, rcptErr)}
	}
	if dataErr != nil {
		return &PreDataError{fmt.Errorf("DATA命令失败: %w", dataErr)}
	}
	dw := client.Text.DotWriter()
	if err := prepared.writeTo(dw); err != nil {
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := dw.Close(); err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}
	if _, _, err := client.Text.ReadResponse(250); err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}
	return nil
}

func sendOnOpenClient(client *smtp.Client, s smtpSession, recipients []string, msg Message) error {
	// Prepare MIME + DKIM signature BEFORE initiating SMTP DATA so signing/encoding errors
	// never open a DATA transaction and can safely be retried as PreDataError.
	prepared, err := prepareMIMEMessage(msg)
	if err != nil {
		return &PreDataError{err}
	}
	defer prepared.release()
	return sendPreparedOnOpenClient(client, s, recipients, prepared)
}

func runSMTPSession(ctx context.Context, s smtpSession, msg Message) error {
	client, conn, err := dialSMTPSession(ctx, s, cappedDeadline(ctx, smtpDeadlineFor(msg.Size())))
	if err != nil {
		return err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	if err := sendOnOpenClient(client, s, s.recipients, msg); err != nil {
		return err
	}
	_ = client.Quit()
	return nil
}

type ProbeResult struct {
	DurationMs int64  `json:"duration_ms"`
	TLSActive  bool   `json:"tls_active"`
	TLSVersion string `json:"tls_version,omitempty"`
}

func ProbeSMTPContext(ctx context.Context, host string, port int, username, password, tlsMode, heloName string) (ProbeResult, error) {
	started := time.Now()
	if err := checkAuthTLS(username, password, tlsMode); err != nil {
		return ProbeResult{DurationMs: time.Since(started).Milliseconds()}, err
	}
	s := relaySession(host, port, username, password, tlsMode, defaultHelo(heloName), "", nil)
	client, conn, err := dialSMTPSession(ctx, s, cappedDeadline(ctx, 30*time.Second))
	if err != nil {
		return ProbeResult{DurationMs: time.Since(started).Milliseconds()}, err
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	res := ProbeResult{}
	if state, ok := client.TLSConnectionState(); ok {
		res.TLSActive, res.TLSVersion = true, tls.VersionName(state.Version)
	}
	if err := client.Noop(); err != nil {
		res.DurationMs = time.Since(started).Milliseconds()
		return res, fmt.Errorf("NOOP失败: %w", err)
	}
	_ = client.Quit()
	res.DurationMs = time.Since(started).Milliseconds()
	return res, nil
}

const (
	relayMaxMessagesPerConn = 50
	relayMaxConnIdle        = 30 * time.Second
	relayDefaultMaxConns    = 8
)

type relayConn struct {
	client    *smtp.Client
	conn      net.Conn
	sentCount int
	lastUsed  time.Time
	dirty     bool
}

func (rc *relayConn) close(polite bool) {
	if rc == nil || rc.client == nil {
		return
	}
	if polite {
		if rc.conn != nil {
			_ = rc.conn.SetDeadline(time.Now().Add(5 * time.Second))
		}
		_ = rc.client.Quit()
	}
	_ = rc.client.Close()
	rc.client, rc.conn, rc.sentCount = nil, nil, 0
}

type RelaySender struct {
	cfg    smtpSession
	mu     sync.Mutex
	idle   []*relayConn
	closed bool
	sem    chan struct{}
}

func NewRelaySender(host string, port int, username, password, tlsMode, heloName, fromAddress string) (*RelaySender, error) {
	if err := checkAuthTLS(username, password, tlsMode); err != nil {
		return nil, err
	}
	cfg := relaySession(host, port, username, password, tlsMode, defaultHelo(heloName), fromAddress, nil)
	cfg.tlsCache = tls.NewLRUClientSessionCache(64)
	return &RelaySender{cfg: cfg, sem: make(chan struct{}, relayDefaultMaxConns)}, nil
}

func (r *RelaySender) acquireIdle() *relayConn {
	r.mu.Lock()
	var expired []*relayConn
	var picked *relayConn
	for len(r.idle) > 0 {
		n := len(r.idle) - 1
		rc := r.idle[n]
		r.idle[n], r.idle = nil, r.idle[:n]
		if rc.sentCount >= relayMaxMessagesPerConn || time.Since(rc.lastUsed) >= relayMaxConnIdle {
			expired = append(expired, rc)
			continue
		}
		picked = rc
		break
	}
	r.mu.Unlock()
	for _, rc := range expired {
		rc.close(true)
	}
	return picked
}

func (r *RelaySender) releaseIdle(rc *relayConn) {
	if rc == nil || rc.client == nil {
		return
	}
	if rc.sentCount >= relayMaxMessagesPerConn {
		rc.close(true)
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		rc.close(true)
		return
	}
	r.idle = append(r.idle, rc)
	r.mu.Unlock()
}

func (r *RelaySender) Send(ctx context.Context, to []string, msg Message) error {
	// Build MIME + DKIM signature BEFORE acquiring an SMTP connection slot so CPU/RSA work
	// never starves network concurrency and stale-conn retries never re-encode or re-sign.
	prepared, err := prepareMIMEMessage(msg)
	if err != nil {
		return &PreDataError{err}
	}
	defer prepared.release()

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return &PreDataError{ctx.Err()}
	}
	rc := r.acquireIdle()
	reused := rc != nil
	msgSize := msg.Size()
	rc, err = r.sendOnce(ctx, rc, to, prepared, msgSize, reused)
	if err != nil && reused {
		if _, ok := err.(*PreDataError); ok {
			rc.close(false)
			rc, err = r.sendOnce(ctx, nil, to, prepared, msgSize, false)
		}
	}
	if rc != nil {
		r.releaseIdle(rc)
	}
	return err
}

func (r *RelaySender) sendOnce(ctx context.Context, rc *relayConn, to []string, prepared *preparedMIME, msgSize int, reused bool) (*relayConn, error) {
	deadline := cappedDeadline(ctx, smtpDeadlineFor(msgSize))
	if rc == nil {
		client, conn, err := dialSMTPSession(ctx, r.cfg, deadline)
		if err != nil {
			return nil, err
		}
		rc = &relayConn{client: client, conn: conn}
	} else if err := rc.conn.SetDeadline(deadline); err != nil {
		rc.close(false)
		return nil, &PreDataError{fmt.Errorf("设置SMTP超时失败: %w", err)}
	}
	conn := rc.conn
	stop := context.AfterFunc(ctx, func() {
		if conn != nil {
			_ = conn.SetDeadline(time.Now())
		}
	})
	stopHandled := false
	defer func() {
		if !stopHandled {
			stop()
		}
	}()

	if reused && rc.dirty {
		if err := rc.client.Reset(); err != nil {
			rc.close(false)
			return nil, &PreDataError{fmt.Errorf("SMTP RSET失败: %w", err)}
		}
		rc.dirty = false
	}
	if err := sendPreparedOnOpenClient(rc.client, r.cfg, to, prepared); err != nil {
		if _, ok := err.(*RecipientError); ok {
			stopHandled = true
			if !stop() || rc.client.Reset() != nil {
				rc.close(false)
				return nil, err
			}
			rc.dirty = false
			rc.lastUsed = time.Now()
			_ = rc.conn.SetDeadline(time.Now().Add(relayMaxConnIdle + 10*time.Second))
			return rc, err
		}
		rc.close(false)
		return nil, err
	}
	stopHandled = true
	if !stop() {
		// Context already canceled: the AfterFunc goroutine may fire SetDeadline(time.Now())
		// asynchronously after releaseIdle. Never return this connection to the idle pool.
		rc.close(false)
		return nil, nil
	}
	rc.dirty = false
	rc.sentCount++
	rc.lastUsed = time.Now()
	_ = rc.conn.SetDeadline(time.Now().Add(relayMaxConnIdle + 10*time.Second))
	return rc, nil
}

// RelayPool caches persistent RelaySender pools across scheduled campaign batches
// keyed by account ID + config fingerprint, automatically replacing senders when
// credentials or endpoints change and reaping idle connections on Close/Evict.
type RelayPool struct {
	mu      sync.Mutex
	entries map[string]relayPoolEntry
	closed  bool
}

type relayPoolEntry struct {
	fingerprint string
	sender      *RelaySender
}

func NewRelayPool() *RelayPool {
	return &RelayPool{entries: make(map[string]relayPoolEntry)}
}

func relayConfigFingerprint(host string, port int, username, password, tlsMode, heloName, fromAddress string) string {
	h := sha256.New()
	for _, part := range []string{host, strconv.Itoa(port), username, password, tlsMode, heloName, fromAddress} {
		_, _ = h.Write([]byte(part))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p *RelayPool) Get(accountID, host string, port int, username, password, tlsMode, heloName, fromAddress string) (*RelaySender, error) {
	if p == nil || accountID == "" {
		return NewRelaySender(host, port, username, password, tlsMode, heloName, fromAddress)
	}
	fp := relayConfigFingerprint(host, port, username, password, tlsMode, heloName, fromAddress)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return NewRelaySender(host, port, username, password, tlsMode, heloName, fromAddress)
	}
	if ent, ok := p.entries[accountID]; ok && ent.fingerprint == fp {
		p.mu.Unlock()
		return ent.sender, nil
	}
	p.mu.Unlock()

	rs, err := NewRelaySender(host, port, username, password, tlsMode, heloName, fromAddress)
	if err != nil {
		return nil, err
	}
	var stale *RelaySender
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return rs, nil
	}
	if ent, ok := p.entries[accountID]; ok {
		if ent.fingerprint == fp {
			p.mu.Unlock()
			rs.Close()
			return ent.sender, nil
		}
		stale = ent.sender
	}
	p.entries[accountID] = relayPoolEntry{fingerprint: fp, sender: rs}
	p.mu.Unlock()
	if stale != nil {
		stale.Close()
	}
	return rs, nil
}

func (p *RelayPool) Evict(accountID string) {
	if p == nil || accountID == "" {
		return
	}
	p.mu.Lock()
	ent, ok := p.entries[accountID]
	if ok {
		delete(p.entries, accountID)
	}
	p.mu.Unlock()
	if ok && ent.sender != nil {
		ent.sender.Close()
	}
}

func (p *RelayPool) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	entries := p.entries
	p.entries = nil
	p.mu.Unlock()
	for _, ent := range entries {
		if ent.sender != nil {
			ent.sender.Close()
		}
	}
}

var (
	directMXTLSCache = tls.NewLRUClientSessionCache(128)
	directMXPoolMu   sync.Mutex
	directMXPools    = map[string]*RelaySender{}
)

// getDirectMXSender returns a short-lived pooled connection manager per (MX addr, heloName)
// so DirectMX batches sending to the same corporate domain reuse open TCP+STARTTLS sessions.
func getDirectMXSender(heloName, addr, serverName, fromAddress string) *RelaySender {
	key := heloName + "\x00" + addr + "\x00" + serverName
	directMXPoolMu.Lock()
	defer directMXPoolMu.Unlock()
	if rs, ok := directMXPools[key]; ok {
		return rs
	}
	if len(directMXPools) >= 64 {
		for k, old := range directMXPools {
			old.Close()
			delete(directMXPools, k)
		}
	}
	cfg := mxSession(heloName, addr, serverName, fromAddress, "")
	rs := &RelaySender{cfg: cfg, sem: make(chan struct{}, 4)}
	directMXPools[key] = rs
	return rs
}

func runPooledMXSession(ctx context.Context, heloName, addr, serverName, fromAddress, recipient string, msg Message) error {
	rs := getDirectMXSender(heloName, addr, serverName, fromAddress)
	prepared, err := prepareMIMEMessage(msg)
	if err != nil {
		return &PreDataError{err}
	}
	defer prepared.release()

	select {
	case rs.sem <- struct{}{}:
		defer func() { <-rs.sem }()
	case <-ctx.Done():
		return &PreDataError{ctx.Err()}
	}
	s := mxSession(heloName, addr, serverName, fromAddress, recipient)
	rc := rs.acquireIdle()
	reused := rc != nil
	msgSize := msg.Size()
	sendOne := func(conn *relayConn, isReused bool) (*relayConn, error) {
		deadline := cappedDeadline(ctx, smtpDeadlineFor(msgSize))
		if conn == nil {
			client, nc, derr := dialSMTPSession(ctx, s, deadline)
			if derr != nil {
				return nil, derr
			}
			conn = &relayConn{client: client, conn: nc}
		} else if derr := conn.conn.SetDeadline(deadline); derr != nil {
			conn.close(false)
			return nil, &PreDataError{fmt.Errorf("设置SMTP超时失败: %w", derr)}
		}
		nc := conn.conn
		stop := context.AfterFunc(ctx, func() {
			if nc != nil {
				_ = nc.SetDeadline(time.Now())
			}
		})
		stopHandled := false
		defer func() {
			if !stopHandled {
				stop()
			}
		}()
		if isReused && conn.dirty {
			if rerr := conn.client.Reset(); rerr != nil {
				conn.close(false)
				return nil, &PreDataError{fmt.Errorf("SMTP RSET失败: %w", rerr)}
			}
			conn.dirty = false
		}
		if serr := sendPreparedOnOpenClient(conn.client, s, []string{recipient}, prepared); serr != nil {
			if _, ok := serr.(*RecipientError); ok {
				stopHandled = true
				if !stop() || conn.client.Reset() != nil {
					conn.close(false)
					return nil, serr
				}
				conn.dirty = false
				conn.lastUsed = time.Now()
				_ = conn.conn.SetDeadline(time.Now().Add(relayMaxConnIdle + 10*time.Second))
				return conn, serr
			}
			conn.close(false)
			return nil, serr
		}
		stopHandled = true
		if !stop() {
			conn.close(false)
			return nil, nil
		}
		conn.dirty = false
		conn.sentCount++
		conn.lastUsed = time.Now()
		_ = conn.conn.SetDeadline(time.Now().Add(relayMaxConnIdle + 10*time.Second))
		return conn, nil
	}
	rc, err = sendOne(rc, reused)
	if err != nil && reused {
		if _, ok := err.(*PreDataError); ok {
			rc.close(false)
			rc, err = sendOne(nil, false)
		}
	}
	if rc != nil {
		rs.releaseIdle(rc)
	}
	return err
}

func (r *RelaySender) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	toClose := r.idle
	r.idle = nil
	r.mu.Unlock()
	for _, rc := range toClose {
		rc.close(true)
	}
}

func relaySession(host string, port int, username, password, tlsMode, heloName, fromAddress string, to []string) smtpSession {
	startTLS := ""
	if tlsMode == "starttls" {
		startTLS = "required"
	}
	return smtpSession{
		addr: net.JoinHostPort(host, strconv.Itoa(port)), host: host, port: port,
		heloName: heloName, from: fromAddress, recipients: to,
		implicitTLS: tlsMode == "tls", startTLS: startTLS, verifyPeer: true,
		username: username, password: password, relayHints: true,
	}
}

func mxSession(heloName, addr, host, fromAddress, recipient string) smtpSession {
	return smtpSession{
		addr: addr, host: host, heloName: heloName, from: fromAddress,
		recipients: []string{recipient}, startTLS: "opportunistic", tlsCache: directMXTLSCache,
	}
}
