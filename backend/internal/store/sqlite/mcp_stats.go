package sqlite

import (
	"context"
	"strings"

	"fishtool/internal/doctime"
	domainmcp "fishtool/internal/domain/mcp"
)

type (
	MCPToolCallRecord  = domainmcp.ToolCallRecord
	MCPToolCallStatRow = domainmcp.ToolCallStatRow
)

func (s *Store) RecordMCPToolCall(ctx context.Context, rec MCPToolCallRecord) error {
	toolName := strings.TrimSpace(rec.ToolName)
	if toolName == "" {
		return nil
	}
	at := rec.CalledAt
	if !at.Valid() {
		at = doctime.Now()
	}
	succInc, errInc := int64(0), int64(1)
	if rec.Success {
		succInc, errInc = 1, 0
	}
	return execOp(ctx, s.executor(ctx), "record mcp tool call",
		`INSERT INTO mcp_tool_call_stats (tool_name, tool_group, token_id, call_count, success_count, error_count, total_duration_ms, last_called_at) VALUES (?, ?, ?, 1, ?, ?, ?, ?) ON CONFLICT(tool_name, token_id) DO UPDATE SET tool_group = CASE WHEN excluded.tool_group != '' THEN excluded.tool_group ELSE mcp_tool_call_stats.tool_group END, call_count = mcp_tool_call_stats.call_count + 1, success_count = mcp_tool_call_stats.success_count + excluded.success_count, error_count = mcp_tool_call_stats.error_count + excluded.error_count, total_duration_ms = mcp_tool_call_stats.total_duration_ms + excluded.total_duration_ms, last_called_at = CASE WHEN excluded.last_called_at > mcp_tool_call_stats.last_called_at THEN excluded.last_called_at ELSE mcp_tool_call_stats.last_called_at END`,
		toolName, strings.TrimSpace(rec.ToolGroup), strings.TrimSpace(rec.TokenID), succInc, errInc, max(rec.DurationMs, 0), at.UnixMilli())
}
func (s *Store) ListMCPToolCallStats(ctx context.Context) ([]MCPToolCallStatRow, error) {
	out, err := queryAll(ctx, s.reader(ctx),
		`SELECT tool_name, tool_group, token_id, call_count, success_count, error_count, total_duration_ms, last_called_at FROM mcp_tool_call_stats ORDER BY call_count DESC, last_called_at DESC, tool_name ASC`,
		nil, func(r rowScanner) (MCPToolCallStatRow, error) {
			var row MCPToolCallStatRow
			var lastMS int64
			err := r.Scan(&row.ToolName, &row.ToolGroup, &row.TokenID, &row.CallCount, &row.SuccessCount, &row.ErrorCount, &row.TotalDurationMs, &lastMS)
			row.LastCalledAt, _ = doctime.FromMillis(lastMS)
			return row, err
		})
	return out, wrapErr("list mcp tool call stats", err)
}
func (s *Store) ResetMCPToolCallStats(ctx context.Context) error {
	return execOp(ctx, s.executor(ctx), "reset mcp tool call stats", `DELETE FROM mcp_tool_call_stats`)
}
