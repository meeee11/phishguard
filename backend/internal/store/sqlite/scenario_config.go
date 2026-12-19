package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	domainflow "fishtool/internal/domain/flow"
)

func encodeScenarioConfig(cfg domainflow.ScenarioConfig) (string, error) {
	cfg.Normalize()
	if cfg.IsDefault() {
		return "{}", nil
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshal scenario config: %w", err)
	}
	return string(raw), nil
}

func decodeScenarioConfig(scenarioID, raw string) (domainflow.ScenarioConfig, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" {
		return domainflow.ScenarioConfig{}, nil
	}
	var cfg domainflow.ScenarioConfig
	if err := json.Unmarshal([]byte(trimmed), &cfg); err != nil {
		return domainflow.ScenarioConfig{}, fmt.Errorf("decode scenario config %s: %w", scenarioID, err)
	}
	cfg.Normalize()
	return cfg, nil
}

func (s *Store) UpdateScenarioConfig(ctx context.Context, scenarioID string, cfg domainflow.ScenarioConfig) error {
	raw, err := encodeScenarioConfig(cfg)
	if err != nil {
		return err
	}
	return wrapErr("update scenario config", execMustAffect(ctx, s.executor(ctx),
		`UPDATE scenarios SET config_json = ?, updated_at = ? WHERE id = ? AND status != 'deleted'`,
		raw, doctime.Now(), scenarioID))
}

func (s *Store) GetScenarioPublishedSnapshot(ctx context.Context, scenarioID string) (domainflow.ScenarioPublishedSnapshot, error) {
	raw, err := queryScalar[string](ctx, s.reader(ctx), `SELECT snapshot_json FROM scenario_published_snapshots WHERE scenario_id = ?`, scenarioID)
	if errors.Is(err, sql.ErrNoRows) {
		return domainflow.ScenarioPublishedSnapshot{}, ErrNotFound
	}
	if err != nil {
		return domainflow.ScenarioPublishedSnapshot{}, fmt.Errorf("get scenario snapshot: %w", err)
	}
	var snap domainflow.ScenarioPublishedSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return domainflow.ScenarioPublishedSnapshot{}, fmt.Errorf("decode scenario snapshot: %w", err)
	}
	snap.Scenario.Config.Normalize()
	return snap, nil
}

func (s *Store) SaveScenarioPublishedSnapshot(ctx context.Context, scenarioID string, snap domainflow.ScenarioPublishedSnapshot) error {
	raw, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("marshal scenario snapshot: %w", err)
	}
	return execOp(ctx, s.executor(ctx), "save scenario snapshot",
		`INSERT INTO scenario_published_snapshots (scenario_id, snapshot_json, updated_at) VALUES (?, ?, ?) ON CONFLICT(scenario_id) DO UPDATE SET snapshot_json = excluded.snapshot_json, updated_at = excluded.updated_at`,
		scenarioID, string(raw), doctime.Now())
}
