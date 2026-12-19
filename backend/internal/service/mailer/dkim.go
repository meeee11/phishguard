package mailer

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxCustomHeaders        = 16
	maxCustomHeaderNameLen  = 64
	maxCustomHeaderValueLen = 512
	minDKIMRSABits          = 1024
)

var (
	ErrTooManyCustomHeaders     = errors.New("too many custom headers")
	ErrInvalidCustomHeaderName  = errors.New("invalid custom header name")
	ErrDuplicateCustomHeader    = errors.New("duplicate custom header name")
	ErrReservedCustomHeader     = errors.New("reserved email header cannot be overridden")
	ErrInvalidCustomHeaderValue = errors.New("invalid custom header value")

	reservedHeaders = map[string]bool{
		"from": true, "to": true, "cc": true, "bcc": true, "subject": true, "date": true,
		"message-id": true, "mime-version": true, "content-type": true,
		"content-transfer-encoding": true, "content-disposition": true,
		"dkim-signature": true, "received": true, "return-path": true, "sender": true,
	}
	relaxedBodyHasherPool = sync.Pool{New: func() any { return &relaxedBodyHasher{h: sha256.New()} }}
)

type DKIMConfig struct {
	Domain, Selector, Algorithm, PrivateKeyPEM string
	Signer                                     crypto.Signer
}

func validateRSABits(k *rsa.PrivateKey) (*rsa.PrivateKey, string, error) {
	if k.N.BitLen() < minDKIMRSABits {
		return nil, "", fmt.Errorf("DKIM RSA key too short (%d bits, minimum %d)", k.N.BitLen(), minDKIMRSABits)
	}
	return k, "rsa-sha256", nil
}

func ParseDKIMPrivateKey(pemStr string) (crypto.Signer, string, error) {
	trimmed := strings.TrimSpace(pemStr)
	if trimmed == "" {
		return nil, "", errors.New("DKIM private key is empty")
	}
	block, _ := pem.Decode([]byte(trimmed))
	if block == nil {
		return nil, "", errors.New("DKIM private key is not valid PEM")
	}
	if rsaKey, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return validateRSABits(rsaKey)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, "", fmt.Errorf("parse DKIM private key (expected PKCS#1 RSA or PKCS#8 RSA/Ed25519): %w", err)
	}
	switch k := parsed.(type) {
	case *rsa.PrivateKey:
		return validateRSABits(k)
	case ed25519.PrivateKey:
		return k, "ed25519-sha256", nil
	default:
		return nil, "", fmt.Errorf("unsupported DKIM private key type %T (supported: RSA, Ed25519)", parsed)
	}
}

func DKIMPublicKeyTXTRecord(pemStr string) (string, error) {
	signer, _, err := ParseDKIMPrivateKey(pemStr)
	if err != nil {
		return "", err
	}
	switch k := signer.(type) {
	case *rsa.PrivateKey:
		der, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
		if err != nil {
			return "", fmt.Errorf("marshal RSA public key: %w", err)
		}
		return "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(der), nil
	case ed25519.PrivateKey:
		return "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey)), nil
	default:
		return "", fmt.Errorf("unsupported DKIM key type %T", signer)
	}
}

func validDNSLabels(s string, extra bool) bool {
	for _, label := range strings.Split(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || (extra && ((c >= 'A' && c <= 'Z') || c == '_'))) {
				return false
			}
		}
	}
	return true
}

func ValidDKIMDomain(domain string) bool {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	return d != "" && len(d) <= 253 && strings.Contains(d, ".") && validDNSLabels(d, false)
}

func ValidDKIMSelector(selector string) bool {
	s := strings.TrimSpace(selector)
	return s != "" && len(s) <= 63 && validDNSLabels(s, true)
}

func ValidateCustomHeaders(headers map[string]string) error {
	if len(headers) > maxCustomHeaders {
		return fmt.Errorf("%w (max %d)", ErrTooManyCustomHeaders, maxCustomHeaders)
	}
	seen := make(map[string]bool, len(headers))
	for rawName, rawVal := range headers {
		name := strings.TrimSpace(rawName)
		if !isValidHeaderName(name) {
			return fmt.Errorf("%w: %q", ErrInvalidCustomHeaderName, rawName)
		}
		lower := strings.ToLower(name)
		if seen[lower] {
			return fmt.Errorf("%w: %q", ErrDuplicateCustomHeader, name)
		}
		seen[lower] = true
		if reservedHeaders[lower] {
			return fmt.Errorf("%w: %q", ErrReservedCustomHeader, name)
		}
		if strings.ContainsAny(rawVal, "\r\n\x00") {
			return fmt.Errorf("%w: %s contains control newline/NUL", ErrInvalidCustomHeaderValue, name)
		}
		if val := strings.TrimSpace(rawVal); val == "" || len(val) > maxCustomHeaderValueLen {
			return fmt.Errorf("%w: %s length must be 1..%d", ErrInvalidCustomHeaderValue, name, maxCustomHeaderValueLen)
		}
	}
	return nil
}

func isValidHeaderName(name string) bool {
	if len(name) == 0 || len(name) > maxCustomHeaderNameLen || !((name[0] >= 'A' && name[0] <= 'Z') || (name[0] >= 'a' && name[0] <= 'z')) {
		return false
	}
	for i := 1; i < len(name); i++ {
		if c := name[i]; !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func NormalizeCustomHeaders(headers map[string]string) map[string]string {
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		if nk, nv := strings.TrimSpace(k), strings.TrimSpace(v); nk != "" && nv != "" {
			out[nk] = nv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func MergeCustomHeaders(base, override map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(override))
	lowerToKey := make(map[string]string, len(base)+len(override))
	for _, src := range []map[string]string{base, override} {
		for k, v := range src {
			nk, nv := strings.TrimSpace(k), strings.TrimSpace(v)
			if nk == "" || nv == "" {
				continue
			}
			lower := strings.ToLower(nk)
			if prev, exists := lowerToKey[lower]; exists {
				delete(out, prev)
			}
			out[nk], lowerToKey[lower] = nv, nk
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type headerField struct{ name, value string }

type relaxedBodyHasher struct {
	h                                   hash.Hash
	lineHasContent, pendingSpace, sawCR bool
	pendingEmptyLines                   int
}

func getRelaxedBodyHasher() *relaxedBodyHasher {
	r := relaxedBodyHasherPool.Get().(*relaxedBodyHasher)
	r.h.Reset()
	r.lineHasContent, r.pendingSpace, r.pendingEmptyLines, r.sawCR = false, false, 0, false
	return r
}

func putRelaxedBodyHasher(r *relaxedBodyHasher) {
	if r != nil {
		relaxedBodyHasherPool.Put(r)
	}
}

func (r *relaxedBodyHasher) Write(p []byte) (int, error) {
	var buf [1024]byte
	n := 0
	flush := func() {
		if n > 0 {
			_, _ = r.h.Write(buf[:n])
			n = 0
		}
	}
	emit := func(b byte) {
		buf[n] = b
		if n++; n == len(buf) {
			flush()
		}
	}
	emitCRLF := func() {
		if n+2 > len(buf) {
			flush()
		}
		buf[n], buf[n+1] = '\r', '\n'
		n += 2
	}
	endLine := func() {
		r.pendingSpace = false
		if r.lineHasContent {
			emitCRLF()
			r.lineHasContent = false
		} else {
			r.pendingEmptyLines++
		}
	}

	for i, plen := 0, len(p); i < plen; {
		if !r.sawCR && !r.pendingSpace && r.pendingEmptyLines == 0 {
			spanStart := i
			for i < plen {
				if b := p[i]; b > ' ' {
					r.lineHasContent = true
					i++
				} else if b == '\r' && i+1 < plen && p[i+1] == '\n' && r.lineHasContent {
					r.lineHasContent = false
					i += 2
				} else {
					break
				}
			}
			if i > spanStart {
				flush()
				_, _ = r.h.Write(p[spanStart:i])
				if i == plen {
					return plen, nil
				}
			}
		}

		b := p[i]
		i++
		switch b {
		case '\r':
			if r.sawCR {
				endLine()
			}
			r.sawCR = true
			continue
		case '\n':
			r.sawCR = false
			endLine()
			continue
		}
		if r.sawCR {
			r.sawCR = false
			endLine()
		}
		if b == ' ' || b == '\t' {
			r.pendingSpace = true
			continue
		}
		if !r.lineHasContent {
			for ; r.pendingEmptyLines > 0; r.pendingEmptyLines-- {
				emitCRLF()
			}
			r.lineHasContent = true
		}
		if r.pendingSpace {
			emit(' ')
			r.pendingSpace = false
		}
		emit(b)
	}
	flush()
	return len(p), nil
}

func (r *relaxedBodyHasher) Sum() []byte {
	if r.lineHasContent {
		_, _ = r.h.Write([]byte("\r\n"))
		r.lineHasContent = false
	}
	return r.h.Sum(nil)
}

func canonicalizeRelaxedHeader(name, value string) string {
	var b strings.Builder
	b.Grow(len(name) + 1 + len(value))
	b.WriteString(strings.ToLower(strings.TrimSpace(name)))
	b.WriteByte(':')
	inWSP, started := false, false
	for i := 0; i < len(value); i++ {
		switch c := value[i]; c {
		case '\r', '\n':
		case ' ', '\t':
			if started {
				inWSP = true
			}
		default:
			if inWSP {
				b.WriteByte(' ')
				inWSP = false
			}
			b.WriteByte(c)
			started = true
		}
	}
	return b.String()
}

func signDKIM(cfg *DKIMConfig, headers []headerField, bodyHash []byte, now time.Time) (string, error) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(cfg.Domain), "."))
	selector := strings.TrimSpace(cfg.Selector)
	if !ValidDKIMDomain(domain) {
		return "", fmt.Errorf("invalid DKIM domain %q", cfg.Domain)
	}
	if !ValidDKIMSelector(selector) {
		return "", fmt.Errorf("invalid DKIM selector %q", cfg.Selector)
	}
	signer, alg := cfg.Signer, cfg.Algorithm
	if signer == nil {
		var err error
		if signer, alg, err = ParseDKIMPrivateKey(cfg.PrivateKeyPEM); err != nil {
			return "", err
		}
	}
	if alg == "" {
		switch signer.(type) {
		case *rsa.PrivateKey:
			alg = "rsa-sha256"
		case ed25519.PrivateKey:
			alg = "ed25519-sha256"
		default:
			return "", fmt.Errorf("unsupported DKIM signer %T", signer)
		}
	}
	hNames := make([]string, len(headers))
	for i, hf := range headers {
		hNames[i] = strings.ToLower(strings.TrimSpace(hf.name))
	}
	unsignedVal := fmt.Sprintf("v=1; a=%s; c=relaxed/relaxed; d=%s; s=%s; t=%d; bh=%s; h=%s; b=",
		alg, domain, selector, now.Unix(), base64.StdEncoding.EncodeToString(bodyHash), strings.Join(hNames, ":"))

	h := sha256.New()
	for _, hf := range headers {
		_, _ = h.Write([]byte(canonicalizeRelaxedHeader(hf.name, hf.value) + "\r\n"))
	}
	_, _ = h.Write([]byte(canonicalizeRelaxedHeader("DKIM-Signature", unsignedVal)))
	digest := h.Sum(nil)

	var sig []byte
	var err error
	switch k := signer.(type) {
	case *rsa.PrivateKey:
		sig, err = rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, digest)
	case ed25519.PrivateKey:
		sig = ed25519.Sign(k, digest)
	default:
		sig, err = signer.Sign(rand.Reader, digest, crypto.SHA256)
	}
	if err != nil {
		return "", fmt.Errorf("DKIM sign (%s): %w", alg, err)
	}
	sigB64 := base64.StdEncoding.EncodeToString(sig)
	var b strings.Builder
	b.Grow(len(unsignedVal) + len(sigB64) + 48)
	b.WriteString("DKIM-Signature: ")
	b.WriteString(unsignedVal)
	for len(sigB64) > 0 {
		b.WriteString("\r\n ")
		n := min(64, len(sigB64))
		b.WriteString(sigB64[:n])
		sigB64 = sigB64[n:]
	}
	b.WriteString("\r\n")
	return b.String(), nil
}

func sortedCustomHeaderFields(headers map[string]string) []headerField {
	if len(headers) == 0 {
		return nil
	}
	type entry struct{ lower, name, value string }
	entries := make([]entry, 0, len(headers))
	for k, v := range headers {
		if nk := strings.TrimSpace(k); nk != "" && isValidHeaderName(nk) {
			if lower := strings.ToLower(nk); !reservedHeaders[lower] {
				if val := strings.TrimSpace(SanitizeHeader(v)); val != "" {
					entries = append(entries, entry{lower, nk, val})
				}
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].lower < entries[j].lower })
	out := make([]headerField, len(entries))
	for i, e := range entries {
		out[i] = headerField{e.name, e.value}
	}
	return out
}
