// Package mcp implements the built-in Model Context Protocol server over Streamable HTTP and JSON-RPC 2.0.
package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"fishtool/internal/api/shared"
	"fishtool/internal/doctime"
	domainmcp "fishtool/internal/domain/mcp"
	"fishtool/internal/logutil"
	"fishtool/internal/ratelimit"
	"fishtool/internal/secret"
	"fishtool/internal/store"
	"fishtool/internal/version"
)

const (
	jsonrpcVersion        = "2.0"
	latestProtocolVersion = "2025-06-18"
	errParse              = -32700
	errMethodNotFound     = -32601
	errInvalidParams      = -32602
	errInternal           = -32603
	rateWindow            = time.Minute
	rateMax               = 120
	ipRateMax             = 300
	toolCallLimit         = 15 * time.Minute
	binaryCap             = 256 << 10
	textCap               = 2 << 20
	lastUsedEvery         = time.Minute
	lastTouchTTL          = 24 * time.Hour
	settingsCacheTTL      = 10 * time.Second
	tokenCacheTTL         = 10 * time.Second
	actorCacheTTL         = 30 * time.Second
	statsFlushInterval    = 5 * time.Second
	maxConcurrentCalls    = 16
	maxPendingStats       = 2048
)

var supportedProtocolVersions = []string{latestProtocolVersion, "2025-03-26", "2024-11-05"}

type (
	rpcRequest struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id,omitempty"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}
	rpcError struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data,omitempty"`
	}
	rpcResponse struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  any             `json:"result,omitempty"`
		Error   *rpcError       `json:"error,omitempty"`
	}
	textContent struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	callToolResult struct {
		Content           []textContent `json:"content"`
		StructuredContent any           `json:"structuredContent,omitempty"`
		IsError           bool          `json:"isError,omitempty"`
	}
	toolInfo struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		InputSchema map[string]any `json:"inputSchema"`
		Annotations map[string]any `json:"annotations,omitempty"`
	}
	DispatchFunc         func(r *http.Request) (status int, header http.Header, body []byte)
	ActorResolver        func(ctx context.Context) (store.User, error)
	RoutePatternFunc     func(r *http.Request) string
	CampaignStatusGetter func(ctx context.Context, campaignID string) (string, error)
	TokenStore           interface {
		SettingsStore
		GetMCPTokenByHash(ctx context.Context, tokenHash string) (domainmcp.Token, error)
		TouchMCPTokenLastUsed(ctx context.Context, id string, at doctime.Instant) error
		RecordMCPToolCall(ctx context.Context, rec domainmcp.ToolCallRecord) error
	}
	cachedToken struct {
		tok     domainmcp.Token
		expires time.Time
	}
	Server struct {
		store          TokenStore
		adminPath      string
		actorResolver  ActorResolver
		routePattern   RoutePatternFunc
		dispatch       DispatchFunc
		campaignStatus CampaignStatusGetter
		tools          []Tool
		byName         map[string]Tool
		limiter        *ratelimit.Map[*ratelimit.FixedWindow]
		ipLimiter      *ratelimit.Map[*ratelimit.FixedWindow]
		idem           *idemRegistry
		callSem        chan struct{}
		mu             sync.Mutex
		lastTouch      map[string]time.Time
		cacheMu        sync.RWMutex
		settingsCached Settings
		settingsExp    time.Time
		tokenCache     map[string]cachedToken
		actorCached    store.User
		actorExp       time.Time
		statsMu        sync.Mutex
		pendingStats   []domainmcp.ToolCallRecord
		pendingTouches map[string]doctime.Instant
		flushStop      chan struct{}
		flushDone      chan struct{}
		closeOnce      sync.Once
	}
)

type mcpSettingsContextKey struct{}

func withMCPSettings(ctx context.Context, s Settings) context.Context {
	return context.WithValue(ctx, mcpSettingsContextKey{}, s)
}

func mcpSettingsFromContext(ctx context.Context) (Settings, bool) {
	s, ok := ctx.Value(mcpSettingsContextKey{}).(Settings)
	return s, ok
}

func New(st TokenStore, adminPath string) *Server {
	tools := sharedCompiledTools()
	s := &Server{
		store: st, adminPath: adminPath, tools: tools, byName: make(map[string]Tool, len(tools)),
		limiter:        ratelimit.NewMap[*ratelimit.FixedWindow](1024),
		ipLimiter:      ratelimit.NewMap[*ratelimit.FixedWindow](2048),
		idem:           newIdemRegistry(),
		callSem:        make(chan struct{}, maxConcurrentCalls),
		lastTouch:      map[string]time.Time{},
		tokenCache:     map[string]cachedToken{},
		pendingTouches: map[string]doctime.Instant{},
		flushStop:      make(chan struct{}),
		flushDone:      make(chan struct{}),
	}
	for _, t := range tools {
		s.byName[t.Name] = t
	}
	go s.statsFlushLoop()
	return s
}

func (s *Server) SetActorResolver(f ActorResolver)              { s.actorResolver = f; s.InvalidateActorCache() }
func (s *Server) SetRoutePatternCheck(f RoutePatternFunc)       { s.routePattern = f }
func (s *Server) SetDispatch(f DispatchFunc)                    { s.dispatch = f }
func (s *Server) SetCampaignStatusGetter(f CampaignStatusGetter) { s.campaignStatus = f }
func (s *Server) Tools() []Tool                                 { return s.tools }

func (s *Server) InvalidateSettingsCache() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	s.settingsExp = time.Time{}
	s.cacheMu.Unlock()
}

func (s *Server) InvalidateTokenCache() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	clear(s.tokenCache)
	s.cacheMu.Unlock()
}

func (s *Server) InvalidateActorCache() {
	if s == nil {
		return
	}
	s.cacheMu.Lock()
	s.actorExp = time.Time{}
	s.cacheMu.Unlock()
}

func (s *Server) statsFlushLoop() {
	defer close(s.flushDone)
	ticker := time.NewTicker(statsFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			s.FlushStats(ctx)
			cancel()
		case <-s.flushStop:
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			s.FlushStats(ctx)
			cancel()
			return
		}
	}
}

func (s *Server) FlushStats(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.statsMu.Lock()
	records := s.pendingStats
	s.pendingStats = nil
	touches := s.pendingTouches
	if len(touches) > 0 {
		s.pendingTouches = make(map[string]doctime.Instant)
	}
	s.statsMu.Unlock()

	for id, at := range touches {
		if err := s.store.TouchMCPTokenLastUsed(ctx, id, at); err != nil {
			logutil.Warnf("mcp: touch last_used: %v", err)
		}
	}
	for _, rec := range records {
		if err := s.store.RecordMCPToolCall(ctx, rec); err != nil {
			logutil.Warnf("mcp: record tool call stats (%s): %v", rec.ToolName, err)
		}
	}
}

func (s *Server) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		close(s.flushStop)
		<-s.flushDone
	})
}

func (s *Server) loadSettingsCached(ctx context.Context) (Settings, error) {
	now := time.Now()
	s.cacheMu.RLock()
	if !s.settingsExp.IsZero() && now.Before(s.settingsExp) {
		out := s.settingsCached
		s.cacheMu.RUnlock()
		return out, nil
	}
	s.cacheMu.RUnlock()
	settings, err := LoadSettings(ctx, s.store)
	if err != nil {
		return Settings{}, err
	}
	s.cacheMu.Lock()
	s.settingsCached = settings
	s.settingsExp = time.Now().Add(settingsCacheTTL)
	s.cacheMu.Unlock()
	return settings, nil
}

func (s *Server) resolveActorCached(ctx context.Context) (store.User, error) {
	now := time.Now()
	s.cacheMu.RLock()
	if !s.actorExp.IsZero() && now.Before(s.actorExp) {
		out := s.actorCached
		s.cacheMu.RUnlock()
		return out, nil
	}
	s.cacheMu.RUnlock()
	actor, err := s.actorResolver(ctx)
	if err != nil {
		return store.User{}, err
	}
	s.cacheMu.Lock()
	s.actorCached = actor
	s.actorExp = time.Now().Add(actorCacheTTL)
	s.cacheMu.Unlock()
	return actor, nil
}

func (s *Server) enqueueToolCallStat(rec domainmcp.ToolCallRecord) {
	s.statsMu.Lock()
	if len(s.pendingStats) < maxPendingStats {
		s.pendingStats = append(s.pendingStats, rec)
	}
	s.statsMu.Unlock()
}

func (s *Server) enqueueTokenTouch(id string, at doctime.Instant) {
	s.statsMu.Lock()
	s.pendingTouches[id] = at
	s.statsMu.Unlock()
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	settings, err := s.loadSettingsCached(r.Context())
	if err != nil {
		logutil.Errorf("mcp: load settings: %v", err)
		http.Error(w, "mcp settings unavailable", http.StatusInternalServerError)
		return
	}
	if !settings.Enabled {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "MCP endpoint accepts POST only", http.StatusMethodNotAllowed)
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		reqTLS := shared.RequestIsTLS(r)
		u, err := url.Parse(origin)
		sc := ""
		if u != nil {
			sc = strings.ToLower(u.Scheme)
		}
		if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") ||
			(sc != "http" && sc != "https") || (reqTLS && sc != "https") || !strings.EqualFold(u.Host, r.Host) {
			http.Error(w, "forbidden cross-origin MCP request", http.StatusForbidden)
			return
		}
	}
	if s.ipRateLimited(shared.ClientIPKey(r)) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(rpcErr(nil, errInternal, "rate limit exceeded"))
		return
	}
	const prefix = "Bearer "
	var token string
	if h := r.Header.Get("Authorization"); len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		token = strings.TrimSpace(h[len(prefix):])
	}
	if token == "" {
		rejectBearer(w, "missing bearer token")
		return
	}
	tok, ok := s.authenticate(r.Context(), token)
	if !ok {
		rejectBearer(w, "invalid or revoked token")
		return
	}
	if s.rateLimited(tok.ID) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(rpcErr(nil, errInternal, "rate limit exceeded: max 120 requests per minute per token"))
		return
	}
	effective := settings.NarrowGroups(r.URL.Query().Get("groups"))
	s.serveMessage(w, r, effective, tok)
}

func (s *Server) authenticate(ctx context.Context, raw string) (domainmcp.Token, bool) {
	hash := secret.SHA256Hex(raw)
	now := time.Now()
	var tok domainmcp.Token
	hit := false
	s.cacheMu.RLock()
	if ent, ok := s.tokenCache[hash]; ok && now.Before(ent.expires) {
		tok, hit = ent.tok, true
	}
	s.cacheMu.RUnlock()
	if !hit {
		loaded, err := s.store.GetMCPTokenByHash(ctx, hash)
		if err != nil || !loaded.Active() {
			return domainmcp.Token{}, false
		}
		tok = loaded
		s.cacheMu.Lock()
		if len(s.tokenCache) > 512 {
			maps.DeleteFunc(s.tokenCache, func(_ string, v cachedToken) bool { return !now.Before(v.expires) })
		}
		s.tokenCache[hash] = cachedToken{tok: tok, expires: now.Add(tokenCacheTTL)}
		s.cacheMu.Unlock()
	}
	s.mu.Lock()
	if len(s.lastTouch) > 1024 {
		maps.DeleteFunc(s.lastTouch, func(_ string, ts time.Time) bool { return now.Sub(ts) >= lastTouchTTL })
	}
	last, seen := s.lastTouch[tok.ID]
	shouldTouch := !seen || now.Sub(last) >= lastUsedEvery
	if shouldTouch {
		s.lastTouch[tok.ID] = now
	}
	s.mu.Unlock()
	if shouldTouch {
		s.enqueueTokenTouch(tok.ID, doctime.Now())
	}
	return tok, true
}

func (s *Server) checkRateLimit(lim *ratelimit.Map[*ratelimit.FixedWindow], key string, maxPerWin int) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := lim.Get(key)
	if !ok {
		w = &ratelimit.FixedWindow{}
		exceeded := w.Bump(now, rateWindow) > maxPerWin
		lim.Put(key, w)
		lim.Evict(
			func(v *ratelimit.FixedWindow) bool { return v.WindowExpired(now, rateWindow) },
			func(v *ratelimit.FixedWindow) bool { return !v.WindowExpired(now, rateWindow) && v.Count >= maxPerWin },
		)
		return exceeded
	}
	return w.Bump(now, rateWindow) > maxPerWin
}

func (s *Server) ipRateLimited(ipKey string) bool {
	if ipKey == "" {
		return false
	}
	return s.checkRateLimit(s.ipLimiter, ipKey, ipRateMax)
}

func (s *Server) rateLimited(tokenID string) bool {
	return s.checkRateLimit(s.limiter, tokenID, rateMax)
}

func rejectBearer(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="fishtool-mcp"`)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
}

func (s *Server) serveMessage(w http.ResponseWriter, r *http.Request, settings Settings, tok domainmcp.Token) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeRPC(w, rpcErr(nil, errParse, "read body failed"))
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil || req.JSONRPC != jsonrpcVersion {
		writeRPC(w, rpcErr(nil, errParse, "parse error: expected a single JSON-RPC 2.0 request object"))
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var resp rpcResponse
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		ver := latestProtocolVersion
		if slices.Contains(supportedProtocolVersions, params.ProtocolVersion) {
			ver = params.ProtocolVersion
		}
		resp = rpcResponse{ID: req.ID, Result: map[string]any{
			"protocolVersion": ver,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"subscribe": false, "listChanged": false},
				"prompts":   map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{"name": "fishtool", "version": version.Version},
			"instructions": "PHISHGUARD security-awareness training platform MCP server.\n" +
				"- High-leverage composite tools: start with drill_overview (1 call for readiness, ops, MCP settings, and asset inventory), use audience_prepare_roster (1 call to import people + org paths + published roster), campaign_summary (config + precheck + funnel + jobs), and campaign_debrief (1-call JSON report + auto-masked form submissions).\n" +
				"- In compact mode (?mode=compact, recommended), use mcp_search_tools (supports EN/ZH keywords) and mcp_invoke_tool to discover and call any enabled tool.\n" +
				"- Read built-in guides via resources/read: phishguard://guides/drill-sop, phishguard://guides/template-variables, phishguard://guides/scenario-schema.\n" +
				"- Fast paths: prefer kits_instantiate, scenarios_create_from_blueprint, or scenarios_ai_generate over manual multi-page creation.\n" +
				"- Always validate with scenarios_validate / scenarios_sandbox_render, sites_simulate, and campaigns_precheck before launch.\n" +
				"- Pagination is 1-based with page_size<=100. Destructive tools require confirm=true. Mutating tools accept command_id for idempotent retries.\n" +
				"- Structured body tools accept arguments inside `body` or directly at top level. Errors are RFC 9457 JSON — inspect `key` and `fields`.",
		}}
	case "ping":
		resp = rpcResponse{ID: req.ID, Result: map[string]any{}}
	case "resources/list":
		resp = rpcResponse{ID: req.ID, Result: map[string]any{"resources": listResources()}}
	case "resources/read":
		var params struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.URI) == "" {
			resp = rpcErr(req.ID, errInvalidParams, "params.uri is required")
		} else if content, ok := readResource(strings.TrimSpace(params.URI)); !ok {
			resp = rpcErr(req.ID, errInvalidParams, "unknown resource URI: "+params.URI)
		} else {
			resp = rpcResponse{ID: req.ID, Result: map[string]any{"contents": []resourceContent{content}}}
		}
	case "prompts/list":
		resp = rpcResponse{ID: req.ID, Result: map[string]any{"prompts": listPrompts()}}
	case "prompts/get":
		var params struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || strings.TrimSpace(params.Name) == "" {
			resp = rpcErr(req.ID, errInvalidParams, "params.name is required")
		} else if desc, msgs, ok := getPrompt(strings.TrimSpace(params.Name), params.Arguments); !ok {
			resp = rpcErr(req.ID, errInvalidParams, "unknown prompt: "+params.Name)
		} else {
			resp = rpcResponse{ID: req.ID, Result: map[string]any{"description": desc, "messages": msgs}}
		}
	case "tools/list":
		if isCompactMode(r) {
			resp = rpcResponse{ID: req.ID, Result: map[string]any{"tools": s.compactToolsList(settings, tok)}}
			break
		}
		tools := make([]toolInfo, 0, len(s.tools))
		for _, t := range s.tools {
			if !settings.GroupAllowed(t.Group) || (tok.ReadOnly && t.mutates()) {
				continue
			}
			tools = append(tools, toolInfo{Name: t.Name, Description: t.Description, InputSchema: t.inputSchema(), Annotations: t.cachedAnn})
		}
		resp = rpcResponse{ID: req.ID, Result: map[string]any{"tools": tools}}
	case "tools/call":
		if rc := http.NewResponseController(w); rc != nil {
			_ = rc.SetWriteDeadline(time.Now().Add(toolCallLimit + time.Minute))
		}
		select {
		case s.callSem <- struct{}{}:
			defer func() { <-s.callSem }()
			resp = s.handleToolsCall(r, req, settings, tok)
		case <-r.Context().Done():
			resp = rpcErr(req.ID, errInternal, "server busy: too many concurrent MCP tool calls")
		}
	default:
		resp = rpcErr(req.ID, errMethodNotFound, "method not found: "+req.Method)
	}
	writeRPC(w, resp)
}

func rpcErr(id json.RawMessage, code int, msg string) rpcResponse {
	return rpcResponse{JSONRPC: jsonrpcVersion, ID: id, Error: &rpcError{Code: code, Message: msg}}
}
func callText(text string, isErr bool, structured any) callToolResult {
	return callToolResult{Content: []textContent{{Type: "text", Text: text}}, StructuredContent: structured, IsError: isErr}
}

func writeRPC(w http.ResponseWriter, resp rpcResponse) {
	resp.JSONRPC = jsonrpcVersion
	w.Header().Set("Content-Type", "application/json")
	if resp.ID == nil {
		resp.ID = json.RawMessage("null")
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func (t Tool) inputSchema() map[string]any {
	if t.cachedSchema != nil {
		return t.cachedSchema
	}
	return t.buildInputSchema()
}

func (t Tool) buildInputSchema() map[string]any {
	props := map[string]any{}
	var required []string
	add := func(pr Param) {
		sch := pr.Schema
		if sch == nil {
			sch = map[string]any{"type": pr.Type}
			if len(pr.Enum) > 0 {
				sch["enum"] = pr.Enum
			}
		}
		if pr.Description != "" {
			cp := maps.Clone(sch)
			cp["description"] = pr.Description
			sch = cp
		}
		props[pr.Name] = sch
		if pr.Required {
			required = append(required, pr.Name)
		}
	}
	for _, pr := range t.Params {
		add(pr)
	}
	if t.RequiresConfirm {
		add(req("confirm", "boolean", "Destructive action: must be exactly true to proceed."))
	}
	if t.mutates() {
		add(ps("command_id", "Idempotency key for unattended retries: the same id with the same arguments replays the original result "+
			"instead of running twice; reusing it with different arguments is refused. Use one fresh id per logical action."))
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func (s *Server) handleToolsCall(r *http.Request, req rpcRequest, settings Settings, tok domainmcp.Token) rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		return rpcErr(req.ID, errInvalidParams, "params must name a tool")
	}
	switch params.Name {
	case metaSearchToolName:
		return s.handleMetaSearchTools(req.ID, params.Arguments, settings, tok)
	case metaInvokeToolName:
		return s.handleMetaInvokeTool(r, req.ID, params.Arguments, settings, tok)
	}
	return s.callNamedTool(r, req.ID, params.Name, params.Arguments, settings, tok)
}

func (s *Server) callNamedTool(r *http.Request, reqID json.RawMessage, toolName string, rawArgs json.RawMessage, settings Settings, tok domainmcp.Token) (resp rpcResponse) {
	tool, ok := s.byName[toolName]
	if !ok || !settings.GroupAllowed(tool.Group) {
		return rpcErr(reqID, errInvalidParams, "unknown tool (or its group is not exposed): "+toolName)
	}
	startedAt, skipStats := time.Now(), false
	defer func() {
		if skipStats || s.store == nil {
			return
		}
		ctr, _ := resp.Result.(callToolResult)
		s.enqueueToolCallStat(domainmcp.ToolCallRecord{
			ToolName: tool.Name, ToolGroup: tool.Group, TokenID: tok.ID,
			Success: resp.Error == nil && !ctr.IsError, DurationMs: time.Since(startedAt).Milliseconds(), CalledAt: doctime.Now(),
		})
	}()

	toolErr := func(text string) rpcResponse {
		return rpcResponse{JSONRPC: jsonrpcVersion, ID: reqID, Result: callText(text, true, nil)}
	}
	if tok.ReadOnly && tool.mutates() {
		return toolErr("Refused: this is a read-only token and " + tool.Name +
			" changes state. Create a write token for mutating tools; read-only tokens are for exploration and monitoring.")
	}
	args, errResp := parseArgs(tool, rawArgs)
	if errResp != nil {
		errResp.ID = reqID
		return *errResp
	}
	tokenLabel := tok.Name
	if len(tok.ID) >= 8 {
		tokenLabel += "#" + tok.ID[:8]
	}
	if !settings.AllowSending && s.requiresSendingForCall(r.Context(), r, tool.Name, args, tokenLabel, settings, tok.ReadOnly) {
		return toolErr("Refused: sending from MCP is disabled by the operator. " +
			"Ask them to enable \"Allow MCP to send\" in System Settings → MCP. " +
			"While it is off you can prepare drafts (including draft schedules) and run validate_only probes, but not start, test-send, resend, retry, or re-arm active schedules.")
	}
	var idemKey, idemFp string
	if cmdID := strings.TrimSpace(args.String("command_id")); cmdID != "" && tool.mutates() {
		idemKey, idemFp = tok.ID+"\x00"+cmdID, idemFingerprint(tool.Name, args)
		switch cached, status := s.idem.begin(idemKey, idemFp); status {
		case idemReplay:
			skipStats = true
			return rpcResponse{JSONRPC: jsonrpcVersion, ID: reqID, Result: cached}
		case idemConflict:
			return toolErr("Refused: command_id " + cmdID + " was already used with different arguments. " +
				"An idempotency key must describe one logical call; use a fresh id for a different request.")
		case idemInFlight:
			return toolErr("A call with command_id " + cmdID + " is still running; retry after it completes.")
		}
	}
	idemSettled := false
	if idemKey != "" {
		defer func() {
			if !idemSettled {
				s.idem.abort(idemKey)
			}
		}()
	}
	abort := func(text string) rpcResponse {
		if idemKey != "" {
			idemSettled = true
			s.idem.abort(idemKey)
		}
		return toolErr(text)
	}
	if tool.RequiresConfirm && !args.Bool("confirm") {
		return abort("Refused: destructive tool called without confirm=true. Re-read the target and set confirm=true to proceed.")
	}
	ctx, cancel := context.WithTimeout(r.Context(), toolCallLimit)
	defer cancel()
	ctx = withMCPSettings(ctx, settings)
	ctx = shared.WithMCPPolicy(ctx, shared.MCPPolicy{
		AllowSending: settings.AllowSending,
	})
	var result callToolResult
	if tool.Run != nil {
		result = s.executeComposite(ctx, r, tool, args, tokenLabel)
	} else {
		internal, err := tool.Build(args)
		if err != nil {
			return abort("bad arguments: " + err.Error())
		}
		result = s.execute(ctx, r, internal, tokenLabel)
	}
	if idemKey != "" {
		idemSettled = true
		s.idem.finish(idemKey, idemFp, result)
	}
	return rpcResponse{JSONRPC: jsonrpcVersion, ID: reqID, Result: result}
}

// canonicalFoldKey maps every rune to the smallest rune in its Unicode simple
// case-folding equivalence class (matching strings.EqualFold / encoding/json).
func canonicalFoldKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		minR := r
		for cur := unicode.SimpleFold(r); cur != r; cur = unicode.SimpleFold(cur) {
			if cur < minR {
				minR = cur
			}
		}
		b.WriteRune(minR)
	}
	return b.String()
}

func bodyFieldFold(body map[string]any, name string) (any, bool) {
	if body == nil {
		return nil, false
	}
	keys := make([]string, 0, len(body))
	for k := range body {
		if strings.EqualFold(k, name) {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil, false
	}
	slices.Sort(keys)
	return body[keys[len(keys)-1]], true
}

func detectDuplicateFoldedKey(v any) (string, bool) {
	switch cur := v.(type) {
	case map[string]any:
		seen := make(map[string]string, len(cur))
		for k, child := range cur {
			folded := canonicalFoldKey(k)
			if prev, dup := seen[folded]; dup && prev != k {
				return k, true
			}
			seen[folded] = k
			if bad, found := detectDuplicateFoldedKey(child); found {
				return bad, true
			}
		}
	case []any:
		for _, item := range cur {
			if bad, found := detectDuplicateFoldedKey(item); found {
				return bad, true
			}
		}
	}
	return "", false
}

func (s *Server) requiresSendingForCall(ctx context.Context, outer *http.Request, tool string, args Args, tokenLabel string, settings Settings, readOnly bool) bool {
	if !requiresSendingEnabled(tool, args) {
		return false
	}
	if tool != "campaigns_update" && tool != "campaigns_targets_add" {
		return true
	}
	body, _ := args.Raw("body").(map[string]any)
	if tool == "campaigns_update" && body != nil {
		if rawSt, ok := bodyFieldFold(body, "status"); ok {
			st, _ := rawSt.(string)
			st = strings.TrimSpace(st)
			if strings.EqualFold(st, "scheduled") || strings.EqualFold(st, "running") {
				return true
			}
		}
	}
	cid := strings.TrimSpace(args.String("campaign_id"))
	if cid == "" || validatePathParam("campaign_id", cid) != nil {
		return true
	}
	if s.campaignStatus != nil {
		st, err := s.campaignStatus(ctx, cid)
		if err != nil {
			return true
		}
		return !strings.EqualFold(strings.TrimSpace(st), "draft")
	}
	if s.dispatch == nil || s.actorResolver == nil {
		return true
	}
	probeCtx := shared.WithMCPPolicy(ctx, shared.MCPPolicy{
		AllowSending: settings.AllowSending,
	})
	status, _, raw := s.dispatchInternal(probeCtx, outer, Request{
		Method: http.MethodGet, Path: "/api/campaigns/" + url.PathEscape(cid),
		ExpectedRoute: "GET /api/campaigns/{campaign_id}",
	}, tokenLabel)
	if status != http.StatusOK {
		return true
	}
	var c struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &c) != nil {
		return true
	}
	return !strings.EqualFold(strings.TrimSpace(c.Status), "draft")
}

func requiresSendingEnabled(tool string, args Args) bool {
	body, _ := args.Raw("body").(map[string]any)
	isActive := func() bool {
		rawSt, _ := bodyFieldFold(body, "status")
		st, _ := rawSt.(string)
		st = strings.TrimSpace(st)
		return strings.EqualFold(st, "scheduled") || strings.EqualFold(st, "running")
	}
	switch tool {
	case "campaigns_start", "campaigns_test_send", "campaigns_resend", "campaigns_retry_failed", "campaigns_targets_add":
		return true
	case "smtp_accounts_test", "smtp_pools_test":
		rawV, _ := bodyFieldFold(body, "validate_only")
		v, _ := rawV.(bool)
		return !v
	case "campaigns_create":
		return body != nil && isActive()
	case "campaigns_update":
		if body == nil {
			return false
		}
		rawAt, _ := bodyFieldFold(body, "scheduled_at")
		at, _ := rawAt.(string)
		if isActive() || strings.TrimSpace(at) != "" {
			return true
		}
		if _, hasBS := bodyFieldFold(body, "send_batch_size"); hasBS {
			return true
		}
		if _, hasInt := bodyFieldFold(body, "send_interval_seconds"); hasInt {
			return true
		}
		rawSched, _ := bodyFieldFold(body, "batch_schedule")
		switch x := rawSched.(type) {
		case string:
			t := strings.TrimSpace(x)
			return t != "" && t != "[]"
		case []any:
			return len(x) > 0
		case map[string]any:
			return len(x) > 0
		}
	}
	return false
}

func parseArgs(tool Tool, raw json.RawMessage) (Args, *rpcResponse) {
	bad := func(m string) (Args, *rpcResponse) { r := rpcErr(nil, errInvalidParams, m); return nil, &r }
	args := Args{}
	if len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if err := json.Unmarshal(raw, &args); err != nil {
			return bad("arguments is not a JSON object")
		}
		if dupKey, hasDup := detectDuplicateFoldedKey(map[string]any(args)); hasDup {
			return bad(fmt.Sprintf("duplicate case-insensitive argument key %q", dupKey))
		}
	}
	declared := make(map[string]bool, len(tool.Params))
	for _, pr := range tool.Params {
		declared[pr.Name] = true
	}
	if bp, hasBody := tool.bodyParam(); hasBody && !args.Has("body") {
		// If caller passed structured body fields flat at top level, pack recognized fields into body.
		if bodyProps, ok := bp.Schema["properties"].(map[string]any); ok && len(bodyProps) > 0 {
			packed := map[string]any{}
			for k, v := range args {
				if declared[k] || (k == "confirm" && tool.RequiresConfirm) || (k == "command_id" && tool.mutates()) {
					continue
				}
				if _, inBody := bodyProps[k]; inBody {
					packed[k] = v
				}
			}
			if len(packed) > 0 {
				for k := range packed {
					delete(args, k)
				}
				args["body"] = packed
			}
		}
	}
	for _, pr := range tool.Params {
		if pr.Required && !args.Has(pr.Name) {
			return bad("missing required argument: " + pr.Name + formatAllowedArgsHint(tool))
		}
	}
	for k := range args {
		if !declared[k] && !(k == "confirm" && tool.RequiresConfirm) && !(k == "command_id" && tool.mutates()) {
			return bad("unknown argument: " + k + formatAllowedArgsHint(tool))
		}
	}
	return args, nil
}

func formatAllowedArgsHint(tool Tool) string {
	top := make([]string, 0, len(tool.Params)+2)
	topSet := make(map[string]bool, len(tool.Params)+2)
	for _, pr := range tool.Params {
		top = append(top, pr.Name)
		topSet[pr.Name] = true
	}
	if tool.RequiresConfirm && !topSet["confirm"] {
		top = append(top, "confirm")
		topSet["confirm"] = true
	}
	if tool.mutates() && !topSet["command_id"] {
		top = append(top, "command_id")
		topSet["command_id"] = true
	}
	slices.Sort(top)
	var parts []string
	if len(top) > 0 {
		parts = append(parts, "allowed: "+strings.Join(top, ", "))
	}
	if bp, ok := tool.bodyParam(); ok {
		if props, ok := bp.Schema["properties"].(map[string]any); ok && len(props) > 0 {
			bodyKeys := make([]string, 0, len(props))
			for k := range props {
				if !topSet[k] {
					bodyKeys = append(bodyKeys, k)
				}
			}
			slices.Sort(bodyKeys)
			if len(bodyKeys) > 16 {
				extra := len(bodyKeys) - 16
				bodyKeys = append(bodyKeys[:16], fmt.Sprintf("... (+%d more)", extra))
			}
			if len(bodyKeys) > 0 {
				parts = append(parts, "or flat body fields: "+strings.Join(bodyKeys, ", "))
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, "; ") + ")"
}

func (s *Server) dispatchInternal(ctx context.Context, outer *http.Request, internal Request, tokenLabel string) (int, http.Header, []byte) {
	if tokenLabel != "" {
		ctx = shared.WithMCPProvenance(ctx, tokenLabel)
	}
	if s.actorResolver == nil {
		return http.StatusInternalServerError, http.Header{"Content-Type": []string{"text/plain"}}, []byte("cannot resolve admin principal: resolver not configured")
	}
	actor, err := s.resolveActorCached(ctx)
	if err != nil {
		return http.StatusInternalServerError, http.Header{"Content-Type": []string{"text/plain"}}, []byte("cannot resolve admin principal: " + err.Error())
	}
	ctx = shared.WithInternalActor(ctx, actor)
	var bodyReader io.Reader
	if internal.Body != nil {
		b, err := json.Marshal(internal.Body)
		if err != nil {
			b = []byte("{}")
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, internal.Method, "http://mcp.internal"+s.adminPath+internal.Path, bodyReader)
	if err != nil {
		return http.StatusInternalServerError, http.Header{"Content-Type": []string{"text/plain"}}, []byte("build internal request: " + err.Error())
	}
	if internal.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if outer != nil {
		for _, hdr := range []string{"Accept-Language", "X-Request-ID"} {
			if v := outer.Header.Get(hdr); v != "" {
				req.Header.Set(hdr, v)
			}
		}
	}
	req.URL.RawQuery = internal.Query.Encode()
	// Assert internal dispatch resolves to the tool's declared route pattern (blocks sibling static-route hijacking).
	if s.routePattern != nil && internal.ExpectedRoute != "" {
		matched := s.routePattern(req)
		gotNorm := strings.TrimPrefix(normalizeRoutePattern(matched), s.adminPath)
		wantNorm := normalizeRoutePattern(internal.ExpectedRoute)
		if gotNorm != wantNorm {
			return http.StatusBadRequest, http.Header{"Content-Type": []string{"text/plain"}}, []byte("refused: path parameter resolved to unexpected route pattern")
		}
	}
	return s.dispatch(req)
}

func (s *Server) executeComposite(ctx context.Context, outer *http.Request, tool Tool, args Args, tokenLabel string) callToolResult {
	if s.dispatch == nil || s.actorResolver == nil {
		return callText("mcp server wiring incomplete (dispatch/actor not set)", true, nil)
	}
	caller := func(callCtx context.Context, req Request) (int, http.Header, []byte) {
		return s.dispatchInternal(callCtx, outer, req, tokenLabel)
	}
	return tool.Run(ctx, caller, args)
}

func (s *Server) execute(ctx context.Context, outer *http.Request, internal Request, tokenLabel string) callToolResult {
	if s.dispatch == nil || s.actorResolver == nil {
		return callText("mcp server wiring incomplete (dispatch/actor not set)", true, nil)
	}
	return mapResponse(s.dispatchInternal(ctx, outer, internal, tokenLabel))
}

func mapResponse(status int, header http.Header, body []byte) callToolResult {
	ctype := header.Get("Content-Type")
	if status < 200 || status >= 300 {
		if text := strings.TrimSpace(string(body)); text != "" {
			return callText(text, true, nil)
		}
		return callText(http.StatusText(status), true, nil)
	}
	if len(body) == 0 {
		return callText("{}", false, nil)
	}
	isJSON := strings.HasPrefix(ctype, "application/json")
	isText := strings.HasPrefix(ctype, "text/") || strings.Contains(ctype, "csv") || strings.Contains(ctype, "xml") || strings.Contains(ctype, "svg")
	if isJSON || isText {
		if len(body) > textCap {
			if isJSON {
				return callText("JSON response exceeds the 2 MiB in-context cap; narrow your filters or page_size instead", true, nil)
			}
			return callText("text response exceeds the 2 MiB in-context cap; narrow your filters or download the export from the web console instead", true, nil)
		}
		var structured any
		if isJSON && json.Unmarshal(body, &structured) == nil {
			if _, ok := structured.(map[string]any); ok {
				return callText(string(body), false, structured)
			}
		}
		return callText(string(body), false, nil)
	}
	if len(body) > binaryCap {
		return callText("binary response exceeds the 256 KiB in-context cap; download it from the web console instead", true, nil)
	}
	return callText("base64 ("+ctype+"): "+base64.StdEncoding.EncodeToString(body), false, nil)
}
