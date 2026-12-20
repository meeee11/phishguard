package mailer

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strconv"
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
	allowPrivate := s.relayHints && allowPrivateRelay.Load()
	dialHost, dialPort, err := net.SplitHostPort(s.addr)
	if err != nil {
		dialHost = s.host
		dialPort = strconv.Itoa(s.port)
	}
	addrs, err := safeweb.ResolveHost(ctx, dialHost, allowPrivate)
	if err != nil {
		return nil, nil, &PreDataError{fmt.Errorf("目标地址被拒绝或解析失败: %w", err)}
	}
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	var conn net.Conn
	var dialErr error
	for _, a := range addrs {
		conn, dialErr = dialer.DialContext(ctx, "tcp", net.JoinHostPort(a.String(), dialPort))
		if dialErr == nil {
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
	defer stop()

	var client *smtp.Client
	if s.implicitTLS {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: s.host, ClientSessionCache: s.tlsCache})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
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
			if err := client.StartTLS(&tls.Config{ServerName: s.host, InsecureSkipVerify: !s.verifyPeer}); err != nil {
				return fail("STARTTLS握手失败: %w", err)
			}
		}
	}
	if s.username != "" && s.password != "" {
		if err := client.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
			return fail("认证失败: %w", err)
		}
	}
	return client, conn, nil
}

func sendOnOpenClient(client *smtp.Client, s smtpSession, recipients []string, msg Message) error {
	if err := client.Mail(s.from); err != nil {
		if s.relayHints {
			return &PreDataError{fmt.Errorf("MAIL FROM失败(请检查发件人地址是否与SMTP用户名一致): %w", err)}
		}
		return &PreDataError{fmt.Errorf("MAIL FROM失败: %w", err)}
	}
	for _, recipient := range recipients {
		if err := client.Rcpt(recipient); err != nil {
			return &RecipientError{fmt.Errorf("RCPT TO <%s>失败: %w", recipient, err)}
		}
	}
	w, err := client.Data()
	if err != nil {
		return &PreDataError{fmt.Errorf("DATA命令失败: %w", err)}
	}
	if err := WriteMIMEMessage(w, msg); err != nil {
		_ = w.Close()
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("发送邮件失败: %w", err)
	}
	return nil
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
	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	case <-ctx.Done():
		return &PreDataError{ctx.Err()}
	}
	rc := r.acquireIdle()
	reused := rc != nil
	rc, err := r.sendOnce(ctx, rc, to, msg, reused)
	if err != nil && reused {
		if _, ok := err.(*PreDataError); ok {
			rc.close(false)
			rc, err = r.sendOnce(ctx, nil, to, msg, false)
		}
	}
	if rc != nil {
		r.releaseIdle(rc)
	}
	return err
}

func (r *RelaySender) sendOnce(ctx context.Context, rc *relayConn, to []string, msg Message, reused bool) (*relayConn, error) {
	deadline := cappedDeadline(ctx, smtpDeadlineFor(msg.Size()))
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
	defer stop()

	if reused {
		if err := rc.client.Reset(); err != nil {
			rc.close(false)
			return nil, &PreDataError{fmt.Errorf("SMTP RSET失败: %w", err)}
		}
	}
	if err := sendOnOpenClient(rc.client, r.cfg, to, msg); err != nil {
		if _, ok := err.(*RecipientError); ok {
			if rc.client.Reset() != nil {
				rc.close(false)
				return nil, err
			}
			rc.lastUsed = time.Now()
			_ = rc.conn.SetDeadline(time.Now().Add(relayMaxConnIdle + 10*time.Second))
			return rc, err
		}
		rc.close(false)
		return nil, err
	}
	rc.sentCount++
	rc.lastUsed = time.Now()
	_ = rc.conn.SetDeadline(time.Now().Add(relayMaxConnIdle + 10*time.Second))
	return rc, nil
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
		recipients: []string{recipient}, startTLS: "opportunistic",
	}
}
