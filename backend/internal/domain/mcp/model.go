package mcp

import "phishguard/internal/doctime"

type Token struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	TokenHash  string          `json:"-"`
	ReadOnly   bool            `json:"read_only"`
	CreatedAt  doctime.Instant `json:"created_at"`
	LastUsedAt doctime.Instant `json:"last_used_at,omitempty"`
	RevokedAt  doctime.Instant `json:"revoked_at,omitempty"`
}

func (t Token) Active() bool { return !t.RevokedAt.Valid() }

type ToolCallRecord struct {
	ToolName, ToolGroup, TokenID string
	Success                      bool
	DurationMs                   int64
	CalledAt                     doctime.Instant
}

type ToolCallStatRow struct {
	ToolName        string          `json:"tool_name"`
	ToolGroup       string          `json:"tool_group"`
	TokenID         string          `json:"token_id"`
	CallCount       int64           `json:"call_count"`
	SuccessCount    int64           `json:"success_count"`
	ErrorCount      int64           `json:"error_count"`
	TotalDurationMs int64           `json:"total_duration_ms"`
	LastCalledAt    doctime.Instant `json:"last_called_at"`
}
