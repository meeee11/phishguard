package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	randv2 "math/rand/v2"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"sort"
	"strings"
	"sync"
	"time"

	"fishtool/pkg/i18n"
)

var (
	fastRandPool = sync.Pool{New: func() any {
		var seed [32]byte
		if _, err := rand.Read(seed[:]); err != nil {
			binary.LittleEndian.PutUint64(seed[:8], uint64(time.Now().UnixNano()))
		}
		return randv2.NewChaCha8(seed)
	}}
	mimeBufPool = sync.Pool{New: func() any {
		b := new(bytes.Buffer)
		b.Grow(4096)
		return b
	}}
	qpScratchPool = sync.Pool{New: func() any {
		b := make([]byte, 0, 4096)
		return &b
	}}
)

func getMIMEBuf() *bytes.Buffer {
	b := mimeBufPool.Get().(*bytes.Buffer)
	b.Reset()
	return b
}

func putMIMEBuf(b *bytes.Buffer) {
	if b != nil && b.Cap() <= 256*1024 {
		b.Reset()
		mimeBufPool.Put(b)
	}
}

func ReplaceVars(s string, vars map[string]string) string {
	if len(vars) == 0 || !strings.Contains(s, "{{") {
		return s
	}
	var b strings.Builder
	last, pos := 0, 0
	for {
		rel := strings.Index(s[pos:], "{{")
		if rel < 0 {
			break
		}
		start := pos + rel
		endRel := strings.Index(s[start+2:], "}}")
		if endRel < 0 {
			break
		}
		end := start + 2 + endRel
		innerRaw := s[start+2 : end]
		if nested := strings.Index(innerRaw, "{{"); nested >= 0 {
			pos = start + 2 + nested
			continue
		}
		key := strings.TrimSpace(innerRaw)
		key = strings.TrimSpace(strings.TrimPrefix(key, "."))
		val, ok := vars[key]
		if !ok {
			pos = end + 2
			continue
		}
		if b.Cap() == 0 {
			b.Grow(len(s) + len(s)/4)
		}
		b.WriteString(s[last:start])
		b.WriteString(val)
		last, pos = end+2, end+2
	}
	if last == 0 {
		return s
	}
	b.WriteString(s[last:])
	return b.String()
}

// BareEmailAddress extracts the bare addr-spec from an RFC 5322 address string
// (e.g. `"Alice <a@example.com>"` -> `"a@example.com"`), falling back to the
// trimmed input if parsing fails.
func BareEmailAddress(addr string) string {
	trimmed := strings.TrimSpace(addr)
	if trimmed == "" {
		return ""
	}
	if parsed, err := mail.ParseAddress(trimmed); err == nil && strings.TrimSpace(parsed.Address) != "" {
		return strings.TrimSpace(parsed.Address)
	}
	return trimmed
}

func SanitizeHeader(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
}

func FormatAddress(name, addr string) string {
	if name == "" {
		return addr
	}
	return (&mail.Address{Name: name, Address: addr}).String()
}

func randomHex(nBytes int) string {
	var raw [16]byte
	rng := fastRandPool.Get().(*randv2.ChaCha8)
	binary.LittleEndian.PutUint64(raw[:8], rng.Uint64())
	if nBytes > 8 {
		binary.LittleEndian.PutUint64(raw[8:], rng.Uint64())
	}
	fastRandPool.Put(rng)
	var dst [32]byte
	hex.Encode(dst[:nBytes*2], raw[:nBytes])
	return string(dst[:nBytes*2])
}

func AddressDomain(from string) string {
	if addr, err := mail.ParseAddress(from); err == nil {
		if _, dom, ok := strings.Cut(addr.Address, "@"); ok {
			if clean := strings.TrimSpace(dom); clean != "" && !strings.ContainsAny(clean, "<>()[]\\,;:\" \t\r\n") {
				return clean
			}
		}
	}
	return "localhost.localdomain"
}

type AttachmentData struct {
	Name, ContentType string
	Data, EncodedBody []byte
}

type InlineImage struct {
	ContentID, ContentType, Name string
	Data                         []byte
}

type Message struct {
	From, To, Subject, HTMLBody, TextBody string
	Attachments                           []AttachmentData
	InlineImages                          []InlineImage
	Headers                               map[string]string
	DKIM                                  *DKIMConfig
}

func (m Message) Size() int {
	n := 528 + len(m.From) + len(m.To) + 3*(len(m.Subject)+len(m.TextBody)+len(m.HTMLBody)) + (len(m.TextBody)+len(m.HTMLBody))/64
	for k, v := range m.Headers {
		n += len(k) + len(v) + 4
	}
	if m.DKIM != nil {
		n += 768
	}
	for _, att := range m.Attachments {
		if att.EncodedBody != nil {
			n += 300 + len(att.EncodedBody)
		} else {
			n += 300 + (len(att.Data)+56)/57*78
		}
	}
	for _, img := range m.InlineImages {
		n += 300 + (len(img.Data)+56)/57*78
	}
	return n
}

func EncodeAttachmentBody(data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	fullLines, rem := len(data)/57, len(data)%57
	outLen := fullLines * 78
	if rem > 0 {
		outLen += base64.StdEncoding.EncodedLen(rem) + 2
	}
	out := make([]byte, outLen)
	for i, src, dst := 0, 0, 0; i < fullLines; i, src, dst = i+1, src+57, dst+78 {
		base64.StdEncoding.Encode(out[dst:dst+76], data[src:src+57])
		out[dst+76], out[dst+77] = '\r', '\n'
	}
	if rem > 0 {
		dst := fullLines * 78
		remEnc := base64.StdEncoding.EncodedLen(rem)
		base64.StdEncoding.Encode(out[dst:dst+remEnc], data[fullLines*57:])
		out[dst+remEnc], out[dst+remEnc+1] = '\r', '\n'
	}
	return out
}

type mimePlan struct {
	now                                         time.Time
	hasMixed, hasInline, hasAlt                 bool
	singleCT, singleBody                        string
	outerBoundary, relatedBoundary, altBoundary string
	headers                                     []headerField
}

func buildMIMEPlan(m Message) mimePlan {
	now := time.Now()
	plan := mimePlan{
		now:       now,
		hasMixed:  len(m.Attachments) > 0,
		hasInline: len(m.InlineImages) > 0,
		hasAlt:    m.TextBody != "" && m.HTMLBody != "",
	}
	if !plan.hasAlt {
		if m.HTMLBody != "" {
			plan.singleCT, plan.singleBody = "text/html", m.HTMLBody
		} else {
			plan.singleCT, plan.singleBody = "text/plain", m.TextBody
		}
	}
	var topCT string
	topCTE := ""
	switch {
	case !plan.hasMixed && !plan.hasInline:
		if plan.hasAlt {
			plan.altBoundary = "=_boundary_" + randomHex(8)
			topCT = `multipart/alternative; boundary="` + plan.altBoundary + `"`
		} else {
			topCT = plan.singleCT + `; charset="UTF-8"`
			topCTE = "quoted-printable"
		}
	case !plan.hasMixed:
		plan.relatedBoundary = "=_related_" + randomHex(8)
		if plan.hasAlt {
			plan.altBoundary = "=_inner_" + randomHex(8)
			topCT = `multipart/related; boundary="` + plan.relatedBoundary + `"; type="multipart/alternative"`
		} else {
			topCT = `multipart/related; boundary="` + plan.relatedBoundary + `"; type="` + plan.singleCT + `"`
		}
	default:
		plan.outerBoundary = "=_outer_" + randomHex(8)
		if plan.hasAlt {
			plan.altBoundary = "=_inner_" + randomHex(8)
		}
		if plan.hasInline {
			plan.relatedBoundary = "=_related_" + randomHex(8)
		}
		topCT = `multipart/mixed; boundary="` + plan.outerBoundary + `"`
	}
	headers := make([]headerField, 0, 8+len(m.Headers))
	headers = append(headers,
		headerField{"MIME-Version", "1.0"},
		headerField{"Date", now.Format(time.RFC1123Z)},
		headerField{"Message-ID", "<" + randomHex(16) + "@" + AddressDomain(m.From) + ">"},
		headerField{"From", SanitizeHeader(m.From)},
		headerField{"To", SanitizeHeader(m.To)},
		headerField{"Subject", mime.QEncoding.Encode("utf-8", SanitizeHeader(m.Subject))},
	)
	headers = append(headers, sortedCustomHeaderFields(m.Headers)...)
	headers = append(headers, headerField{"Content-Type", topCT})
	if topCTE != "" {
		headers = append(headers, headerField{"Content-Transfer-Encoding", topCTE})
	}
	plan.headers = headers
	return plan
}

type preparedMIME struct {
	headBuf      *bytes.Buffer
	prefixBuf    *bytes.Buffer
	attHeaderBuf *bytes.Buffer
	attHeaders   [][]byte
	attBodies    [][]byte
	closing      string
}

func (p *preparedMIME) release() {
	if p == nil {
		return
	}
	putMIMEBuf(p.headBuf)
	putMIMEBuf(p.prefixBuf)
	putMIMEBuf(p.attHeaderBuf)
	p.headBuf, p.prefixBuf, p.attHeaderBuf = nil, nil, nil
}

func (p *preparedMIME) writeTo(w io.Writer) error {
	if _, err := w.Write(p.headBuf.Bytes()); err != nil {
		return err
	}
	if p.prefixBuf.Len() > 0 {
		if _, err := w.Write(p.prefixBuf.Bytes()); err != nil {
			return err
		}
	}
	for i := range p.attHeaders {
		if _, err := w.Write(p.attHeaders[i]); err != nil {
			return err
		}
		if len(p.attBodies[i]) > 0 {
			if _, err := w.Write(p.attBodies[i]); err != nil {
				return err
			}
		}
	}
	if p.closing != "" {
		_, err := io.WriteString(w, p.closing)
		return err
	}
	return nil
}

func prepareMIMEMessage(m Message) (*preparedMIME, error) {
	plan := buildMIMEPlan(m)
	p := &preparedMIME{
		prefixBuf: getMIMEBuf(),
		headBuf:   getMIMEBuf(),
	}
	writeMIMEBodyPrefix(p.prefixBuf, m, plan)

	if plan.hasMixed {
		p.attHeaderBuf = getMIMEBuf()
		p.attHeaders, p.attBodies = make([][]byte, len(m.Attachments)), make([][]byte, len(m.Attachments))
		offsets := make([][2]int, len(m.Attachments))
		for i, att := range m.Attachments {
			start := p.attHeaderBuf.Len()
			mt, mtParams := parseMediaTypeWithParams(att.ContentType, "application/octet-stream")
			mtParams["name"] = att.Name
			p.attHeaderBuf.WriteString("--" + plan.outerBoundary + "\r\nContent-Type: " + mime.FormatMediaType(mt, mtParams) +
				"\r\nContent-Disposition: " + mime.FormatMediaType("attachment", map[string]string{"filename": att.Name}) + "\r\nContent-Transfer-Encoding: base64\r\n\r\n")
			offsets[i] = [2]int{start, p.attHeaderBuf.Len()}
			if att.EncodedBody != nil {
				p.attBodies[i] = att.EncodedBody
			} else if len(att.Data) > 0 {
				p.attBodies[i] = EncodeAttachmentBody(att.Data)
			}
		}
		raw := p.attHeaderBuf.Bytes()
		for i, off := range offsets {
			p.attHeaders[i] = raw[off[0]:off[1]]
		}
		p.closing = "--" + plan.outerBoundary + "--\r\n"
	}

	var dkimHeader string
	if m.DKIM != nil {
		bh := getRelaxedBodyHasher()
		defer putRelaxedBodyHasher(bh)
		_, _ = bh.Write(p.prefixBuf.Bytes())
		for i := range p.attHeaders {
			_, _ = bh.Write(p.attHeaders[i])
			if len(p.attBodies[i]) > 0 {
				_, _ = bh.Write(p.attBodies[i])
			}
		}
		if p.closing != "" {
			_, _ = bh.Write([]byte(p.closing))
		}
		var err error
		if dkimHeader, err = signDKIM(m.DKIM, plan.headers, bh.Sum(), plan.now); err != nil {
			p.release()
			return nil, fmt.Errorf("DKIM 签名失败: %w", err)
		}
	}

	p.headBuf.WriteString(dkimHeader)
	for _, hf := range plan.headers {
		p.headBuf.WriteString(hf.name + ": " + hf.value + "\r\n")
	}
	p.headBuf.WriteString("\r\n")
	return p, nil
}

func writeMIMEMessage(w io.Writer, m Message) error {
	p, err := prepareMIMEMessage(m)
	if err != nil {
		return err
	}
	defer p.release()
	return p.writeTo(w)
}

func writeMIMEBodyPrefix(b *bytes.Buffer, m Message, plan mimePlan) {
	if !plan.hasMixed && !plan.hasInline && !plan.hasAlt {
		if plan.singleBody != "" {
			writeQuotedPrintable(b, plan.singleBody)
			b.WriteString("\r\n")
		}
		return
	}
	if plan.hasMixed {
		if plan.hasInline {
			b.WriteString("--" + plan.outerBoundary + "\r\nContent-Type: multipart/related; boundary=\"" + plan.relatedBoundary + `"; type="`)
			if plan.hasAlt {
				b.WriteString(`multipart/alternative"` + "\r\n\r\n")
			} else {
				b.WriteString(plan.singleCT + "\"\r\n\r\n")
			}
		} else if plan.hasAlt {
			b.WriteString("--" + plan.outerBoundary + "\r\nContent-Type: multipart/alternative; boundary=\"" + plan.altBoundary + "\"\r\n\r\n")
		} else {
			b.WriteString("--" + plan.outerBoundary + "\r\nContent-Type: " + plan.singleCT + "; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
			writeQuotedPrintable(b, plan.singleBody)
			b.WriteString("\r\n")
			return
		}
	}
	if plan.hasInline {
		if plan.hasAlt {
			b.WriteString("--" + plan.relatedBoundary + "\r\nContent-Type: multipart/alternative; boundary=\"" + plan.altBoundary + "\"\r\n\r\n")
		} else {
			b.WriteString("--" + plan.relatedBoundary + "\r\nContent-Type: " + plan.singleCT + "; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
			writeQuotedPrintable(b, plan.singleBody)
			b.WriteString("\r\n")
		}
	}
	if plan.hasAlt {
		for _, part := range [2][2]string{{"text/plain", m.TextBody}, {"text/html", m.HTMLBody}} {
			if part[1] != "" {
				b.WriteString("--" + plan.altBoundary + "\r\nContent-Type: " + part[0] + "; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
				writeQuotedPrintable(b, part[1])
				b.WriteString("\r\n")
			}
		}
		b.WriteString("--" + plan.altBoundary + "--\r\n")
	}
	if plan.hasInline {
		for _, img := range m.InlineImages {
			mt := parseMediaTypeOrDefault(img.ContentType, "image/png")
			name := img.Name
			if name == "" {
				name = "inline"
			}
			cid := strings.NewReplacer("<", "", ">", "").Replace(SanitizeHeader(img.ContentID))
			b.WriteString("--" + plan.relatedBoundary + "\r\nContent-Type: " + mime.FormatMediaType(mt, map[string]string{"name": name}) +
				"\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: " + mime.FormatMediaType("inline", map[string]string{"filename": name}) +
				"\r\nContent-ID: <" + cid + ">\r\n\r\n")
			b.Write(EncodeAttachmentBody(img.Data))
		}
		b.WriteString("--" + plan.relatedBoundary + "--\r\n")
	}
}

func parseMediaTypeOrDefault(ct, fallback string) string {
	mt, _ := parseMediaTypeWithParams(ct, fallback)
	return mt
}

func parseMediaTypeWithParams(ct, fallback string) (string, map[string]string) {
	if ct == "" {
		ct = fallback
	}
	if mt, params, err := mime.ParseMediaType(ct); err == nil {
		clean := make(map[string]string, len(params)+1)
		for k, v := range params {
			if k == "method" || k == "charset" {
				clean[k] = v
			}
		}
		return mt, clean
	}
	return "application/octet-stream", map[string]string{}
}

func writeQuotedPrintable(dst *bytes.Buffer, s string) {
	sp := qpScratchPool.Get().(*[]byte)
	buf := append((*sp)[:0], s...)
	w := quotedprintable.NewWriter(dst)
	_, _ = w.Write(buf)
	_ = w.Close()
	if cap(buf) <= 256*1024 {
		*sp = buf[:0]
		qpScratchPool.Put(sp)
	}
}

type PreDataError struct{ Err error }

func (e *PreDataError) Error() string { return e.Err.Error() }
func (e *PreDataError) Unwrap() error { return e.Err }

type RecipientError struct {
	Code      int
	ServerMsg string
	Err       error
}

func (e *RecipientError) Error() string { return e.Err.Error() }
func (e *RecipientError) Unwrap() error { return e.Err }

var errPermanentRecipientDomain = errors.New("permanent recipient domain failure")

func smtpDeadlineFor(msgSize int) time.Duration {
	return min(60*time.Second+time.Duration(msgSize>>20)*time.Second, 10*time.Minute)
}

func SendSMTPContext(ctx context.Context, host string, port int, username, password, tlsMode, heloName, fromAddress string, to []string, msg Message) error {
	if err := checkAuthTLS(username, password, tlsMode); err != nil {
		return err
	}
	return runSMTPSession(ctx, relaySession(host, port, username, password, tlsMode, defaultHelo(heloName), fromAddress, to), msg)
}

func SendDirectMX(ctx context.Context, heloName, fromAddress string, to []string, msg Message) error {
	fromAddress = BareEmailAddress(fromAddress)
	if heloName == "" {
		if at := strings.LastIndex(fromAddress, "@"); at >= 0 && at+1 < len(fromAddress) {
			heloName = fromAddress[at+1:]
		}
	}
	heloName = defaultHelo(heloName)

	var attemptErrs []string
	var safeRetryErrs []error
	for _, recipient := range to {
		recipient = BareEmailAddress(recipient)
		domain := recipient
		if at := strings.LastIndex(recipient, "@"); at >= 0 && at+1 < len(recipient) {
			domain = recipient[at+1:]
		}
		hosts, err := mxHosts(ctx, domain)
		if err != nil {
			if errors.Is(err, errPermanentRecipientDomain) {
				return &RecipientError{
					Code:      550,
					ServerMsg: err.Error(),
					Err:       fmt.Errorf("%s: MX 解析失败: %w", domain, err),
				}
			}
			pre := &PreDataError{fmt.Errorf("%s: MX 解析失败: %w", domain, err)}
			safeRetryErrs, attemptErrs = append(safeRetryErrs, pre), append(attemptErrs, pre.Error())
			continue
		}
		addrs := make([]string, len(hosts))
		for i, host := range hosts {
			addrs[i] = net.JoinHostPort(host, "25")
		}
		if err := deliverMXViaAddrs(ctx, heloName, fromAddress, recipient, msg, addrs); err != nil {
			var rcpt *RecipientError
			if errors.As(err, &rcpt) {
				return fmt.Errorf("直连 MX 收件人拒收: %w", err)
			}
			var pre *PreDataError
			if !errors.As(err, &pre) {
				return fmt.Errorf("直连 MX 投递失败(可能已部分投递，不再重试): %w", err)
			}
			safeRetryErrs, attemptErrs = append(safeRetryErrs, pre), append(attemptErrs, fmt.Sprintf("%s: %v", recipient, err))
		}
	}
	if len(attemptErrs) > 0 {
		return fmt.Errorf("直连 MX 投递失败: %s: %w", strings.Join(attemptErrs, "; "), errors.Join(safeRetryErrs...))
	}
	return nil
}

func deliverMXViaAddrs(ctx context.Context, heloName, fromAddress, recipient string, msg Message, addrs []string) error {
	var attempts []string
	var preDataErrs []error
	for _, addr := range addrs {
		serverName, _, err := net.SplitHostPort(addr)
		if err != nil {
			serverName = addr
		}
		sendErr := runSMTPSession(ctx, mxSession(heloName, addr, serverName, fromAddress, recipient), msg)
		if sendErr == nil {
			return nil
		}
		hint := ""
		if strings.Contains(strings.ToLower(sendErr.Error()), "sender domain is a local domain") {
			hint = " — " + i18n.T(ctx, "mailer.hint.sender_domain_local")
		}
		attempts = append(attempts, fmt.Sprintf("%s: %v%s", addr, sendErr, hint))
		var rcpt *RecipientError
		if errors.As(sendErr, &rcpt) {
			return fmt.Errorf("%s: %w", strings.Join(attempts, "; "), rcpt)
		}
		var pre *PreDataError
		if errors.As(sendErr, &pre) {
			preDataErrs = append(preDataErrs, pre)
			continue
		}
		return fmt.Errorf("%s", strings.Join(attempts, "; "))
	}
	return fmt.Errorf("直连 MX 投递失败: %s: %w", strings.Join(attempts, "; "), errors.Join(preDataErrs...))
}

type (
	mxCacheEntry struct {
		hosts   []string
		expires time.Time
	}
	mxInflight struct {
		done  chan struct{}
		hosts []string
		err   error
	}
)

var (
	mxCacheMu     sync.RWMutex
	mxCache       = map[string]mxCacheEntry{}
	mxInflightMu  sync.Mutex
	mxInflightMap = map[string]*mxInflight{}
)

func mxHosts(ctx context.Context, domain string) ([]string, error) {
	key := strings.ToLower(strings.TrimSpace(domain))
	mxCacheMu.RLock()
	if ent, ok := mxCache[key]; ok && time.Now().Before(ent.expires) {
		mxCacheMu.RUnlock()
		return ent.hosts, nil
	}
	mxCacheMu.RUnlock()

	mxInflightMu.Lock()
	if call, ok := mxInflightMap[key]; ok {
		mxInflightMu.Unlock()
		select {
		case <-call.done:
			return call.hosts, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &mxInflight{done: make(chan struct{})}
	mxInflightMap[key] = call
	mxInflightMu.Unlock()
	defer func() {
		mxInflightMu.Lock()
		delete(mxInflightMap, key)
		mxInflightMu.Unlock()
		close(call.done)
	}()

	// Detach singleflight DNS lookup from the leader's ctx cancellation so waiting goroutines aren't poisoned.
	dnsCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	records, err := net.DefaultResolver.LookupMX(dnsCtx, key)
	var hosts []string
	if err != nil || len(records) == 0 {
		if _, hostErr := net.DefaultResolver.LookupHost(dnsCtx, key); hostErr != nil {
			var dnsErr *net.DNSError
			if errors.As(hostErr, &dnsErr) && (dnsErr.IsNotFound || (!dnsErr.Temporary() && !dnsErr.Timeout())) {
				call.err = fmt.Errorf("无 MX 且域名不可解析: %w", errPermanentRecipientDomain)
			} else {
				call.err = fmt.Errorf("无 MX 且域名不可解析: %w", hostErr)
			}
			return nil, call.err
		}
		hosts = []string{key}
	} else {
		sort.Slice(records, func(i, j int) bool { return records[i].Pref < records[j].Pref })
		if len(records) == 1 && strings.TrimSuffix(strings.TrimSpace(records[0].Host), ".") == "" {
			call.err = fmt.Errorf("该域名配置了 Null MX（不接收邮件）: %w", errPermanentRecipientDomain)
			return nil, call.err
		}
		for _, r := range records {
			if h := strings.TrimSuffix(strings.TrimSpace(r.Host), "."); h != "" {
				hosts = append(hosts, h)
			}
		}
		if len(hosts) == 0 {
			call.err = fmt.Errorf("域名无有效 MX 主机: %w", errPermanentRecipientDomain)
			return nil, call.err
		}
	}

	mxCacheMu.Lock()
	if len(mxCache) >= 4096 {
		clear(mxCache)
	}
	mxCache[key] = mxCacheEntry{hosts: hosts, expires: time.Now().Add(5 * time.Minute)}
	mxCacheMu.Unlock()
	call.hosts = hosts
	return hosts, nil
}
