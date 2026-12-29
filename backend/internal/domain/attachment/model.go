package attachment

import "phishguard/internal/doctime"

type Attachment struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	ContentType string          `json:"content_type"`
	StorageName string          `json:"-"`
	SizeBytes   int64           `json:"size_bytes"`
	SHA256      string          `json:"sha256"`
	CreatedAt   doctime.Instant `json:"created_at"`
}
