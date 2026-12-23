package flow

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"html"
	"strings"
	"sync"

	domainflow "fishtool/internal/domain/flow"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/store"
	"fishtool/internal/util"
)

//go:embed runtime.js
var flowRuntimeJS string

var (
	minifiedRuntimeJS   string
	externalRuntimeRaw  []byte
	externalRuntimeGzip []byte
	externalRuntimeETag string
	externalRuntimeFile string
)

func init() {
	minifiedRuntimeJS = compactRuntimeJS(flowRuntimeJS)
	// Wrap the embedded IIFE expression as window.__pgRun so pages served by sitehost
	// load the immutable cached script once and only inline a ~200B config invocation.
	wrapped := "window.__pgRun=" + strings.TrimRight(minifiedRuntimeJS, "; \t\r\n") + ";"
	externalRuntimeRaw = []byte(wrapped)
	sum := sha256.Sum256(externalRuntimeRaw)
	hash := hex.EncodeToString(sum[:6])
	externalRuntimeFile = "_rt." + hash + ".js"
	externalRuntimeETag = `"` + hash + `"`
	var gzBuf bytes.Buffer
	if gw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression); err == nil {
		_, _ = gw.Write(externalRuntimeRaw)
		if gw.Close() == nil && gzBuf.Len() < len(externalRuntimeRaw) {
			externalRuntimeGzip = gzBuf.Bytes()
		}
	}
}

// compactRuntimeJS strips standalone line comments, leading/trailing indentation,
// and blank lines from runtime.js while preserving string/regex literals verbatim.
func compactRuntimeJS(src string) string {
	var sb strings.Builder
	sb.Grow(len(src))
	for line := range strings.SplitSeq(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		sb.WriteString(trimmed)
		sb.WriteByte('\n')
	}
	return strings.TrimSpace(sb.String())
}

// ExternalRuntimeAsset returns the content-addressed filename, raw bytes, pre-gzipped bytes,
// and strong ETag for the shared external flow runtime script.
func ExternalRuntimeAsset() (filename string, raw, gz []byte, etag string) {
	return externalRuntimeFile, externalRuntimeRaw, externalRuntimeGzip, externalRuntimeETag
}

const defaultDocumentCSS = `:root{color-scheme:light}*{box-sizing:border-box}body{margin:0;min-height:100vh;padding:32px 16px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;line-height:1.6;color:#0f172a;background:linear-gradient(180deg,#f8fafc 0%,#eef2f7 100%)}h1,h2,h3{margin:0 0 10px;line-height:1.3;letter-spacing:-.01em}p{margin:0 0 14px;color:#475569}form{display:flex;flex-direction:column;gap:12px;max-width:420px;margin:24px auto;padding:28px;background:#fff;border:1px solid #e2e8f0;border-radius:14px;box-shadow:0 12px 30px -12px rgba(15,23,42,.12)}label{font-size:13px;font-weight:600;color:#1e293b}input,select,textarea{width:100%;padding:10px 12px;border:1px solid #cbd5e1;border-radius:10px;font:inherit;font-size:14px;background:#fff;color:#0f172a;transition:border-color .15s,box-shadow .15s}input:focus-visible,select:focus-visible,textarea:focus-visible{outline:none;border-color:#2563eb;box-shadow:0 0 0 3px rgba(37,99,235,.14)}button{padding:11px 16px;border:0;border-radius:10px;background:#2563eb;color:#fff;font:inherit;font-weight:600;font-size:14px;cursor:pointer;transition:background-color .15s}button:hover{background:#1d4ed8}`

// indexASCIIFold returns the byte offset of lowerNeedle (which must be all
// lowercase ASCII) inside s without allocating a lowercased copy of s.
func indexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return 0
	}
	if n > len(s) {
		return -1
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func insertAfterOpenTag(content, lowerTag, snippet string) (string, bool) {
	if i := indexASCIIFold(content, lowerTag); i >= 0 {
		if j := strings.IndexByte(content[i:], '>'); j >= 0 {
			return content[:i+j+1] + snippet + content[i+j+1:], true
		}
	}
	return content, false
}

func EnsureDocumentShell(content, title string) string {
	escTitle := "<title>" + html.EscapeString(title) + "</title>"
	if indexASCIIFold(content, "<html") < 0 {
		return `<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` + escTitle + "<style>" + defaultDocumentCSS + "</style></head><body>" + content + "</body></html>"
	}
	if indexASCIIFold(content, "<title") < 0 {
		if out, ok := insertAfterOpenTag(content, "<head", escTitle); ok {
			return out
		}
		if out, ok := insertAfterOpenTag(content, "<html", "<head>"+escTitle+"</head>"); ok {
			return out
		}
	}
	return content
}

var (
	flowScriptCacheMu sync.RWMutex
	flowScriptCache   = make(map[scriptCacheKey]string, 64)
	behaviorOrder     = [...]string{
		domaintracking.BehaviorFocus, domaintracking.BehaviorBlur, domaintracking.BehaviorInput, domaintracking.BehaviorHeartbeat,
		domaintracking.BehaviorPageLeave, domaintracking.BehaviorLinkClick, domaintracking.BehaviorDownload, domaintracking.BehaviorButtonClick,
	}
)

type scriptCacheKey struct {
	pageID, pageType, configJSON, flowPrefix, eventPrefix, assetsPrefix, mountPrefix string
	behaviorMask                                                                     uint16
	autoTimerSeconds                                                                 int
	autoTimerSilent                                                                  bool
	redactPasswords                                                                  bool
	cookieSession                                                                    bool
	sessionActive                                                                    bool
	externalRuntime                                                                  bool
	tokenParam                                                                       string
}

func behaviorBitmask(behaviors domaintracking.Behaviors) uint16 {
	if behaviors == nil {
		return 0xff
	}
	var m uint16
	for i, k := range behaviorOrder {
		if behaviors[k] {
			m |= 1 << i
		}
	}
	return m
}

func cachedFlowJS(page store.ScenarioPage, opts scriptOptions) string {
	norm := normalizeRenderOptions(RenderOptions{FlowPrefix: opts.FlowPrefix, EventPrefix: opts.EventPrefix, AssetsPrefix: opts.AssetsPrefix, MountPrefix: opts.MountPrefix})
	key := scriptCacheKey{
		page.ID, page.PageType, page.ConfigJSON, norm.FlowPrefix, norm.EventPrefix, norm.AssetsPrefix, norm.MountPrefix,
		behaviorBitmask(opts.Behaviors), opts.AutoTimerSeconds, opts.AutoTimerSilent, opts.RedactPasswords,
		opts.CookieSession, !opts.Anonymous, opts.ExternalRuntime, opts.TokenParam,
	}
	flowScriptCacheMu.RLock()
	js, ok := flowScriptCache[key]
	flowScriptCacheMu.RUnlock()
	if ok {
		return js
	}
	pc := domainflow.ParsePageConfig(page.ConfigJSON)
	delaySec := pc.DelaySeconds
	if delaySec <= 0 && opts.AutoTimerSeconds > 0 {
		delaySec = opts.AutoTimerSeconds
	}
	js = buildFlowJSWithConfig(page, pc, delaySec, pc.Message, opts)
	flowScriptCacheMu.Lock()
	if len(flowScriptCache) >= flowScriptCacheCap {
		clear(flowScriptCache)
	}
	flowScriptCache[key] = js
	flowScriptCacheMu.Unlock()
	return js
}

const anonSubmitNotice = "请从邮件中的专属链接打开本页面后再提交。"

type RenderOptions struct {
	FlowPrefix, EventPrefix, AssetsPrefix, MountPrefix string
	Meta                                               SubmitMeta
	RedactPasswords                                    bool
	RedactPasswordsResolved                            bool
	CookieSession                                      bool
	ExternalRuntime                                    bool
	TokenParam                                         string
}

func trimPrefixOrDefault(s, def string) string {
	if v := strings.Trim(strings.TrimSpace(s), "/"); v != def {
		return v
	}
	return ""
}

func normalizeRenderOptions(opts RenderOptions) RenderOptions {
	if opts.FlowPrefix == "" && opts.EventPrefix == "" && opts.AssetsPrefix == "" && opts.MountPrefix == "" {
		return opts
	}
	mp := strings.Trim(strings.TrimSpace(opts.MountPrefix), "/")
	if mp != "" {
		mp = "/" + mp
	}
	return RenderOptions{
		FlowPrefix:              trimPrefixOrDefault(opts.FlowPrefix, "flow"),
		EventPrefix:             trimPrefixOrDefault(opts.EventPrefix, "event"),
		AssetsPrefix:            trimPrefixOrDefault(opts.AssetsPrefix, "assets"),
		MountPrefix:             mp,
		Meta:                    opts.Meta,
		RedactPasswords:         opts.RedactPasswords,
		RedactPasswordsResolved: opts.RedactPasswordsResolved,
		CookieSession:           opts.CookieSession,
		ExternalRuntime:         opts.ExternalRuntime,
		TokenParam:              opts.TokenParam,
	}
}

type scriptOptions struct {
	Behaviors                                          domaintracking.Behaviors
	Anonymous                                          bool
	FlowPrefix, EventPrefix, AssetsPrefix, MountPrefix string
	AutoTimerSeconds                                   int
	AutoTimerSilent                                    bool
	RedactPasswords                                    bool
	CookieSession                                      bool
	ExternalRuntime                                    bool
	TokenParam                                         string
}

func insertBeforeBodyEnd(doc, snippet string) string {
	return util.InsertBeforeHTMLBodyEnd(doc, snippet)
}

func jsJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return strings.ReplaceAll(string(b), "</", "<\\/")
}

type runtimeTrackConfig struct {
	Mode          string                        `json:"m,omitempty"`
	Rules         []domainflow.PageTrackingRule `json:"r,omitempty"`
	ExcludeFields []string                      `json:"ef,omitempty"`
	PreserveToken bool                          `json:"pt"`
}

func buildRuntimeTrackConfig(cfg domainflow.PageConfig) runtimeTrackConfig {
	out := runtimeTrackConfig{PreserveToken: true}
	if cfg.Tracking == nil {
		return out
	}
	out.Mode, out.Rules = string(cfg.Tracking.Mode), cfg.Tracking.Rules
	out.PreserveToken = cfg.Tracking.EffectivePreserveTokenOnExcluded()
	if len(cfg.Tracking.ExcludeFields) > 0 {
		out.ExcludeFields = make([]string, 0, len(cfg.Tracking.ExcludeFields))
		for _, f := range cfg.Tracking.ExcludeFields {
			out.ExcludeFields = append(out.ExcludeFields, strings.ToLower(strings.TrimSpace(f)))
		}
	}
	return out
}

type runtimeScriptConfig struct {
	PageID          string              `json:"pid"`
	FlowBase        string              `json:"fb"`
	EventBase       string              `json:"eb"`
	AssetsBase      string              `json:"ab"`
	MountPrefix     string              `json:"mp,omitempty"`
	TokenParam      string              `json:"tp"`
	CookieSession   bool                `json:"ck,omitempty"`
	SessionActive   bool                `json:"st,omitempty"`
	RedactPasswords bool                `json:"rpw,omitempty"`
	AnonNotice      string              `json:"an"`
	BehaviorMask    uint16              `json:"bm"`
	Track           *runtimeTrackConfig `json:"tc,omitempty"`
	DelaySeconds    int                 `json:"ds,omitempty"`
	DelayMessage    string              `json:"dm,omitempty"`
	DelayAutoUI     bool                `json:"du,omitempty"`
}

func buildFlowJS(page store.ScenarioPage, delaySeconds int, delayMessage string, opts scriptOptions) string {
	return buildFlowJSWithConfig(page, domainflow.ParsePageConfig(page.ConfigJSON), delaySeconds, delayMessage, opts)
}

func buildFlowJSWithConfig(page store.ScenarioPage, pc domainflow.PageConfig, delaySeconds int, delayMessage string, opts scriptOptions) string {
	behaviors := opts.Behaviors
	if behaviors == nil {
		behaviors = domaintracking.DefaultBehaviors()
	}
	norm := normalizeRenderOptions(RenderOptions{FlowPrefix: opts.FlowPrefix, EventPrefix: opts.EventPrefix, AssetsPrefix: opts.AssetsPrefix, MountPrefix: opts.MountPrefix})
	tokenParam := opts.TokenParam
	if tokenParam == "" {
		tokenParam = "t"
	}
	tc := buildRuntimeTrackConfig(pc)
	rc := runtimeScriptConfig{
		PageID:          page.ID,
		FlowBase:        "/" + defaultStr(norm.FlowPrefix, "flow") + "/",
		EventBase:       "/" + defaultStr(norm.EventPrefix, "event") + "/",
		AssetsBase:      "/" + defaultStr(norm.AssetsPrefix, "assets") + "/",
		MountPrefix:     norm.MountPrefix,
		TokenParam:      tokenParam,
		CookieSession:   opts.CookieSession,
		SessionActive:   !opts.Anonymous,
		RedactPasswords: opts.RedactPasswords || pc.RedactPasswords,
		AnonNotice:      anonSubmitNotice,
		BehaviorMask:    behaviorBitmask(behaviors),
		Track:           &tc,
	}
	if delaySeconds > 0 {
		rc.DelaySeconds = delaySeconds
		rc.DelayMessage = defaultStr(delayMessage, "请稍候...")
		rc.DelayAutoUI = page.PageType == "delay" && !opts.AutoTimerSilent
	}
	if opts.ExternalRuntime {
		rtURL := rc.AssetsBase + externalRuntimeFile
		return `<script src="` + html.EscapeString(rtURL) + `"></script><script>window.__pgRun&&window.__pgRun(` + jsJSON(rc) + `);</script>`
	}
	return "<script>" + minifiedRuntimeJS + "(" + jsJSON(rc) + ");</script>"
}
