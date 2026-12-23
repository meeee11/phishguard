package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"fishtool/internal/doctime"
	domainflow "fishtool/internal/domain/flow"
)

func encodeScenarioConfig(cfg domainflow.ScenarioConfig) (string, error) {
	return encodeEntityConfig[domainflow.ScenarioConfig, *domainflow.ScenarioConfig](cfg, "scenario config")
}

func decodeScenarioConfig(scenarioID, raw string) (domainflow.ScenarioConfig, error) {
	return decodeEntityConfig[domainflow.ScenarioConfig, *domainflow.ScenarioConfig](scenarioID, raw, "scenario config")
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
