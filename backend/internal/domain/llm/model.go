package llm

import "phishguard/internal/doctime"

type LLMConfig struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Provider        string          `json:"provider"`
	APIBase         string          `json:"api_base"`
	APIKeyEncrypted string          `json:"api_key_encrypted,omitempty"`
	APIFormat       string          `json:"api_format"`
	Models          []string        `json:"models"`
	Model           string          `json:"model"`
	Status          string          `json:"status"`
	Notes           string          `json:"notes"`
	CreatedAt       doctime.Instant `json:"created_at"`
	UpdatedAt       doctime.Instant `json:"updated_at"`
}
