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

	"phishguard/internal/api/shared"
	"phishguard/internal/doctime"
	domainmcp "phishguard/internal/domain/mcp"
	"phishguard/internal/logutil"
	"phishguard/internal/ratelimit"
	"phishguard/internal/secret"
	"phishguard/internal/store"
	"phishguard/internal/version"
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
	maxConcurrentCalls    = 16
	maxSlowConcurrent     = 6
	callSemAcquireTimeout = 10 * time.Second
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
		slowCallSem    chan struct{}
		mu             sync.Mutex
	}
)

type mcpSettingsContextKey struct{}
type mcpTokenIDContextKey struct{}

func withMCPSettings(ctx context.Context, s Settings) context.Context {
	return context.WithValue(ctx, mcpSettingsContextKey{}, s)
}

func mcpSettingsFromContext(ctx context.Context) (Settings, bool) {
	s, ok := ctx.Value(mcpSettingsContextKey{}).(Settings)
	return s, ok
}

func withMCPTokenID(ctx context.Context, tokenID string) context.Context {
	return context.WithValue(ctx, mcpTokenIDContextKey{}, tokenID)
}

func mcpTokenIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(mcpTokenIDContextKey{}).(string)
	return id
}

func New(st TokenStore, adminPath string) *Server {
	tools := sharedCompiledTools()
	s := &Server{
		store: st, adminPath: adminPath, tools: tools, byName: make(map[string]Tool, len(tools)),
		limiter:     ratelimit.NewMap[*ratelimit.FixedWindow](1024),
		ipLimiter:   ratelimit.NewMap[*ratelimit.FixedWindow](2048),
		idem:        newIdemRegistry(),
		callSem:     make(chan struct{}, maxConcurrentCalls),
		slowCallSem: make(chan struct{}, maxSlowConcurrent),
	}
	for _, t := range tools {
		s.byName[t.Name] = t
	}
	return s
}

func (s *Server) SetActorResolver(f ActorResolver)               { s.actorResolver = f }
func (s *Server) SetRoutePatternCheck(f RoutePatternFunc)        { s.routePattern = f }
func (s *Server) SetDispatch(f DispatchFunc)                     { s.dispatch = f }
func (s *Server) SetCampaignStatusGetter(f CampaignStatusGetter) { s.campaignStatus = f }
func (s *Server) Tools() []Tool                                  { return s.tools }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	settings, err := LoadSettings(r.Context(), s.store)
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
	tok, err := s.store.GetMCPTokenByHash(ctx, secret.SHA256Hex(raw))
	if err != nil || !tok.Active() {
		return domainmcp.Token{}, false
	}
	if err := s.store.TouchMCPTokenLastUsed(ctx, tok.ID, doctime.Now()); err != nil {
		logutil.Warnf("mcp: touch last_used: %v", err)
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
	w.Header().Set("WWW-Authenticate", `Bearer realm="phishguard-mcp"`)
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
			"serverInfo": map[string]any{"name": "phishguard", "version": version.Version},
			"instructions": "PHISHGUARD security-awareness training platform MCP server.\n" +
				"- High-leverage composite tools: start with drill_overview (1 call for readiness, ops, MCP settings, and asset inventory), use audience_prepare_roster (1 call to import people + org paths + drill roster), campaign_summary (config + precheck + funnel + jobs), and campaign_debrief (1-call JSON report + auto-masked form submissions).\n" +
				"- In compact mode (?mode=compact, recommended), use mcp_search_tools (supports EN/ZH keywords) and mcp_invoke_tool to discover and call any enabled tool.\n" +
				"- Read built-in guides via resources/read: phishguard://guides/drill-sop, phishguard://guides/template-variables, phishguard://guides/scenario-schema.\n" +
				"- Fast paths: prefer kits_instantiate, scenarios_create_from_blueprint, or scenarios_import over manual page-by-page creation.\n" +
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
		resp = rpcResponse{ID: req.ID, Result: map[string]any{"tools": s.buildFullToolsList(settings, tok.ReadOnly)}}
	case "tools/call":
		if rc := http.NewResponseController(w); rc != nil {
			_ = rc.SetWriteDeadline(time.Now().Add(toolCallLimit + time.Minute))
		}
		var peek struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(req.Params, &peek)
		if peek.Name == metaSearchToolName {
			resp = s.handleToolsCall(r, req, settings, tok)
			break
		}
		release, ok, _ := acquireSem(r.Context(), s.callSem, callSemAcquireTimeout)
		if !ok {
			resp = rpcErr(req.ID, errInternal, "server busy: too many concurrent MCP tool calls")
			break
		}
		defer release()
		resp = s.handleToolsCall(r, req, settings, tok)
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

func (s *Server) buildFullToolsList(settings Settings, readOnly bool) []toolInfo {
	tools := make([]toolInfo, 0, len(s.tools))
	for _, t := range s.tools {
		if !settings.GroupAllowed(t.Group) || (readOnly && t.mutates()) {
			continue
		}
		tools = append(tools, toolInfo{Name: t.Name, Description: t.Description, InputSchema: t.inputSchema(), Annotations: t.cachedAnn})
	}
	return tools
}

func acquireSem(ctx context.Context, sem chan struct{}, timeout time.Duration) (release func(), ok, cancelled bool) {
	timer := time.NewTimer(timeout)
	select {
	case sem <- struct{}{}:
		timer.Stop()
		return func() { <-sem }, true, false
	case <-timer.C:
		return nil, false, false
	case <-ctx.Done():
		timer.Stop()
		return nil, false, true
	}
}

func isSlowMCPTool(name string) bool {
	return name == "builder_build"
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
		statCtx, statCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		if err := s.store.RecordMCPToolCall(statCtx, domainmcp.ToolCallRecord{
			ToolName: tool.Name, ToolGroup: tool.Group, TokenID: tok.ID,
			Success: resp.Error == nil && !ctr.IsError, DurationMs: time.Since(startedAt).Milliseconds(), CalledAt: doctime.Now(),
		}); err != nil {
			logutil.Warnf("mcp: record tool call stats (%s): %v", tool.Name, err)
		}
		statCancel()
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
	if !settings.AllowSending && s.requiresSendingForCall(r.Context(), tool.Name, args) {
		return toolErr("Refused: sending from MCP is disabled by the operator. " +
			"Ask them to enable \"Allow MCP to send\" in System Settings → AI & MCP. " +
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
		case idemOverflowed:
			return toolErr("command_id " + cmdID + " already completed successfully, but its response exceeded the replay cache limit; inspect server state instead of retrying to avoid duplicate mutation.")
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
	if isSlowMCPTool(tool.Name) && s.slowCallSem != nil {
		release, ok, cancelled := acquireSem(r.Context(), s.slowCallSem, callSemAcquireTimeout)
		if !ok {
			if cancelled {
				return abort("request cancelled while waiting for slow MCP execution slot")
			}
			return abort("server busy: too many concurrent slow build/LLM MCP calls; retry shortly")
		}
		defer release()
	}
	ctx, cancel := context.WithTimeout(r.Context(), toolCallLimit)
	defer cancel()
	ctx = withMCPSettings(ctx, settings)
	ctx = withMCPTokenID(ctx, tok.ID)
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
	result = maskSensitiveToolResult(tool.Name, result)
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

func (s *Server) requiresSendingForCall(ctx context.Context, tool string, args Args) bool {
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
	if cid == "" || validatePathParam("campaign_id", cid) != nil || s.campaignStatus == nil {
		return true
	}
	st, err := s.campaignStatus(ctx, cid)
	if err != nil {
		return true
	}
	return !strings.EqualFold(strings.TrimSpace(st), "draft")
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
		if len(pr.Enum) > 0 && args.Has(pr.Name) {
			v := args.String(pr.Name)
			if (pr.Required || v != "") && !slices.Contains(pr.Enum, v) {
				return bad(fmt.Sprintf("invalid %s %q (expected %s)", pr.Name, v, strings.Join(pr.Enum, ", ")))
			}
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
	if _, hasActor := shared.InternalActorFromContext(ctx); !hasActor {
		if s.actorResolver == nil {
			return http.StatusInternalServerError, http.Header{"Content-Type": []string{"text/plain"}}, []byte("cannot resolve admin principal: resolver not configured")
		}
		actor, err := s.actorResolver(ctx)
		if err != nil {
			return http.StatusInternalServerError, http.Header{"Content-Type": []string{"text/plain"}}, []byte("cannot resolve admin principal: " + err.Error())
		}
		ctx = shared.WithInternalActor(ctx, actor)
	}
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
	if _, hasActor := shared.InternalActorFromContext(ctx); !hasActor {
		actor, err := s.actorResolver(ctx)
		if err != nil {
			return callText("cannot resolve admin principal: "+err.Error(), true, nil)
		}
		ctx = shared.WithInternalActor(ctx, actor)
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
