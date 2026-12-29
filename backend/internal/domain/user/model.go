package user

import "phishguard/internal/doctime"

const StatusActive = "active"

type User struct {
	ID, Username, PasswordHash, Status string
	CreatedAt, UpdatedAt               doctime.Instant
}

type Session struct {
	ID, UserID, TokenHash, Status   string
	ExpiresAt, RevokedAt, CreatedAt doctime.Instant
}

type AuditLog struct {
	ID            string          `json:"id"`
	ActorUserID   string          `json:"actor_user_id"`
	ActorUsername string          `json:"actor_username,omitempty"`
	Action        string          `json:"action"`
	ResourceType  string          `json:"resource_type"`
	ResourceID    string          `json:"resource_id"`
	MetadataJSON  string          `json:"metadata_json"`
	IP            string          `json:"ip"`
	UserAgent     string          `json:"user_agent"`
	CreatedAt     doctime.Instant `json:"created_at"`
}

type AuditLogFilter struct{ Action, ResourceType, Query, From, To string }
