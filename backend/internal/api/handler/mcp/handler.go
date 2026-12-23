// Package mcp provides the admin API for MCP bearer tokens, tool groups, and call stats.
package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"fishtool/internal/api/dto"
	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/api/shared"
	"fishtool/internal/doctime"
	mcpsvc "fishtool/internal/mcp"
	"fishtool/internal/secret"
	"fishtool/internal/store"
	"fishtool/pkg/apperr"
)

type Handler struct {
	store           store.Store
	audit           shared.AuditFn
	onTokensChanged func()
	onFlushStats    func(context.Context)
}

func New(st store.Store, a shared.AuditFn) *Handler { return &Handler{store: st, audit: a} }
func (h *Handler) SetOnTokensChanged(fn func())     { h.onTokensChanged = fn }
func (h *Handler) SetOnFlushStats(fn func(context.Context)) {
	h.onFlushStats = fn
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	rows, err := h.store.ListMCPTokens(r.Context())
	crud.WriteListResponse(w, r, dto.MCPTokenResponsesFromStore(rows), len(rows), 1, len(rows), err, "mcp.query_failed")
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	req, ok := crud.DecodeValid[dto.CreateMCPTokenRequest](w, r)
	if !ok {
		return
	}
	raw, err := secret.Token(256)
	if err != nil {
		response.WriteAppError(w, r, apperr.NewInternal("token generation failed", err))
		return
	}
	created, err := h.store.CreateMCPToken(r.Context(), store.MCPToken{
		Name: req.Name, ReadOnly: req.ReadOnly, TokenHash: secret.SHA256Hex(raw),
	})
	if err != nil {
		crud.Internal(w, r, "mcp.create_failed", err)
		return
	}
	meta, _ := json.Marshal(struct {
		Name     string `json:"name"`
		ReadOnly bool   `json:"read_only"`
	}{created.Name, created.ReadOnly})
	if h.onTokensChanged != nil {
		h.onTokensChanged()
	}
	crud.Audit(h.audit, r, "mcp_token_created", "mcp_token", created.ID, string(meta))
	response.WriteJSON(w, http.StatusCreated, dto.MCPTokenCreatedResponse{
		MCPTokenResponse: dto.MCPTokenResponse{
			ID: created.ID, Name: created.Name, ReadOnly: created.ReadOnly, CreatedAt: created.CreatedAt.UnixMilli(),
		},
		Token: raw,
	})
}

func (h *Handler) Groups(w http.ResponseWriter, r *http.Request) {
	stats := mcpsvc.GroupStats()
	details := make([]dto.MCPGroupInfo, len(stats))
	for i, st := range stats {
		details[i] = dto.MCPGroupInfo{ID: st.ID, ToolCount: st.ToolCount, ReadCount: st.ReadCount, WriteCount: st.WriteCount}
	}
	response.WriteJSON(w, http.StatusOK, dto.MCPGroupsResponse{Groups: mcpsvc.KnownGroups(), Details: details})
}

func (h *Handler) Revoke(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.store.RevokeMCPToken(r.Context(), id, doctime.Now()); err != nil {
		crud.WriteLookupError(w, r, err, "mcp.token_not_found", "mcp.query_failed")
		return
	}
	if h.onTokensChanged != nil {
		h.onTokensChanged()
	}
	crud.Audit(h.audit, r, "mcp_token_revoked", "mcp_token", id, "{}")
	response.WriteJSON(w, http.StatusOK, dto.MCPRevokeResponse{Revoked: true})
}

type aggCount struct {
	group                       string
	calls, ok, err, dur, lastMS int64
}

func (a *aggCount) add(r store.MCPToolCallStatRow, last int64) {
	a.calls += r.CallCount
	a.ok += r.SuccessCount
	a.err += r.ErrorCount
	a.dur += r.TotalDurationMs
	a.lastMS = max(a.lastMS, last)
}

func (a *aggCount) lastPtr() *int64 {
	if a.lastMS <= 0 {
		return nil
	}
	v := a.lastMS
	return &v
}

func addAgg(m map[string]*aggCount, key, group string, r store.MCPToolCallStatRow, last int64) {
	a := m[key]
	if a == nil {
		a = &aggCount{group: group}
		m[key] = a
	}
	a.add(r, last)
}

func sortByCalls[T any](items []T, calls func(T) int64, name func(T) string) []T {
	slices.SortFunc(items, func(a, b T) int { return cmp.Or(cmp.Compare(calls(b), calls(a)), cmp.Compare(name(a), name(b))) })
	return items
}

func (h *Handler) Stats(w http.ResponseWriter, r *http.Request) {
	if h.onFlushStats != nil {
		h.onFlushStats(r.Context())
	}
	rows, err := h.store.ListMCPToolCallStats(r.Context())
	if err != nil {
		crud.Internal(w, r, "mcp.stats_failed", err)
		return
	}
	tokens, err := h.store.ListMCPTokens(r.Context())
	if err != nil {
		crud.Internal(w, r, "mcp.query_failed", err)
		return
	}
	tokenByID := make(map[string]store.MCPToken, len(tokens))
	for _, tk := range tokens {
		tokenByID[tk.ID] = tk
	}
	q := r.URL.Query()
	fGroup, fToken, fQ := strings.TrimSpace(q.Get("group")), strings.TrimSpace(q.Get("token_id")), strings.ToLower(strings.TrimSpace(q.Get("q")))
	byTool, byGroup, byToken := map[string]*aggCount{}, map[string]*aggCount{}, map[string]*aggCount{}
	var sum aggCount
	for _, row := range rows {
		var rowLast int64
		if row.LastCalledAt.Valid() {
			rowLast = row.LastCalledAt.UnixMilli()
		}
		addAgg(byGroup, row.ToolGroup, "", row, rowLast)
		if row.TokenID != "" {
			addAgg(byToken, row.TokenID, "", row, rowLast)
		}
		if fToken != "" && row.TokenID != fToken {
			continue
		}
		sum.add(row, rowLast)
		if (fGroup != "" && row.ToolGroup != fGroup) ||
			(fQ != "" && !strings.Contains(strings.ToLower(row.ToolName), fQ) && !strings.Contains(strings.ToLower(row.ToolGroup), fQ)) {
			continue
		}
		addAgg(byTool, row.ToolName, row.ToolGroup, row, rowLast)
	}

	toolsList := make([]dto.MCPToolCallStat, 0, len(byTool))
	for name, a := range byTool {
		var avg int64
		if a.calls > 0 {
			avg = a.dur / a.calls
		}
		toolsList = append(toolsList, dto.MCPToolCallStat{
			ToolName: name, Group: a.group, CallCount: a.calls, SuccessCount: a.ok, ErrorCount: a.err, AvgDurationMs: avg, LastCalledAt: a.lastPtr(),
		})
	}
	groupsList := make([]dto.MCPGroupCallStat, 0, len(byGroup))
	for group, a := range byGroup {
		groupsList = append(groupsList, dto.MCPGroupCallStat{
			Group: group, CallCount: a.calls, SuccessCount: a.ok, ErrorCount: a.err, LastCalledAt: a.lastPtr(),
		})
	}
	tokensList := make([]dto.MCPTokenCallStat, 0, len(byToken))
	for id, a := range byToken {
		name, revoked := id, false
		if tk, found := tokenByID[id]; found {
			name, revoked = tk.Name, tk.RevokedAt.Valid()
		}
		tokensList = append(tokensList, dto.MCPTokenCallStat{
			TokenID: id, TokenName: name, Revoked: revoked, CallCount: a.calls, SuccessCount: a.ok, ErrorCount: a.err, LastCalledAt: a.lastPtr(),
		})
	}
	response.WriteJSON(w, http.StatusOK, dto.MCPStatsResponse{
		Summary:   dto.MCPStatsSummary{TotalCalls: sum.calls, SuccessCalls: sum.ok, ErrorCalls: sum.err, ActiveTools: len(toolsList), LastCalledAt: sum.lastPtr()},
		ToolStats: sortByCalls(toolsList, func(v dto.MCPToolCallStat) int64 { return v.CallCount }, func(v dto.MCPToolCallStat) string { return v.ToolName }),
		Groups:    sortByCalls(groupsList, func(v dto.MCPGroupCallStat) int64 { return v.CallCount }, func(v dto.MCPGroupCallStat) string { return v.Group }),
		Tokens:    sortByCalls(tokensList, func(v dto.MCPTokenCallStat) int64 { return v.CallCount }, func(v dto.MCPTokenCallStat) string { return v.TokenName }),
	})
}

func (h *Handler) ResetStats(w http.ResponseWriter, r *http.Request) {
	if h.onFlushStats != nil {
		h.onFlushStats(r.Context())
	}
	if err := h.store.ResetMCPToolCallStats(r.Context()); err != nil {
		crud.Internal(w, r, "mcp.stats_reset_failed", err)
		return
	}
	crud.Audit(h.audit, r, "mcp_stats_reset", "mcp_token", "stats", "{}")
	response.WriteJSON(w, http.StatusOK, dto.MCPStatsResetResponse{Reset: true})
}
