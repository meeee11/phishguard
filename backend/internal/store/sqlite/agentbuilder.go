package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"fishtool/internal/doctime"
	"fishtool/internal/domain/agent"
	"fishtool/internal/store"
)

func scanAgentProfile(r rowScanner) (agent.AgentProfile, error) {
	var p agent.AgentProfile
	var cfg string
	err := r.Scan(&p.ID, &p.Name, &p.Description, &p.Revision, &p.SchemaVersion, &p.Arch, &cfg, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return p, err
	}
	p.ConfigJSON = cfg
	p.Config = json.RawMessage(cfg)
	return p, nil
}

const agentProfileCols = `id, name, description, revision, schema_version, arch, config_json, created_at, updated_at`

func (s *Store) ListAgentProfiles(ctx context.Context, search string, page, pageSize int) ([]agent.AgentProfile, int, error) {
	return listLikePage(ctx, s.reader(ctx), "agent_profiles", agentProfileCols, "updated_at DESC, rowid DESC", strings.TrimSpace(search), []string{"name", "description", "arch"}, page, pageSize, scanAgentProfile)
}

func (s *Store) GetAgentProfile(ctx context.Context, id string) (agent.AgentProfile, error) {
	p, err := getOne(ctx, s.reader(ctx), `SELECT `+agentProfileCols+` FROM agent_profiles WHERE id = ?`, []any{id}, scanAgentProfile)
	if err != nil {
		return p, wrapErr("get agent profile", err)
	}
	return p, nil
}

func (s *Store) GetAgentProfileRevision(ctx context.Context, id string, revision int) (agent.AgentProfile, error) {
	p, err := getOne(ctx, s.reader(ctx),
		`SELECT profile_id, name, description, revision, schema_version, arch, config_json, created_at, created_at FROM agent_profile_revisions WHERE profile_id = ? AND revision = ?`,
		[]any{id, revision}, scanAgentProfile)
	if err != nil {
		return p, wrapErr("get agent profile revision", err)
	}
	return p, nil
}

func (s *Store) CreateAgentProfile(ctx context.Context, p agent.AgentProfile) (agent.AgentProfile, error) {
	if err := ensureID(&p.ID); err != nil {
		return p, err
	}
	if p.Revision <= 0 {
		p.Revision = 1
	}
	if p.SchemaVersion <= 0 {
		p.SchemaVersion = 1
	}
	if p.Arch == "" {
		p.Arch = string(agent.ArchX64)
	}
	now := doctime.Now()
	p.CreatedAt, p.UpdatedAt = now, now
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "create agent profile",
			`INSERT INTO agent_profiles (`+agentProfileCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Name, p.Description, p.Revision, p.SchemaVersion, p.Arch, p.ConfigJSON, p.CreatedAt, p.UpdatedAt); err != nil {
			return err
		}
		return execOp(txCtx, exec, "snapshot agent profile revision",
			`INSERT INTO agent_profile_revisions (profile_id, revision, name, description, schema_version, arch, config_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Revision, p.Name, p.Description, p.SchemaVersion, p.Arch, p.ConfigJSON, now)
	})
	if err != nil {
		return p, err
	}
	return p, nil
}

func (s *Store) UpdateAgentProfile(ctx context.Context, p agent.AgentProfile) (agent.AgentProfile, error) {
	now := doctime.Now()
	expectedRev := p.Revision
	p.UpdatedAt = now
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if expectedRev > 0 {
			p.Revision = expectedRev + 1
			n, err := execAffected(txCtx, exec,
				`UPDATE agent_profiles SET name=?, description=?, revision=?, schema_version=?, arch=?, config_json=?, updated_at=? WHERE id=? AND revision=?`,
				p.Name, p.Description, p.Revision, p.SchemaVersion, p.Arch, p.ConfigJSON, p.UpdatedAt, p.ID, expectedRev)
			if err != nil {
				return err
			}
			if n == 0 {
				cnt, cerr := queryCount(txCtx, exec, `SELECT COUNT(*) FROM agent_profiles WHERE id=?`, p.ID)
				if cerr != nil {
					return cerr
				}
				if cnt > 0 {
					return store.ErrRevisionConflict
				}
				return ErrNotFound
			}
		} else {
			var curRev int
			if err := exec.QueryRowContext(txCtx, `SELECT revision FROM agent_profiles WHERE id=?`, p.ID).Scan(&curRev); err != nil {
				return err
			}
			p.Revision = curRev + 1
			if err := execMustAffect(txCtx, exec,
				`UPDATE agent_profiles SET name=?, description=?, revision=?, schema_version=?, arch=?, config_json=?, updated_at=? WHERE id=? AND revision=?`,
				p.Name, p.Description, p.Revision, p.SchemaVersion, p.Arch, p.ConfigJSON, p.UpdatedAt, p.ID, curRev); err != nil {
				return err
			}
		}
		return execOp(txCtx, exec, "snapshot agent profile revision",
			`INSERT INTO agent_profile_revisions (profile_id, revision, name, description, schema_version, arch, config_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Revision, p.Name, p.Description, p.SchemaVersion, p.Arch, p.ConfigJSON, now)
	})
	if err != nil {
		return agent.AgentProfile{}, wrapErr("update agent profile", err)
	}
	return p, nil
}

func (s *Store) DeleteAgentProfile(ctx context.Context, id string) error {
	return wrapErr("delete agent profile", s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		n, err := queryCount(txCtx, exec, `SELECT COUNT(*) FROM build_recipes WHERE agent_profile_id = ?`, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w (%d recipe(s))", store.ErrAgentProfileInUse, n)
		}
		if err := execOp(txCtx, exec, "delete agent profile revisions", `DELETE FROM agent_profile_revisions WHERE profile_id = ?`, id); err != nil {
			return err
		}
		return deleteByID(txCtx, exec, "agent_profiles", id)
	}))
}

func scanDeliveryProfile(r rowScanner) (agent.DeliveryProfile, error) {
	var p agent.DeliveryProfile
	var cfg string
	err := r.Scan(&p.ID, &p.Name, &p.Description, &p.Revision, &p.SchemaVersion, &cfg, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return p, err
	}
	p.ConfigJSON = cfg
	p.Config = json.RawMessage(cfg)
	return p, nil
}

const deliveryProfileCols = `id, name, description, revision, schema_version, config_json, created_at, updated_at`

func (s *Store) ListDeliveryProfiles(ctx context.Context, search string, page, pageSize int) ([]agent.DeliveryProfile, int, error) {
	return listLikePage(ctx, s.reader(ctx), "delivery_profiles", deliveryProfileCols, "updated_at DESC, rowid DESC", strings.TrimSpace(search), []string{"name", "description"}, page, pageSize, scanDeliveryProfile)
}

func (s *Store) GetDeliveryProfile(ctx context.Context, id string) (agent.DeliveryProfile, error) {
	p, err := getOne(ctx, s.reader(ctx), `SELECT `+deliveryProfileCols+` FROM delivery_profiles WHERE id = ?`, []any{id}, scanDeliveryProfile)
	if err != nil {
		return p, wrapErr("get delivery profile", err)
	}
	return p, nil
}

func (s *Store) GetDeliveryProfileRevision(ctx context.Context, id string, revision int) (agent.DeliveryProfile, error) {
	p, err := getOne(ctx, s.reader(ctx),
		`SELECT profile_id, name, description, revision, schema_version, config_json, created_at, created_at FROM delivery_profile_revisions WHERE profile_id = ? AND revision = ?`,
		[]any{id, revision}, scanDeliveryProfile)
	if err != nil {
		return p, wrapErr("get delivery profile revision", err)
	}
	return p, nil
}

func (s *Store) CreateDeliveryProfile(ctx context.Context, p agent.DeliveryProfile) (agent.DeliveryProfile, error) {
	if err := ensureID(&p.ID); err != nil {
		return p, err
	}
	if p.Revision <= 0 {
		p.Revision = 1
	}
	if p.SchemaVersion <= 0 {
		p.SchemaVersion = 1
	}
	now := doctime.Now()
	p.CreatedAt, p.UpdatedAt = now, now
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "create delivery profile",
			`INSERT INTO delivery_profiles (`+deliveryProfileCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Name, p.Description, p.Revision, p.SchemaVersion, p.ConfigJSON, p.CreatedAt, p.UpdatedAt); err != nil {
			return err
		}
		return execOp(txCtx, exec, "snapshot delivery profile revision",
			`INSERT INTO delivery_profile_revisions (profile_id, revision, name, description, schema_version, config_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Revision, p.Name, p.Description, p.SchemaVersion, p.ConfigJSON, now)
	})
	if err != nil {
		return p, err
	}
	return p, nil
}

func (s *Store) UpdateDeliveryProfile(ctx context.Context, p agent.DeliveryProfile) (agent.DeliveryProfile, error) {
	now := doctime.Now()
	expectedRev := p.Revision
	p.UpdatedAt = now
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if expectedRev > 0 {
			p.Revision = expectedRev + 1
			n, err := execAffected(txCtx, exec,
				`UPDATE delivery_profiles SET name=?, description=?, revision=?, schema_version=?, config_json=?, updated_at=? WHERE id=? AND revision=?`,
				p.Name, p.Description, p.Revision, p.SchemaVersion, p.ConfigJSON, p.UpdatedAt, p.ID, expectedRev)
			if err != nil {
				return err
			}
			if n == 0 {
				cnt, cerr := queryCount(txCtx, exec, `SELECT COUNT(*) FROM delivery_profiles WHERE id=?`, p.ID)
				if cerr != nil {
					return cerr
				}
				if cnt > 0 {
					return store.ErrRevisionConflict
				}
				return ErrNotFound
			}
		} else {
			var curRev int
			if err := exec.QueryRowContext(txCtx, `SELECT revision FROM delivery_profiles WHERE id=?`, p.ID).Scan(&curRev); err != nil {
				return err
			}
			p.Revision = curRev + 1
			if err := execMustAffect(txCtx, exec,
				`UPDATE delivery_profiles SET name=?, description=?, revision=?, schema_version=?, config_json=?, updated_at=? WHERE id=? AND revision=?`,
				p.Name, p.Description, p.Revision, p.SchemaVersion, p.ConfigJSON, p.UpdatedAt, p.ID, curRev); err != nil {
				return err
			}
		}
		return execOp(txCtx, exec, "snapshot delivery profile revision",
			`INSERT INTO delivery_profile_revisions (profile_id, revision, name, description, schema_version, config_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Revision, p.Name, p.Description, p.SchemaVersion, p.ConfigJSON, now)
	})
	if err != nil {
		return agent.DeliveryProfile{}, wrapErr("update delivery profile", err)
	}
	return p, nil
}

func (s *Store) DeleteDeliveryProfile(ctx context.Context, id string) error {
	return wrapErr("delete delivery profile", s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		n, err := queryCount(txCtx, exec, `SELECT COUNT(*) FROM build_recipes WHERE delivery_profile_id = ?`, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w (%d recipe(s))", store.ErrDeliveryProfileInUse, n)
		}
		if err := execOp(txCtx, exec, "delete delivery profile revisions", `DELETE FROM delivery_profile_revisions WHERE profile_id = ?`, id); err != nil {
			return err
		}
		return deleteByID(txCtx, exec, "delivery_profiles", id)
	}))
}

const recipeCols = `id, name, description, revision, listener_id, callback_host, callback_port, arch, agent_profile_id, agent_profile_revision, delivery_profile_id, delivery_profile_revision, output_name, created_at, updated_at`

func scanRecipe(r rowScanner) (agent.BuildRecipe, error) {
	var b agent.BuildRecipe
	err := r.Scan(&b.ID, &b.Name, &b.Description, &b.Revision, &b.ListenerID, &b.CallbackHost, &b.CallbackPort, &b.Arch,
		&b.AgentProfileID, &b.AgentProfileRevision, &b.DeliveryProfileID, &b.DeliveryProfileRevision, &b.OutputName, &b.CreatedAt, &b.UpdatedAt)
	return b, err
}

func (s *Store) ListBuildRecipes(ctx context.Context, search string, page, pageSize int) ([]agent.BuildRecipe, int, error) {
	return listLikePage(ctx, s.reader(ctx), "build_recipes", recipeCols, "updated_at DESC, rowid DESC", strings.TrimSpace(search), []string{"name", "description", "callback_host", "output_name"}, page, pageSize, scanRecipe)
}

func (s *Store) GetBuildRecipe(ctx context.Context, id string) (agent.BuildRecipe, error) {
	b, err := getOne(ctx, s.reader(ctx), `SELECT `+recipeCols+` FROM build_recipes WHERE id = ?`, []any{id}, scanRecipe)
	if err != nil {
		return b, wrapErr("get build recipe", err)
	}
	return b, nil
}

func (s *Store) CreateBuildRecipe(ctx context.Context, b agent.BuildRecipe) (agent.BuildRecipe, error) {
	if err := ensureID(&b.ID); err != nil {
		return b, err
	}
	if b.Revision <= 0 {
		b.Revision = 1
	}
	if b.Arch == "" {
		b.Arch = string(agent.ArchX64)
	}
	now := doctime.Now()
	b.CreatedAt, b.UpdatedAt = now, now
	return execRet(ctx, s.executor(ctx), b, "create build recipe",
		`INSERT INTO build_recipes (`+recipeCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.Name, b.Description, b.Revision, b.ListenerID, b.CallbackHost, b.CallbackPort, b.Arch,
		b.AgentProfileID, b.AgentProfileRevision, b.DeliveryProfileID, b.DeliveryProfileRevision, b.OutputName, b.CreatedAt, b.UpdatedAt)
}

func (s *Store) UpdateBuildRecipe(ctx context.Context, b agent.BuildRecipe) (agent.BuildRecipe, error) {
	expectedRev := b.Revision
	b.UpdatedAt = doctime.Now()
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if expectedRev > 0 {
			b.Revision = expectedRev + 1
			n, err := execAffected(txCtx, exec,
				`UPDATE build_recipes SET name=?, description=?, revision=?, listener_id=?, callback_host=?, callback_port=?, arch=?, agent_profile_id=?, agent_profile_revision=?, delivery_profile_id=?, delivery_profile_revision=?, output_name=?, updated_at=? WHERE id=? AND revision=?`,
				b.Name, b.Description, b.Revision, b.ListenerID, b.CallbackHost, b.CallbackPort, b.Arch, b.AgentProfileID, b.AgentProfileRevision, b.DeliveryProfileID, b.DeliveryProfileRevision, b.OutputName, b.UpdatedAt, b.ID, expectedRev)
			if err != nil {
				return err
			}
			if n == 0 {
				cnt, cerr := queryCount(txCtx, exec, `SELECT COUNT(*) FROM build_recipes WHERE id=?`, b.ID)
				if cerr != nil {
					return cerr
				}
				if cnt > 0 {
					return store.ErrRevisionConflict
				}
				return ErrNotFound
			}
			return nil
		}
		var curRev int
		if err := exec.QueryRowContext(txCtx, `SELECT revision FROM build_recipes WHERE id=?`, b.ID).Scan(&curRev); err != nil {
			return err
		}
		b.Revision = curRev + 1
		return execMustAffect(txCtx, exec,
			`UPDATE build_recipes SET name=?, description=?, revision=?, listener_id=?, callback_host=?, callback_port=?, arch=?, agent_profile_id=?, agent_profile_revision=?, delivery_profile_id=?, delivery_profile_revision=?, output_name=?, updated_at=? WHERE id=? AND revision=?`,
			b.Name, b.Description, b.Revision, b.ListenerID, b.CallbackHost, b.CallbackPort, b.Arch, b.AgentProfileID, b.AgentProfileRevision, b.DeliveryProfileID, b.DeliveryProfileRevision, b.OutputName, b.UpdatedAt, b.ID, curRev)
	})
	if err != nil {
		return agent.BuildRecipe{}, wrapErr("update build recipe", err)
	}
	return b, nil
}

func (s *Store) DeleteBuildRecipe(ctx context.Context, id string) error {
	return wrapErr("delete build recipe", s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		n, err := queryCount(txCtx, exec, `SELECT COUNT(*) FROM campaigns WHERE build_recipe_id = ?`, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w (%d campaign(s))", store.ErrBuildRecipeInUse, n)
		}
		return deleteByID(txCtx, exec, "build_recipes", id)
	}))
}

const buildCols = `id, recipe_id, recipe_revision, agent_profile_id, agent_profile_revision, delivery_profile_id, delivery_profile_revision, arch, build_kind, campaign_id, target_id, target_label, payload_id, result, error_message, duration_ms, stage_timings_json, snapshot_json, output_kind, artifact_filename, artifact_sha256, manifest_json, created_at`

func scanBuild(r rowScanner) (agent.BuildRecord, error) {
	var b agent.BuildRecord
	err := r.Scan(&b.ID, &b.RecipeID, &b.RecipeRevision, &b.AgentProfileID, &b.AgentProfileRevision, &b.DeliveryProfileID, &b.DeliveryProfileRevision,
		&b.Arch, &b.BuildKind, &b.CampaignID, &b.TargetID, &b.TargetLabel, &b.PayloadID, &b.Result, &b.ErrorMessage, &b.DurationMs,
		&b.StageTimingsJSON, &b.SnapshotJSON, &b.OutputKind, &b.ArtifactFilename, &b.ArtifactSHA256, &b.ManifestJSON, &b.CreatedAt)
	return b, err
}

func (s *Store) SaveBuildRecord(ctx context.Context, b agent.BuildRecord) (agent.BuildRecord, error) {
	if err := ensureID(&b.ID); err != nil {
		return b, err
	}
	if b.CreatedAt.Valid() == false {
		b.CreatedAt = doctime.Now()
	}
	if b.Result == "" {
		b.Result = "success"
	}
	if b.StageTimingsJSON == "" {
		b.StageTimingsJSON = "{}"
	}
	if b.SnapshotJSON == "" {
		b.SnapshotJSON = "{}"
	}
	if b.ManifestJSON == "" {
		b.ManifestJSON = "{}"
	}
	return execRet(ctx, s.executor(ctx), b, "save build record",
		`INSERT INTO payload_builds (`+buildCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.RecipeID, b.RecipeRevision, b.AgentProfileID, b.AgentProfileRevision, b.DeliveryProfileID, b.DeliveryProfileRevision,
		b.Arch, b.BuildKind, b.CampaignID, b.TargetID, b.TargetLabel, b.PayloadID, b.Result, b.ErrorMessage, b.DurationMs,
		b.StageTimingsJSON, b.SnapshotJSON, b.OutputKind, b.ArtifactFilename, b.ArtifactSHA256, b.ManifestJSON, b.CreatedAt)
}

func (s *Store) GetBuildRecord(ctx context.Context, id string) (agent.BuildRecord, error) {
	b, err := getOne(ctx, s.reader(ctx), `SELECT `+buildCols+` FROM payload_builds WHERE id = ?`, []any{id}, scanBuild)
	if err != nil {
		return b, wrapErr("get build record", err)
	}
	return b, nil
}

func (s *Store) ListBuildRecords(ctx context.Context, recipeID, result, buildKind string, page, pageSize int) ([]agent.BuildRecord, int, error) {
	var w whereBuilder
	w.eq("recipe_id", recipeID)
	w.eq("result", result)
	w.eq("build_kind", buildKind)
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM payload_builds`+where,
		`SELECT `+buildCols+` FROM payload_builds`+where+` ORDER BY created_at DESC, rowid DESC`, w.args, page, pageSize, scanBuild)
}

const issuedCols = `payload_id, build_id, recipe_id, campaign_id, target_id, target_label, source, key_id, output_kind, artifact_filename, artifact_sha256, manifest_json, agent_snapshot_json, delivery_snapshot_json, artifact_password, status, revoked_at, expires_at, created_at`

func scanIssued(r rowScanner) (agent.IssuedPayload, error) {
	var p agent.IssuedPayload
	err := r.Scan(&p.PayloadID, &p.BuildID, &p.RecipeID, &p.CampaignID, &p.TargetID, &p.TargetLabel, &p.Source, &p.KeyID,
		&p.OutputKind, &p.ArtifactFilename, &p.ArtifactSHA256, &p.ManifestJSON, &p.AgentSnapshotJSON, &p.DeliverySnapshotJSON,
		&p.ArtifactPassword, &p.Status, &p.RevokedAt, &p.ExpiresAt, &p.CreatedAt)
	if err == nil && p.Status == agent.PayloadActive && p.ExpiresAt.Valid() && doctime.Now().After(p.ExpiresAt) {
		p.Status = "expired"
	}
	return p, err
}

// IssuePayload inserts the issued credential together with its final build
// record in one transaction, so a callback credential can never exist without
// an audit/build record (and vice versa for final artifacts).
func (s *Store) IssuePayload(ctx context.Context, p agent.IssuedPayload, b *agent.BuildRecord) error {
	if p.PayloadID == "" {
		return fmt.Errorf("issue payload: missing payload_id")
	}
	if p.Status == "" {
		p.Status = agent.PayloadActive
	}
	if p.Source == "" {
		p.Source = "manual"
	}
	if p.ManifestJSON == "" {
		p.ManifestJSON = "{}"
	}
	now := doctime.Now()
	if !p.CreatedAt.Valid() {
		p.CreatedAt = now
	}
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "insert issued payload",
			`INSERT INTO issued_payloads (`+issuedCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.PayloadID, p.BuildID, p.RecipeID, p.CampaignID, p.TargetID, p.TargetLabel, p.Source, p.KeyID,
			p.OutputKind, p.ArtifactFilename, p.ArtifactSHA256, p.ManifestJSON, p.AgentSnapshotJSON, p.DeliverySnapshotJSON,
			p.ArtifactPassword, p.Status, p.RevokedAt, p.ExpiresAt, p.CreatedAt); err != nil {
			return err
		}
		if b != nil {
			if err := ensureID(&b.ID); err != nil {
				return err
			}
			if b.PayloadID == "" {
				b.PayloadID = p.PayloadID
			}
			if b.Result == "" {
				b.Result = "success"
			}
			if !b.CreatedAt.Valid() {
				b.CreatedAt = now
			}
			if b.StageTimingsJSON == "" {
				b.StageTimingsJSON = "{}"
			}
			if b.SnapshotJSON == "" {
				b.SnapshotJSON = "{}"
			}
			if b.ManifestJSON == "" {
				b.ManifestJSON = "{}"
			}
			if err := execOp(txCtx, exec, "insert build record",
				`INSERT INTO payload_builds (`+buildCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				b.ID, b.RecipeID, b.RecipeRevision, b.AgentProfileID, b.AgentProfileRevision, b.DeliveryProfileID, b.DeliveryProfileRevision,
				b.Arch, b.BuildKind, b.CampaignID, b.TargetID, b.TargetLabel, b.PayloadID, b.Result, b.ErrorMessage, b.DurationMs,
				b.StageTimingsJSON, b.SnapshotJSON, b.OutputKind, b.ArtifactFilename, b.ArtifactSHA256, b.ManifestJSON, b.CreatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) GetIssuedPayload(ctx context.Context, payloadID string) (agent.IssuedPayload, error) {
	p, err := getOne(ctx, s.reader(ctx), `SELECT `+issuedCols+` FROM issued_payloads WHERE payload_id = ?`, []any{payloadID}, scanIssued)
	if err != nil {
		return p, wrapErr("get issued payload", err)
	}
	return p, nil
}

func (s *Store) RevokeIssuedPayload(ctx context.Context, payloadID string) error {
	n, err := execAffected(ctx, s.executor(ctx),
		`UPDATE issued_payloads SET status='revoked', revoked_at=? WHERE payload_id=? AND status='active'`,
		doctime.Now(), payloadID)
	if err != nil {
		return wrapErr("revoke issued payload", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListIssuedPayloads(ctx context.Context, campaignID string, page, pageSize int) ([]agent.IssuedPayload, int, error) {
	var w whereBuilder
	w.eq("campaign_id", campaignID)
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM issued_payloads`+where,
		`SELECT `+issuedCols+` FROM issued_payloads`+where+` ORDER BY created_at DESC, rowid DESC`, w.args, page, pageSize, scanIssued)
}

func (s *Store) CountActiveIssuedPayloadsByKey(ctx context.Context, keyID string) (int, error) {
	if strings.TrimSpace(keyID) == "" {
		return 0, nil
	}
	n, err := queryCount(ctx, s.reader(ctx),
		`SELECT COUNT(*) FROM issued_payloads WHERE key_id=? AND status='active' AND (expires_at IS NULL OR expires_at > ?)`,
		keyID, doctime.Now())
	if err != nil {
		return 0, wrapErr("count active issued payloads by key", err)
	}
	return n, nil
}

// ClaimPayloadSequence atomically advances the replay watermark for
// (payload_id, session_id). Every session is persisted so a captured frame
// can never be replayed after a process restart or after other sessions.
func (s *Store) ClaimPayloadSequence(ctx context.Context, payloadID string, session []byte, seq int64) (bool, error) {
	if payloadID == "" || len(session) != 8 || seq <= 0 {
		return false, nil
	}
	fresh := false
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var maxSeq int64
		err := exec.QueryRowContext(txCtx, `SELECT max_seq FROM payload_replay_sessions WHERE payload_id=? AND session_id=?`, payloadID, session).Scan(&maxSeq)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := exec.ExecContext(txCtx, `INSERT INTO payload_replay_sessions(payload_id, session_id, max_seq, updated_at) VALUES (?, ?, ?, ?)`, payloadID, session, seq, doctime.Now()); err != nil {
				return fmt.Errorf("insert replay session: %w", err)
			}
			_, _ = exec.ExecContext(txCtx, `DELETE FROM payload_replay_sessions WHERE updated_at < ?`, doctime.New(doctime.Now().Add(-30*24*time.Hour)))
			fresh = true
		case err != nil:
			return fmt.Errorf("read replay session: %w", err)
		case seq > maxSeq:
			if _, err := exec.ExecContext(txCtx, `UPDATE payload_replay_sessions SET max_seq=?, updated_at=? WHERE payload_id=? AND session_id=?`, seq, doctime.Now(), payloadID, session); err != nil {
				return fmt.Errorf("update replay session: %w", err)
			}
			fresh = true
		default:
			fresh = false
		}
		return nil
	})
	return fresh, err
}

// Listener methods (new columns: callback_host, started_at).
const listenerCols = `id, name, bind_addr, callback_host, port, status, started_at, created_at, updated_at`

func scanListener(r rowScanner) (agent.Listener, error) {
	var l agent.Listener
	err := r.Scan(&l.ID, &l.Name, &l.BindAddr, &l.CallbackHost, &l.Port, &l.Status, &l.StartedAt, &l.CreatedAt, &l.UpdatedAt)
	return l, err
}

func (s *Store) ListListeners(ctx context.Context, search string, page, pageSize int) ([]agent.Listener, int, error) {
	return listLikePage(ctx, s.reader(ctx), "beacon_listeners", listenerCols, "created_at DESC, rowid DESC", strings.TrimSpace(search), []string{"name", "bind_addr", "callback_host", "CAST(port AS TEXT)"}, page, pageSize, scanListener)
}

func (s *Store) SearchBeaconListeners(ctx context.Context, search string, limit int) ([]agent.Listener, error) {
	return searchLike(ctx, s.reader(ctx), "beacon_listeners", listenerCols, "created_at DESC, rowid DESC", search, []string{"name", "bind_addr", "callback_host", "CAST(port AS TEXT)"}, limit, scanListener)
}

func (s *Store) GetListener(ctx context.Context, id string) (agent.Listener, error) {
	l, err := getOne(ctx, s.reader(ctx), `SELECT `+listenerCols+` FROM beacon_listeners WHERE id=?`, []any{id}, scanListener)
	if err != nil {
		return l, wrapErr("get listener", err)
	}
	return l, nil
}

func (s *Store) CreateListener(ctx context.Context, l agent.Listener) (agent.Listener, error) {
	if err := ensureID(&l.ID); err != nil {
		return l, err
	}
	now := doctime.Now()
	l.Status = defaultStr(l.Status, agent.ListenerStopped)
	l.BindAddr = defaultStr(l.BindAddr, "0.0.0.0")
	l.CreatedAt, l.UpdatedAt = now, now
	var out agent.Listener
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.checkListenerPortFree(txCtx, l.Port, ""); err != nil {
			return err
		}
		var err error
		out, err = execRet(txCtx, s.executor(txCtx), l, "create listener",
			`INSERT INTO beacon_listeners (`+listenerCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			l.ID, l.Name, l.BindAddr, l.CallbackHost, l.Port, l.Status, l.StartedAt, l.CreatedAt, l.UpdatedAt)
		return err
	})
	return out, err
}

func (s *Store) UpdateListener(ctx context.Context, l agent.Listener) (agent.Listener, error) {
	l.UpdatedAt = doctime.Now()
	var out agent.Listener
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.checkListenerPortFree(txCtx, l.Port, l.ID); err != nil {
			return err
		}
		var err error
		out, err = execMustRet(txCtx, s.executor(txCtx), l, "update listener",
			`UPDATE beacon_listeners SET name=?, bind_addr=?, callback_host=?, port=?, status=?, started_at=?, updated_at=? WHERE id=?`,
			l.Name, l.BindAddr, l.CallbackHost, l.Port, l.Status, l.StartedAt, l.UpdatedAt, l.ID)
		return err
	})
	return out, err
}

func (s *Store) DeleteListener(ctx context.Context, id string) error {
	n, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM build_recipes WHERE listener_id = ?`, id)
	if err != nil {
		return wrapErr("check listener usage", err)
	}
	if n > 0 {
		return wrapErr("delete listener", fmt.Errorf("%w (%d recipe(s))", store.ErrListenerInUse, n))
	}
	return wrapErr("delete listener", deleteByID(ctx, s.executor(ctx), "beacon_listeners", id))
}

func (s *Store) SetListenerStatus(ctx context.Context, id, status string) error {
	var startedAt any
	if status == agent.ListenerRunning {
		startedAt = doctime.Now()
	}
	_, err := execAffected(ctx, s.executor(ctx),
		`UPDATE beacon_listeners SET status=?, started_at=COALESCE(?, started_at), updated_at=? WHERE id=?`,
		status, startedAt, doctime.Now(), id)
	if err != nil {
		return wrapErr("set listener status", err)
	}
	// Some callers set status on a not-found id in startup recovery; verify row.
	if n, cerr := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM beacon_listeners WHERE id=?`, id); cerr == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListRunningListeners(ctx context.Context) ([]agent.Listener, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT `+listenerCols+` FROM beacon_listeners WHERE status='running' ORDER BY created_at`, nil, scanListener)
}

func (s *Store) checkListenerPortFree(ctx context.Context, port int, excludeID string) error {
	if port <= 0 {
		return nil
	}
	n, err := queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM beacon_listeners WHERE port = ? AND id != ?`, port, excludeID)
	if err != nil {
		return fmt.Errorf("check listener port: %w", err)
	}
	if n > 0 {
		return fmt.Errorf("port %d is already used by another beacon listener", port)
	}
	n, err = queryCount(ctx, s.reader(ctx), `SELECT COUNT(*) FROM site_services WHERE serving_mode = 'port' AND port = ?`, port)
	if err != nil {
		return fmt.Errorf("check listener port against sites: %w", err)
	}
	if n > 0 {
		return fmt.Errorf("port %d is already used by a site service", port)
	}
	return nil
}

// ---- runs / observations / hosts / evidence ----

func (s *Store) GetOrCreateRun(ctx context.Context, run agent.PayloadRun) (agent.PayloadRun, error) {
	now := doctime.Now()
	if !run.StartedAt.Valid() {
		run.StartedAt = now
	}
	if !run.ReceivedAt.Valid() {
		run.ReceivedAt = now
	}
	var out agent.PayloadRun
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		err := exec.QueryRowContext(txCtx,
			`SELECT id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at FROM payload_runs WHERE payload_id=? AND session_id=?`,
			run.PayloadID, run.SessionID).Scan(&out.ID, &out.PayloadID, &out.ListenerID, &out.HostID, &out.SessionID, &out.SourceIP, &out.ClientVersion, &out.StartedAt, &out.ReceivedAt, &out.CreatedAt)
		if err == nil {
			srcIP := run.SourceIP
			if srcIP == "" {
				srcIP = out.SourceIP
			}
			if _, uerr := exec.ExecContext(txCtx, `UPDATE payload_runs SET received_at=?, source_ip=? WHERE id=?`, now, srcIP, out.ID); uerr == nil {
				out.ReceivedAt = now
				out.SourceIP = srcIP
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := ensureID(&run.ID); err != nil {
			return err
		}
		run.CreatedAt = now
		out = run
		return execOp(txCtx, exec, "insert payload run",
			`INSERT INTO payload_runs (id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			run.ID, run.PayloadID, run.ListenerID, run.HostID, run.SessionID, run.SourceIP, run.ClientVersion, run.StartedAt, run.ReceivedAt, run.CreatedAt)
	})
	return out, err
}

func (s *Store) UpsertHost(ctx context.Context, h agent.Host, link agent.HostPayloadLink) (agent.Host, agent.HostPayloadLink, error) {
	now := doctime.Now()
	var outHost agent.Host
	var outLink agent.HostPayloadLink
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var id string
		var existing agent.Host
		err := exec.QueryRowContext(txCtx,
			`SELECT id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at FROM beacon_hosts WHERE fingerprint=?`,
			h.Fingerprint).Scan(&existing.ID, &existing.Fingerprint, &existing.Hostname, &existing.Username, &existing.Domain, &existing.OSVersion,
			&existing.MACAddresses, &existing.InternalIPs, &existing.PublicIP, &existing.FirstSeenAt, &existing.LastSeenAt, &existing.CheckinCount, &existing.CreatedAt, &existing.UpdatedAt)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if err := ensureID(&h.ID); err != nil {
				return err
			}
			h.FirstSeenAt, h.LastSeenAt, h.CreatedAt, h.UpdatedAt = now, now, now, now
			if h.CheckinCount <= 0 {
				h.CheckinCount = 1
			}
			if err := execOp(txCtx, exec, "insert host",
				`INSERT INTO beacon_hosts (id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				h.ID, h.Fingerprint, h.Hostname, h.Username, h.Domain, h.OSVersion, h.MACAddresses, h.InternalIPs, h.PublicIP, h.FirstSeenAt, h.LastSeenAt, h.CheckinCount, h.CreatedAt, h.UpdatedAt); err != nil {
				return err
			}
			id = h.ID
			outHost = h
		case err != nil:
			return err
		default:
			id = existing.ID
			merged := existing
			merged.Hostname = preferNonEmpty(h.Hostname, existing.Hostname)
			merged.Username = preferNonEmpty(h.Username, existing.Username)
			merged.Domain = preferNonEmpty(h.Domain, existing.Domain)
			merged.OSVersion = preferNonEmpty(h.OSVersion, existing.OSVersion)
			merged.MACAddresses = preferNonEmpty(h.MACAddresses, existing.MACAddresses)
			merged.InternalIPs = preferNonEmpty(h.InternalIPs, existing.InternalIPs)
			merged.PublicIP = preferNonEmpty(h.PublicIP, existing.PublicIP)
			merged.LastSeenAt = now
			merged.UpdatedAt = now
			merged.CheckinCount = existing.CheckinCount + 1
			if err := execOp(txCtx, exec, "update host",
				`UPDATE beacon_hosts SET hostname=?, username=?, domain=?, os_version=?, mac_addresses=?, internal_ips=?, public_ip=?, last_seen_at=?, checkin_count=?, updated_at=? WHERE id=?`,
				merged.Hostname, merged.Username, merged.Domain, merged.OSVersion, merged.MACAddresses, merged.InternalIPs, merged.PublicIP, merged.LastSeenAt, merged.CheckinCount, merged.UpdatedAt, id); err != nil {
				return err
			}
			outHost = merged
		}
		// link host <-> payload
		var linkCount int
		var linkFirst, linkLast doctime.Instant
		var linkCampaign, linkTarget, linkLabel string
		err = exec.QueryRowContext(txCtx,
			`SELECT campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count FROM host_payload_links WHERE host_id=? AND payload_id=?`,
			id, link.PayloadID).Scan(&linkCampaign, &linkTarget, &linkLabel, &linkFirst, &linkLast, &linkCount)
		if errors.Is(err, sql.ErrNoRows) {
			link.HostID = id
			link.FirstSeenAt, link.LastSeenAt = now, now
			link.CheckinCount = 1
			if err := execOp(txCtx, exec, "insert host payload link",
				`INSERT INTO host_payload_links (host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				id, link.PayloadID, link.CampaignID, link.TargetID, link.TargetLabel, link.FirstSeenAt, link.LastSeenAt, link.CheckinCount); err != nil {
				return err
			}
			outLink = link
		} else if err != nil {
			return err
		} else {
			link.HostID = id
			link.CampaignID = preferNonEmpty(link.CampaignID, linkCampaign)
			link.TargetID = preferNonEmpty(link.TargetID, linkTarget)
			link.TargetLabel = preferNonEmpty(link.TargetLabel, linkLabel)
			link.FirstSeenAt = linkFirst
			link.LastSeenAt = now
			link.CheckinCount = linkCount + 1
			if err := execOp(txCtx, exec, "update host payload link",
				`UPDATE host_payload_links SET campaign_id=?, target_id=?, target_label=?, last_seen_at=?, checkin_count=? WHERE host_id=? AND payload_id=?`,
				link.CampaignID, link.TargetID, link.TargetLabel, link.LastSeenAt, link.CheckinCount, id, link.PayloadID); err != nil {
				return err
			}
			outLink = link
		}
		return nil
	})
	return outHost, outLink, err
}

func preferNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (s *Store) SetRunHost(ctx context.Context, runID, hostID string) error {
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "update run host", `UPDATE payload_runs SET host_id=? WHERE id=? AND host_id=''`, hostID, runID); err != nil {
			return err
		}
		return execOp(txCtx, exec, "backfill evidence host", `UPDATE beacon_evidence SET host_id=? WHERE run_id=? AND host_id=''`, hostID, runID)
	})
	return wrapErr("set run host", err)
}

func (s *Store) InsertObservation(ctx context.Context, o agent.Observation) (agent.Observation, error) {
	if err := ensureID(&o.ID); err != nil {
		return o, err
	}
	now := doctime.Now()
	if !o.CapturedAt.Valid() {
		o.CapturedAt = now
	}
	o.CreatedAt = now
	return execRet(ctx, s.executor(ctx), o, "insert observation",
		`INSERT INTO payload_observations (id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.ID, o.RunID, o.PayloadID, o.HostID, o.Instance, o.ModuleType, o.SchemaVersion, o.DataJSON, o.CapturedAt, o.CreatedAt)
}

func scanObservation(r rowScanner) (agent.Observation, error) {
	var o agent.Observation
	err := r.Scan(&o.ID, &o.RunID, &o.PayloadID, &o.HostID, &o.Instance, &o.ModuleType, &o.SchemaVersion, &o.DataJSON, &o.CapturedAt, &o.CreatedAt)
	return o, err
}

func (s *Store) ListObservationsByPayload(ctx context.Context, payloadID string) ([]agent.Observation, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at FROM payload_observations WHERE payload_id=? ORDER BY created_at DESC, rowid DESC`, []any{payloadID}, scanObservation)
}

func (s *Store) ListObservationsByHost(ctx context.Context, hostID string, limit int) ([]agent.Observation, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	return queryAll(ctx, s.reader(ctx), `SELECT id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at FROM payload_observations WHERE host_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?`, []any{hostID, limit}, scanObservation)
}

func (s *Store) InsertEvidence(ctx context.Context, e agent.Evidence) (agent.Evidence, error) {
	if err := ensureID(&e.ID); err != nil {
		return e, err
	}
	now := doctime.Now()
	if !e.ReceivedAt.Valid() {
		e.ReceivedAt = now
	}
	e.CreatedAt = now
	return execRet(ctx, s.executor(ctx), e, "insert evidence",
		`INSERT INTO beacon_evidence (id, payload_id, run_id, host_id, category, name, storage_name, content_type, size_bytes, sha256, received_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.PayloadID, e.RunID, e.HostID, e.Category, e.Name, e.StorageName, e.ContentType, e.SizeBytes, e.SHA256, e.ReceivedAt, e.CreatedAt)
}

func scanEvidence(r rowScanner) (agent.Evidence, error) {
	var e agent.Evidence
	err := r.Scan(&e.ID, &e.PayloadID, &e.RunID, &e.HostID, &e.Category, &e.Name, &e.StorageName, &e.ContentType, &e.SizeBytes, &e.SHA256, &e.ReceivedAt, &e.CreatedAt)
	return e, err
}

func (s *Store) ListEvidenceByPayload(ctx context.Context, payloadID string) ([]agent.Evidence, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT id, payload_id, run_id, host_id, category, name, storage_name, content_type, size_bytes, sha256, received_at, created_at FROM beacon_evidence WHERE payload_id=? ORDER BY received_at DESC, rowid DESC`, []any{payloadID}, scanEvidence)
}

func (s *Store) ListEvidenceByHost(ctx context.Context, hostID string) ([]agent.Evidence, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT id, payload_id, run_id, host_id, category, name, storage_name, content_type, size_bytes, sha256, received_at, created_at FROM beacon_evidence WHERE host_id=? ORDER BY received_at DESC, rowid DESC`, []any{hostID}, scanEvidence)
}

const hostCols = `id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at`

func scanHost(r rowScanner) (agent.Host, error) {
	var h agent.Host
	err := r.Scan(&h.ID, &h.Fingerprint, &h.Hostname, &h.Username, &h.Domain, &h.OSVersion, &h.MACAddresses, &h.InternalIPs, &h.PublicIP, &h.FirstSeenAt, &h.LastSeenAt, &h.CheckinCount, &h.CreatedAt, &h.UpdatedAt)
	return h, err
}

func (s *Store) GetHost(ctx context.Context, id string) (agent.Host, error) {
	h, err := getOne(ctx, s.reader(ctx), `SELECT `+hostCols+` FROM beacon_hosts WHERE id=?`, []any{id}, scanHost)
	if err != nil {
		return h, wrapErr("get host", err)
	}
	return h, nil
}

func (s *Store) ListHosts(ctx context.Context, listenerID, search, activity string, page, pageSize int) ([]agent.Host, int, error) {
	var w whereBuilder
	if search != "" {
		pat := "%" + escapeLike(search) + "%"
		w.add(`(hostname LIKE ? ESCAPE '\' OR username LIKE ? ESCAPE '\' OR domain LIKE ? ESCAPE '\' OR os_version LIKE ? ESCAPE '\' OR mac_addresses LIKE ? ESCAPE '\' OR internal_ips LIKE ? ESCAPE '\' OR public_ip LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM host_payload_links hl WHERE hl.host_id = beacon_hosts.id AND (hl.target_label LIKE ? ESCAPE '\' OR hl.payload_id LIKE ? ESCAPE '\')))`,
			pat, pat, pat, pat, pat, pat, pat, pat, pat)
	}
	if listenerID != "" {
		w.add(`EXISTS (SELECT 1 FROM payload_runs pr WHERE pr.host_id = beacon_hosts.id AND pr.listener_id = ?)`, listenerID)
	}
	switch activity {
	case "active":
		w.add(`last_seen_at >= ?`, doctime.New(doctime.Now().Add(-10*time.Minute)))
	case "offline":
		w.add(`last_seen_at >= ? AND last_seen_at < ?`, doctime.New(doctime.Now().Add(-24*time.Hour)), doctime.New(doctime.Now().Add(-10*time.Minute)))
	case "history":
		w.add(`last_seen_at < ?`, doctime.New(doctime.Now().Add(-24*time.Hour)))
	}
	where := w.sql()
	return listPage(ctx, s.reader(ctx), `SELECT COUNT(*) FROM beacon_hosts`+where,
		`SELECT `+hostCols+` FROM beacon_hosts`+where+` ORDER BY last_seen_at DESC, rowid DESC`, w.args, page, pageSize, scanHost)
}

func (s *Store) ListHostPayloadLinks(ctx context.Context, hostID string) ([]agent.HostPayloadLink, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT hl.host_id, hl.payload_id, hl.campaign_id, hl.target_id, hl.target_label, COALESCE(ip.status,''), hl.first_seen_at, hl.last_seen_at, hl.checkin_count FROM host_payload_links hl LEFT JOIN issued_payloads ip ON ip.payload_id = hl.payload_id WHERE hl.host_id=? ORDER BY hl.last_seen_at DESC`, []any{hostID}, func(r rowScanner) (agent.HostPayloadLink, error) {
		var l agent.HostPayloadLink
		err := r.Scan(&l.HostID, &l.PayloadID, &l.CampaignID, &l.TargetID, &l.TargetLabel, &l.PayloadStatus, &l.FirstSeenAt, &l.LastSeenAt, &l.CheckinCount)
		return l, err
	})
}

func (s *Store) ListRunsByPayload(ctx context.Context, payloadID string) ([]agent.PayloadRun, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at FROM payload_runs WHERE payload_id=? ORDER BY received_at DESC, rowid DESC`, []any{payloadID}, func(r rowScanner) (agent.PayloadRun, error) {
		var p agent.PayloadRun
		err := r.Scan(&p.ID, &p.PayloadID, &p.ListenerID, &p.HostID, &p.SessionID, &p.SourceIP, &p.ClientVersion, &p.StartedAt, &p.ReceivedAt, &p.CreatedAt)
		return p, err
	})
}

func (s *Store) ListRunsByHost(ctx context.Context, hostID string, limit int) ([]agent.PayloadRun, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	return queryAll(ctx, s.reader(ctx), `SELECT id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at FROM payload_runs WHERE host_id=? ORDER BY received_at DESC, rowid DESC LIMIT ?`, []any{hostID, limit}, func(r rowScanner) (agent.PayloadRun, error) {
		var p agent.PayloadRun
		err := r.Scan(&p.ID, &p.PayloadID, &p.ListenerID, &p.HostID, &p.SessionID, &p.SourceIP, &p.ClientVersion, &p.StartedAt, &p.ReceivedAt, &p.CreatedAt)
		return p, err
	})
}

// PruneOldestEvidenceByPayload deletes the oldest DB evidence rows when the
// count for (payloadID, category) exceeds maxFiles, keeping the newest keep
// rows. It returns storage names removed from DB and storage names still kept.
func (s *Store) PruneOldestEvidenceByPayload(ctx context.Context, payloadID, category string, maxFiles, keep int) ([]string, []string, error) {
	if maxFiles <= 0 || keep < 0 || keep > maxFiles {
		return nil, nil, nil
	}
	type evRow struct {
		id      string
		storage string
	}
	var removed, kept []string
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		rows, err := queryAll(txCtx, exec,
			`SELECT id, storage_name FROM beacon_evidence WHERE payload_id=? AND category=? ORDER BY received_at DESC, rowid DESC`,
			[]any{payloadID, category}, func(r rowScanner) (evRow, error) {
				var x evRow
				return x, r.Scan(&x.id, &x.storage)
			})
		if err != nil {
			return err
		}
		if len(rows) <= maxFiles {
			kept = make([]string, len(rows))
			for i, r := range rows {
				kept[i] = r.storage
			}
			return nil
		}
		kept = make([]string, keep)
		for i := 0; i < keep; i++ {
			kept[i] = rows[i].storage
		}
		dropIDs := make([]string, 0, len(rows)-keep)
		removed = make([]string, 0, len(rows)-keep)
		for _, r := range rows[keep:] {
			dropIDs = append(dropIDs, r.id)
			removed = append(removed, r.storage)
		}
		return chunkStrings(dropIDs, 400, func(chunk []string) error {
			return execOp(txCtx, exec, "prune oldest evidence",
				`DELETE FROM beacon_evidence WHERE id IN (`+placeholders(len(chunk))+`)`,
				toAnySlice(chunk)...)
		})
	})
	if err != nil {
		return nil, nil, wrapErr("prune evidence", err)
	}
	return removed, kept, nil
}

func (s *Store) GetEvidence(ctx context.Context, id string) (agent.Evidence, error) {
	e, err := getOne(ctx, s.reader(ctx), `SELECT id, payload_id, run_id, host_id, category, name, storage_name, content_type, size_bytes, sha256, received_at, created_at FROM beacon_evidence WHERE id=?`, []any{id}, scanEvidence)
	if err != nil {
		return e, wrapErr("get evidence", err)
	}
	return e, nil
}

func (s *Store) RebindHost(ctx context.Context, fromHostID, toHostID, payloadID string) error {
	if fromHostID == "" || toHostID == "" || fromHostID == toHostID {
		return nil
	}
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "rebind runs", `UPDATE payload_runs SET host_id=? WHERE host_id=? AND payload_id=?`, toHostID, fromHostID, payloadID); err != nil {
			return err
		}
		if err := execOp(txCtx, exec, "rebind observations", `UPDATE payload_observations SET host_id=? WHERE host_id=? AND payload_id=?`, toHostID, fromHostID, payloadID); err != nil {
			return err
		}
		if err := execOp(txCtx, exec, "rebind evidence", `UPDATE beacon_evidence SET host_id=? WHERE host_id=? AND payload_id=?`, toHostID, fromHostID, payloadID); err != nil {
			return err
		}
		if err := execOp(txCtx, exec, "delete old link", `DELETE FROM host_payload_links WHERE host_id=? AND payload_id=?`, fromHostID, payloadID); err != nil {
			return err
		}
		n, err := queryCount(txCtx, exec, `SELECT COUNT(*) FROM host_payload_links WHERE host_id=?`, fromHostID)
		if err != nil {
			return err
		}
		if n == 0 {
			return execOp(txCtx, exec, "delete placeholder host", `DELETE FROM beacon_hosts WHERE id=?`, fromHostID)
		}
		return nil
	})
}

func (s *Store) DeleteHost(ctx context.Context, id string) error {
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "clear run host", `UPDATE payload_runs SET host_id='' WHERE host_id=?`, id); err != nil {
			return err
		}
		if err := execOp(txCtx, exec, "delete host observations", `DELETE FROM payload_observations WHERE host_id=?`, id); err != nil {
			return err
		}
		if err := execOp(txCtx, exec, "delete host evidence", `DELETE FROM beacon_evidence WHERE host_id=?`, id); err != nil {
			return err
		}
		if err := execOp(txCtx, exec, "delete host links", `DELETE FROM host_payload_links WHERE host_id=?`, id); err != nil {
			return err
		}
		return wrapErr("delete host", deleteByID(txCtx, exec, "beacon_hosts", id))
	})
}

func (s *Store) SearchAgentProfiles(ctx context.Context, search string, limit int) ([]agent.AgentProfile, error) {
	return searchLike(ctx, s.reader(ctx), "agent_profiles", agentProfileCols, "updated_at DESC, rowid DESC", search, []string{"name", "description", "arch"}, limit, scanAgentProfile)
}

func (s *Store) SearchDeliveryProfiles(ctx context.Context, search string, limit int) ([]agent.DeliveryProfile, error) {
	return searchLike(ctx, s.reader(ctx), "delivery_profiles", deliveryProfileCols, "updated_at DESC, rowid DESC", search, []string{"name", "description"}, limit, scanDeliveryProfile)
}

func (s *Store) SearchBuildRecipes(ctx context.Context, search string, limit int) ([]agent.BuildRecipe, error) {
	return searchLike(ctx, s.reader(ctx), "build_recipes", recipeCols, "updated_at DESC, rowid DESC", search, []string{"name", "description", "callback_host", "output_name"}, limit, scanRecipe)
}

func (s *Store) SearchHosts(ctx context.Context, search string, limit int) ([]agent.Host, error) {
	return searchLike(ctx, s.reader(ctx), "beacon_hosts", hostCols, "last_seen_at DESC, rowid DESC", search, []string{"hostname", "username", "domain", "os_version", "mac_addresses", "internal_ips", "public_ip"}, limit, scanHost)
}
