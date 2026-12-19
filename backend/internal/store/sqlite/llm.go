package sqlite

import (
	"context"
	"encoding/json"
	"strings"

	"fishtool/internal/doctime"
	domainllm "fishtool/internal/domain/llm"
	"fishtool/internal/secret"
)

type LLMConfig = domainllm.LLMConfig

const llmConfigCols = `id, name, provider, api_base, api_key_encrypted, api_format, models, model, status, notes, created_at, updated_at`

func llmModelsToJSON(models []string) string {
	if len(models) > 0 {
		if b, err := json.Marshal(models); err == nil {
			return string(b)
		}
	}
	return "[]"
}
func llmModelsFromJSON(raw string) []string {
	var out []string
	if raw == "" || json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}
func normalizeLLMConfig(c *LLMConfig) {
	c.Models = llmModelsFromJSON(llmModelsToJSON(c.Models))
	if c.Model == "" && len(c.Models) > 0 {
		c.Model = c.Models[0]
	}
	if len(c.Models) == 0 && c.Model != "" {
		c.Models = []string{c.Model}
	}
}
func scanLLMConfig(r rowScanner) (LLMConfig, error) {
	var c LLMConfig
	var modelsJSON string
	if err := r.Scan(&c.ID, &c.Name, &c.Provider, &c.APIBase, &c.APIKeyEncrypted, &c.APIFormat, &modelsJSON, &c.Model, &c.Status, &c.Notes, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return LLMConfig{}, err
	}
	c.Models = llmModelsFromJSON(modelsJSON)
	normalizeLLMConfig(&c)
	return c, nil
}
func (s *Store) ListLLMConfigs(ctx context.Context, search string, page, pageSize int) ([]LLMConfig, int, error) {
	return listLikePage(ctx, s.reader(ctx), "llm_configs", llmConfigCols, `created_at DESC, rowid DESC`, strings.TrimSpace(search), []string{"name", "provider", "model"}, page, pageSize, scanLLMConfig)
}
func (s *Store) GetLLMConfig(ctx context.Context, id string) (LLMConfig, error) {
	c, err := getOne(ctx, s.reader(ctx), `SELECT `+llmConfigCols+` FROM llm_configs WHERE id = ?`, []any{id}, scanLLMConfig)
	return c, wrapErr("get llm config", err)
}
func (s *Store) CreateLLMConfig(ctx context.Context, c LLMConfig) (LLMConfig, error) {
	id, err := secret.Token(128)
	if err != nil {
		return LLMConfig{}, err
	}
	now := doctime.Now()
	c.ID, c.CreatedAt, c.UpdatedAt = id, now, now
	c.Status, c.Provider, c.APIBase, c.Model = defaultStr(c.Status, "active"), defaultStr(c.Provider, "deepseek"), defaultStr(c.APIBase, "https://api.deepseek.com"), defaultStr(c.Model, "deepseek-chat")
	normalizeLLMConfig(&c)
	return execRet(ctx, s.executor(ctx), c, "create llm config", `INSERT INTO llm_configs (`+llmConfigCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Name, c.Provider, c.APIBase, c.APIKeyEncrypted, c.APIFormat, llmModelsToJSON(c.Models), c.Model, c.Status, c.Notes, c.CreatedAt, c.UpdatedAt)
}
func (s *Store) UpdateLLMConfig(ctx context.Context, c LLMConfig) (LLMConfig, error) {
	c.UpdatedAt = doctime.Now()
	normalizeLLMConfig(&c)
	return execMustRet(ctx, s.executor(ctx), c, "update llm config", `UPDATE llm_configs SET name=?, provider=?, api_base=?, api_key_encrypted=?, api_format=?, models=?, model=?, status=?, notes=?, updated_at=? WHERE id=?`,
		c.Name, c.Provider, c.APIBase, c.APIKeyEncrypted, c.APIFormat, llmModelsToJSON(c.Models), c.Model, c.Status, c.Notes, c.UpdatedAt, c.ID)
}
func (s *Store) DeleteLLMConfig(ctx context.Context, id string) error {
	return wrapErr("delete llm config", deleteByID(ctx, s.executor(ctx), "llm_configs", id))
}
