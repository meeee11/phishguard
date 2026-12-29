package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
)

// ---- Listeners ----

const listenerCols = `id, name, bind_addr, callback_host, port, COALESCE(codec_mode,'auto'), status, started_at, created_at, updated_at`

func scanListener(r rowScanner) (model.Listener, error) {
	var l model.Listener
	err := r.Scan(&l.ID, &l.Name, &l.BindAddr, &l.CallbackHost, &l.Port, &l.CodecMode, &l.Status, &l.StartedAt, &l.CreatedAt, &l.UpdatedAt)
	return l, err
}

func (s *Store) ListListeners(ctx context.Context, search string, page, pageSize int) ([]model.Listener, int, error) {
	return listLikePage(ctx, s.reader(ctx), "beacon_listeners", listenerCols, "updated_at DESC, rowid DESC", strings.TrimSpace(search), []string{"name", "callback_host", "bind_addr"}, page, pageSize, scanListener)
}

func (s *Store) SearchBeaconListeners(ctx context.Context, search string, limit int) ([]model.Listener, error) {
	return searchLike(ctx, s.reader(ctx), "beacon_listeners", listenerCols, "updated_at DESC, rowid DESC", search, []string{"name", "callback_host"}, limit, scanListener)
}

func (s *Store) GetListener(ctx context.Context, id string) (model.Listener, error) {
	l, err := getOne(ctx, s.reader(ctx), `SELECT `+listenerCols+` FROM beacon_listeners WHERE id = ?`, []any{id}, scanListener)
	if err != nil {
		return l, wrapErr("get listener", err)
	}
	return l, nil
}

func (s *Store) CreateListener(ctx context.Context, l model.Listener) (model.Listener, error) {
	if err := ensureID(&l.ID); err != nil {
		return l, err
	}
	if strings.TrimSpace(l.CodecMode) == "" {
		l.CodecMode = "auto"
	}
	if l.Status == "" {
		l.Status = model.ListenerStopped
	}
	if l.BindAddr == "" {
		l.BindAddr = "0.0.0.0"
	}
	now := doctime.Now()
	l.CreatedAt, l.UpdatedAt = now, now
	return execRet(ctx, s.executor(ctx), l, "create listener",
		`INSERT INTO beacon_listeners (id, name, bind_addr, callback_host, port, codec_mode, status, started_at, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.ID, l.Name, l.BindAddr, l.CallbackHost, l.Port, l.CodecMode, l.Status, l.StartedAt, l.CreatedAt, l.UpdatedAt)
}

func (s *Store) UpdateListener(ctx context.Context, l model.Listener) (model.Listener, error) {
	if strings.TrimSpace(l.CodecMode) == "" {
		l.CodecMode = "auto"
	}
	l.UpdatedAt = doctime.Now()
	err := execMustAffect(ctx, s.executor(ctx),
		`UPDATE beacon_listeners SET name=?, bind_addr=?, callback_host=?, port=?, codec_mode=?, updated_at=? WHERE id=?`,
		l.Name, l.BindAddr, l.CallbackHost, l.Port, l.CodecMode, l.UpdatedAt, l.ID)
	if err != nil {
		return model.Listener{}, wrapErr("update listener", err)
	}
	return l, nil
}

func (s *Store) DeleteListener(ctx context.Context, id string) error {
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		rows, err := queryAll(txCtx, exec, `SELECT endpoint_json FROM build_recipes`, nil, func(r rowScanner) (string, error) {
			var raw string
			return raw, r.Scan(&raw)
		})
		if err != nil {
			return wrapErr("check listener usage", err)
		}
		for _, raw := range rows {
			var ep struct {
				Endpoint model.EndpointBinding `json:"endpoint"`
			}
			if json.Unmarshal([]byte(raw), &ep) == nil && ep.Endpoint.ListenerID == id {
				return store.ErrListenerInUse
			}
			var direct model.EndpointBinding
			if json.Unmarshal([]byte(raw), &direct) == nil && direct.ListenerID == id {
				return store.ErrListenerInUse
			}
		}
		return wrapErr("delete listener", deleteByID(txCtx, exec, "beacon_listeners", id))
	})
}

func (s *Store) SetListenerStatus(ctx context.Context, id, status string) error {
	if status != model.ListenerRunning && status != model.ListenerStopped {
		return fmt.Errorf("invalid listener status %q", status)
	}
	now := doctime.Now()
	var started any
	if status == model.ListenerRunning {
		started = now
	}
	return wrapErr("set listener status", execMustAffect(ctx, s.executor(ctx),
		`UPDATE beacon_listeners SET status=?, started_at=COALESCE(?, started_at), updated_at=? WHERE id=?`, status, started, now, id))
}

func (s *Store) ListRunningListeners(ctx context.Context) ([]model.Listener, error) {
	return queryAll(ctx, s.reader(ctx), `SELECT `+listenerCols+` FROM beacon_listeners WHERE status = 'running' ORDER BY created_at ASC`, nil, scanListener)
}

// ---- Profiles (unified revisioned resources) ----

func profileTable(kind string) (string, error) {
	switch kind {
	case model.KindBehavior:
		return "behavior_profiles", nil
	case model.KindTransport:
		return "transport_profiles", nil
	case model.KindPackaging:
		return "packaging_profiles", nil
	}
	return "", fmt.Errorf("unknown profile kind %q", kind)
}

func profileSelectCols(kind string) string {
	if kind == model.KindTransport {
		return `id, name, description, revision, schema_version, COALESCE(builtin,0), config_json, created_at, updated_at`
	}
	return `id, name, description, revision, schema_version, 0 AS builtin, config_json, created_at, updated_at`
}

func scanProfile(kind string) func(rowScanner) (model.ProfileRecord, error) {
	return func(r rowScanner) (model.ProfileRecord, error) {
		var p model.ProfileRecord
		var builtin int
		err := r.Scan(&p.ID, &p.Name, &p.Description, &p.Revision, &p.SchemaVersion, &builtin, &p.ConfigJSON, &p.CreatedAt, &p.UpdatedAt)
		p.Kind = kind
		p.Builtin = builtin != 0
		if len(p.ConfigJSON) > 0 {
			p.Config = json.RawMessage(p.ConfigJSON)
		}
		return p, err
	}
}

func (s *Store) ListProfiles(ctx context.Context, kind, search string, page, pageSize int) ([]model.ProfileRecord, int, error) {
	table, err := profileTable(kind)
	if err != nil {
		return nil, 0, err
	}
	return listLikePage(ctx, s.reader(ctx), table, profileSelectCols(kind), "updated_at DESC, rowid DESC", strings.TrimSpace(search), []string{"name", "description"}, page, pageSize, scanProfile(kind))
}

func (s *Store) GetProfile(ctx context.Context, kind, id string) (model.ProfileRecord, error) {
	table, err := profileTable(kind)
	if err != nil {
		return model.ProfileRecord{}, err
	}
	p, err := getOne(ctx, s.reader(ctx), `SELECT `+profileSelectCols(kind)+` FROM `+table+` WHERE id = ?`, []any{id}, scanProfile(kind))
	if err != nil {
		return p, wrapErr("get profile", err)
	}
	return p, nil
}

func (s *Store) GetProfileRevision(ctx context.Context, kind, id string, revision int) (model.ProfileRecord, error) {
	table, err := profileTable(kind)
	if err != nil {
		return model.ProfileRecord{}, err
	}
	q := `SELECT p.id, r.name, r.description, r.revision, p.schema_version, `
	if kind == model.KindTransport {
		q += `COALESCE(p.builtin,0),`
	} else {
		q += `0,`
	}
	q += ` r.config_json, p.created_at, r.created_at FROM ` + table + ` p JOIN resource_revisions r ON r.kind = ? AND r.resource_id = p.id AND r.revision = ? WHERE p.id = ?`
	p, err := getOne(ctx, s.reader(ctx), q, []any{kind, revision, id}, scanProfile(kind))
	if err != nil {
		return p, wrapErr("get profile revision", err)
	}
	return p, nil
}

func (s *Store) CreateProfile(ctx context.Context, kind string, rec model.ProfileRecord, note, createdBy string) (model.ProfileRecord, error) {
	table, err := profileTable(kind)
	if err != nil {
		return rec, err
	}
	if err := ensureID(&rec.ID); err != nil {
		return rec, err
	}
	if rec.SchemaVersion == 0 {
		rec.SchemaVersion = model.SchemaVersion
	}
	rec.Kind = kind
	rec.Revision = 1
	now := doctime.Now()
	rec.CreatedAt, rec.UpdatedAt = now, now
	cfg := strings.TrimSpace(rec.ConfigJSON)
	if cfg == "" {
		cfg = "{}"
	}
	sum := sha256.Sum256([]byte(cfg))
	builtin := 0
	if kind == model.KindTransport && rec.Builtin {
		builtin = 1
	}
	err = s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if kind == model.KindTransport {
			if err := execOp(txCtx, exec, "create profile", `INSERT INTO transport_profiles (id, name, description, revision, schema_version, builtin, config_json, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?)`,
				rec.ID, rec.Name, rec.Description, rec.SchemaVersion, builtin, cfg, now, now); err != nil {
				return err
			}
		} else {
			if err := execOp(txCtx, exec, "create profile", `INSERT INTO `+table+` (id, name, description, revision, schema_version, config_json, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?, ?, ?)`,
				rec.ID, rec.Name, rec.Description, rec.SchemaVersion, cfg, now, now); err != nil {
				return err
			}
		}
		return execOp(txCtx, exec, "snapshot profile revision",
			`INSERT INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, 1, ?, ?, ?, ?, ?, ?, ?)`,
			kind, rec.ID, rec.Name, rec.Description, hex.EncodeToString(sum[:]), cfg, note, createdBy, now)
	})
	if err != nil {
		return rec, wrapErr("create profile", err)
	}
	rec.ConfigJSON = cfg
	rec.Config = json.RawMessage(cfg)
	return rec, nil
}

func (s *Store) UpdateProfile(ctx context.Context, kind string, rec model.ProfileRecord, expectedRevision int, note, createdBy string) (model.ProfileRecord, error) {
	table, err := profileTable(kind)
	if err != nil {
		return rec, err
	}
	cfg := strings.TrimSpace(rec.ConfigJSON)
	if cfg == "" {
		cfg = "{}"
	}
	now := doctime.Now()
	err = s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var curRev, builtin int
		var scanErr error
		if kind == model.KindTransport {
			scanErr = exec.QueryRowContext(txCtx, `SELECT revision, builtin FROM `+table+` WHERE id = ?`, rec.ID).Scan(&curRev, &builtin)
		} else {
			scanErr = exec.QueryRowContext(txCtx, `SELECT revision FROM `+table+` WHERE id = ?`, rec.ID).Scan(&curRev)
		}
		if scanErr != nil {
			if errors.Is(scanErr, sql.ErrNoRows) {
				return ErrNotFound
			}
			return scanErr
		}
		if kind == model.KindTransport && builtin != 0 {
			return fmt.Errorf("builtin transport preset is read-only")
		}
		if expectedRevision > 0 && expectedRevision != curRev {
			return store.ErrRevisionConflict
		}
		next := curRev + 1
		var res sql.Result
		if kind == model.KindTransport {
			res, err = exec.ExecContext(txCtx, `UPDATE transport_profiles SET name=?, description=?, revision=?, schema_version=?, config_json=?, updated_at=? WHERE id=? AND revision=?`,
				rec.Name, rec.Description, next, rec.SchemaVersion, cfg, now, rec.ID, curRev)
		} else {
			res, err = exec.ExecContext(txCtx, `UPDATE `+table+` SET name=?, description=?, revision=?, schema_version=?, config_json=?, updated_at=? WHERE id=? AND revision=?`,
				rec.Name, rec.Description, next, rec.SchemaVersion, cfg, now, rec.ID, curRev)
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ErrRevisionConflict
		}
		sum := sha256.Sum256([]byte(cfg))
		if err := execOp(txCtx, exec, "snapshot profile revision",
			`INSERT INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			kind, rec.ID, next, rec.Name, rec.Description, hex.EncodeToString(sum[:]), cfg, note, createdBy, now); err != nil {
			return err
		}
		rec.Revision = next
		rec.UpdatedAt = now
		rec.ConfigJSON = cfg
		rec.Config = json.RawMessage(cfg)
		return nil
	})
	if err != nil {
		return rec, wrapErr("update profile", err)
	}
	return rec, nil
}

func (s *Store) DeleteProfile(ctx context.Context, kind, id string) error {
	table, err := profileTable(kind)
	if err != nil {
		return err
	}
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if kind == model.KindTransport {
			p, err := getOne(txCtx, exec, `SELECT `+profileSelectCols(kind)+` FROM `+table+` WHERE id = ?`, []any{id}, scanProfile(kind))
			if err != nil {
				return wrapErr("get profile", err)
			}
			if p.Builtin {
				return fmt.Errorf("builtin transport preset cannot be deleted")
			}
		}
		// Refuse deletion when any recipe references this resource.
		rawRefs, err := queryStrings(txCtx, exec, `SELECT refs_json FROM build_recipes`)
		if err != nil {
			return wrapErr("check profile usage", err)
		}
		for _, raw := range rawRefs {
			var refs model.RecipeRefs
			if json.Unmarshal([]byte(raw), &refs) != nil {
				continue
			}
			var ref *model.ResourceRef
			switch kind {
			case model.KindBehavior:
				ref = &refs.Behavior
			case model.KindTransport:
				ref = refs.Transport
			case model.KindPackaging:
				ref = &refs.Packaging
			}
			if ref != nil && ref.ID == id {
				if kind == model.KindBehavior {
					return store.ErrAgentProfileInUse
				}
				if kind == model.KindPackaging {
					return store.ErrDeliveryProfileInUse
				}
				return store.ErrProfileInUse
			}
		}
		if err := deleteByID(txCtx, exec, table, id); err != nil {
			return err
		}
		return execOp(txCtx, exec, "delete profile revisions", `DELETE FROM resource_revisions WHERE kind=? AND resource_id=?`, kind, id)
	})
}

func (s *Store) ListRevisions(ctx context.Context, kind, id string, page, pageSize int) ([]model.ResourceRevision, int, error) {
	if !model.ValidKind(kind) {
		return nil, 0, fmt.Errorf("unknown resource kind %q", kind)
	}
	scan := func(r rowScanner) (model.ResourceRevision, error) {
		var rev model.ResourceRevision
		err := r.Scan(&rev.Kind, &rev.ResourceID, &rev.Revision, &rev.Name, &rev.Description, &rev.ContentSHA256, &rev.ConfigJSON, &rev.Note, &rev.CreatedBy, &rev.CreatedAt)
		if len(rev.ConfigJSON) > 0 {
			rev.Config = json.RawMessage(rev.ConfigJSON)
		}
		return rev, err
	}
	return listPage(ctx, s.reader(ctx),
		`SELECT COUNT(*) FROM resource_revisions WHERE kind=? AND resource_id=?`,
		`SELECT kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at FROM resource_revisions WHERE kind=? AND resource_id=? ORDER BY revision DESC`,
		[]any{kind, id}, page, pageSize, scan)
}

func (s *Store) GetRevision(ctx context.Context, kind, id string, revision int) (model.ResourceRevision, error) {
	scan := func(r rowScanner) (model.ResourceRevision, error) {
		var rev model.ResourceRevision
		err := r.Scan(&rev.Kind, &rev.ResourceID, &rev.Revision, &rev.Name, &rev.Description, &rev.ContentSHA256, &rev.ConfigJSON, &rev.Note, &rev.CreatedBy, &rev.CreatedAt)
		if len(rev.ConfigJSON) > 0 {
			rev.Config = json.RawMessage(rev.ConfigJSON)
		}
		return rev, err
	}
	rev, err := getOne(ctx, s.reader(ctx),
		`SELECT kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at FROM resource_revisions WHERE kind=? AND resource_id=? AND revision=?`,
		[]any{kind, id, revision}, scan)
	if err != nil {
		return rev, wrapErr("get revision", err)
	}
	return rev, nil
}

func (s *Store) RestoreProfile(ctx context.Context, kind, id string, revision int, note, createdBy string) (model.ProfileRecord, error) {
	if kind == model.KindTransport {
		p, err := s.GetProfile(ctx, kind, id)
		if err != nil {
			return p, err
		}
		if p.Builtin {
			return p, fmt.Errorf("builtin transport preset is read-only")
		}
	}
	rev, err := s.GetRevision(ctx, kind, id, revision)
	if err != nil {
		return model.ProfileRecord{}, err
	}
	cur, err := s.GetProfile(ctx, kind, id)
	if err != nil {
		return model.ProfileRecord{}, err
	}
	note = strings.TrimSpace(note)
	if note == "" {
		note = fmt.Sprintf("restore from r%d", revision)
	}
	cur.Name, cur.Description, cur.ConfigJSON = rev.Name, rev.Description, rev.ConfigJSON
	return s.UpdateProfile(ctx, kind, cur, cur.Revision, note, createdBy)
}

// ---- Recipes ----

const recipeCols = `id, name, description, revision, arch, refs_json, endpoint_json, output_name, created_at, updated_at`

func scanRecipe(r rowScanner) (model.BuildRecipe, error) {
	var b model.BuildRecipe
	var refsJSON, endpointJSON string
	err := r.Scan(&b.ID, &b.Name, &b.Description, &b.Revision, &b.Arch, &refsJSON, &endpointJSON, &b.OutputName, &b.CreatedAt, &b.UpdatedAt)
	if refsJSON != "" {
		_ = json.Unmarshal([]byte(refsJSON), &b.Refs)
	}
	if endpointJSON != "" {
		_ = json.Unmarshal([]byte(endpointJSON), &b.Endpoint)
	}
	return b, err
}

func (s *Store) ListRecipes(ctx context.Context, search string, page, pageSize int) ([]model.BuildRecipe, int, error) {
	return listLikePage(ctx, s.reader(ctx), "build_recipes", recipeCols, "updated_at DESC, rowid DESC", strings.TrimSpace(search), []string{"name", "description", "output_name"}, page, pageSize, scanRecipe)
}

func (s *Store) SearchBuildRecipes(ctx context.Context, search string, limit int) ([]model.BuildRecipe, error) {
	return searchLike(ctx, s.reader(ctx), "build_recipes", recipeCols, "updated_at DESC, rowid DESC", search, []string{"name", "description", "output_name"}, limit, scanRecipe)
}

func (s *Store) GetRecipe(ctx context.Context, id string) (model.BuildRecipe, error) {
	b, err := getOne(ctx, s.reader(ctx), `SELECT `+recipeCols+` FROM build_recipes WHERE id = ?`, []any{id}, scanRecipe)
	if err != nil {
		return b, wrapErr("get recipe", err)
	}
	return b, nil
}

func (s *Store) GetRecipeRevision(ctx context.Context, id string, revision int) (model.BuildRecipe, error) {
	rev, err := s.GetRevision(ctx, model.KindRecipe, id, revision)
	if err != nil {
		return model.BuildRecipe{}, err
	}
	var b model.BuildRecipe
	if err := json.Unmarshal([]byte(rev.ConfigJSON), &b); err != nil {
		return b, fmt.Errorf("decode recipe revision: %w", err)
	}
	return b, nil
}

func (s *Store) CreateRecipe(ctx context.Context, b model.BuildRecipe, note, createdBy string) (model.BuildRecipe, error) {
	if err := ensureID(&b.ID); err != nil {
		return b, err
	}
	b.Revision = 1
	now := doctime.Now()
	b.CreatedAt, b.UpdatedAt = now, now
	refsJSON, _ := json.Marshal(b.Refs)
	endpointJSON, _ := json.Marshal(b.Endpoint)
	if b.OutputName == "" {
		b.OutputName = "agent.exe"
	}
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "create recipe",
			`INSERT INTO build_recipes (`+recipeCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			b.ID, b.Name, b.Description, b.Revision, b.Arch, string(refsJSON), string(endpointJSON), b.OutputName, b.CreatedAt, b.UpdatedAt); err != nil {
			return err
		}
		snap, _ := json.Marshal(b)
		sum := sha256.Sum256(snap)
		return execOp(txCtx, exec, "snapshot recipe revision",
			`INSERT INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			model.KindRecipe, b.ID, b.Revision, b.Name, b.Description, hex.EncodeToString(sum[:]), string(snap), note, createdBy, now)
	})
	if err != nil {
		return b, wrapErr("create recipe", err)
	}
	return b, nil
}

func (s *Store) UpdateRecipe(ctx context.Context, b model.BuildRecipe, expectedRevision int, note, createdBy string) (model.BuildRecipe, error) {
	now := doctime.Now()
	err := s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		var curRev int
		if err := exec.QueryRowContext(txCtx, `SELECT revision FROM build_recipes WHERE id=?`, b.ID).Scan(&curRev); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if expectedRevision > 0 && expectedRevision != curRev {
			return store.ErrRevisionConflict
		}
		next := curRev + 1
		refsJSON, _ := json.Marshal(b.Refs)
		endpointJSON, _ := json.Marshal(b.Endpoint)
		res, err := exec.ExecContext(txCtx, `UPDATE build_recipes SET name=?, description=?, revision=?, arch=?, refs_json=?, endpoint_json=?, output_name=?, updated_at=? WHERE id=? AND revision=?`,
			b.Name, b.Description, next, b.Arch, string(refsJSON), string(endpointJSON), b.OutputName, now, b.ID, curRev)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return store.ErrRevisionConflict
		}
		b.Revision = next
		b.UpdatedAt = now
		snap, _ := json.Marshal(b)
		sum := sha256.Sum256(snap)
		return execOp(txCtx, exec, "snapshot recipe revision",
			`INSERT INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			model.KindRecipe, b.ID, next, b.Name, b.Description, hex.EncodeToString(sum[:]), string(snap), note, createdBy, now)
	})
	if err != nil {
		return b, wrapErr("update recipe", err)
	}
	return b, nil
}

func (s *Store) DeleteRecipe(ctx context.Context, id string) error {
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		n, err := queryCount(txCtx, exec, `SELECT COUNT(*) FROM campaigns WHERE build_recipe_id = ?`, id)
		if err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w (%d campaign(s))", store.ErrBuildRecipeInUse, n)
		}
		if err := deleteByID(txCtx, exec, "build_recipes", id); err != nil {
			return err
		}
		return execOp(txCtx, exec, "delete recipe revisions", `DELETE FROM resource_revisions WHERE kind=? AND resource_id=?`, model.KindRecipe, id)
	})
}

// ---- Builds / issued payloads ----

const buildRecordCols = `id, recipe_id, recipe_revision, arch, build_kind, refs_json, endpoint_json, campaign_id, target_id, target_label, payload_id, result, error_message, duration_ms, hit_tier, stage_timings_json, snapshot_json, output_kind, artifact_filename, artifact_sha256, manifest_json, created_at`

func scanBuildRecord(r rowScanner) (model.BuildRecord, error) {
	var b model.BuildRecord
	err := r.Scan(&b.ID, &b.RecipeID, &b.RecipeRevision, &b.Arch, &b.BuildKind, &b.RefsJSON, &b.EndpointJSON, &b.CampaignID, &b.TargetID, &b.TargetLabel, &b.PayloadID, &b.Result, &b.ErrorMessage, &b.DurationMs, &b.HitTier, &b.StageTimingsJSON, &b.SnapshotJSON, &b.OutputKind, &b.ArtifactFilename, &b.ArtifactSHA256, &b.ManifestJSON, &b.CreatedAt)
	return b, err
}

func insertBuildRecord(ctx context.Context, exec sqlExecutor, b *model.BuildRecord) error {
	if err := ensureID(&b.ID); err != nil {
		return err
	}
	if b.Result == "" {
		b.Result = "success"
	}
	if !b.CreatedAt.Valid() {
		b.CreatedAt = doctime.Now()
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
	if b.RefsJSON == "" {
		b.RefsJSON = "{}"
	}
	if b.EndpointJSON == "" {
		b.EndpointJSON = "{}"
	}
	if b.Arch == "" {
		b.Arch = "x64"
	}
	return execOp(ctx, exec, "save build record",
		`INSERT INTO build_records (`+buildRecordCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.RecipeID, b.RecipeRevision, b.Arch, b.BuildKind, b.RefsJSON, b.EndpointJSON, b.CampaignID, b.TargetID, b.TargetLabel, b.PayloadID, b.Result, b.ErrorMessage, b.DurationMs, b.HitTier, b.StageTimingsJSON, b.SnapshotJSON, b.OutputKind, b.ArtifactFilename, b.ArtifactSHA256, b.ManifestJSON, b.CreatedAt)
}

func (s *Store) SaveBuildRecord(ctx context.Context, b model.BuildRecord) (model.BuildRecord, error) {
	err := insertBuildRecord(ctx, s.executor(ctx), &b)
	if err != nil {
		return b, wrapErr("save build record", err)
	}
	return b, nil
}

func (s *Store) GetBuildRecord(ctx context.Context, id string) (model.BuildRecord, error) {
	b, err := getOne(ctx, s.reader(ctx), `SELECT `+buildRecordCols+` FROM build_records WHERE id = ?`, []any{id}, scanBuildRecord)
	if err != nil {
		return b, wrapErr("get build record", err)
	}
	return b, nil
}

func (s *Store) ListBuildRecords(ctx context.Context, recipeID, result, buildKind string, page, pageSize int) ([]model.BuildRecord, int, error) {
	var w whereBuilder
	w.eq("recipe_id", recipeID)
	w.eq("result", result)
	w.eq("build_kind", buildKind)
	where := w.sql()
	return listPage(ctx, s.reader(ctx),
		`SELECT COUNT(*) FROM build_records`+where,
		`SELECT `+buildRecordCols+` FROM build_records`+where+` ORDER BY created_at DESC, rowid DESC`,
		w.args, page, pageSize, scanBuildRecord)
}

const issuedCols = `payload_id, build_id, recipe_id, campaign_id, target_id, target_label, source, key_id, output_kind, artifact_filename, artifact_sha256, manifest_json, behavior_snapshot_json, transport_snapshot_json, packaging_snapshot_json, recipe_snapshot_json, artifact_password, status, revoked_at, expires_at, created_at`

func scanIssued(r rowScanner) (model.IssuedPayload, error) {
	var p model.IssuedPayload
	err := r.Scan(&p.PayloadID, &p.BuildID, &p.RecipeID, &p.CampaignID, &p.TargetID, &p.TargetLabel, &p.Source, &p.KeyID,
		&p.OutputKind, &p.ArtifactFilename, &p.ArtifactSHA256, &p.ManifestJSON, &p.BehaviorSnapshotJSON, &p.TransportSnapshotJSON,
		&p.PackagingSnapshotJSON, &p.RecipeSnapshotJSON, &p.ArtifactPassword, &p.Status, &p.RevokedAt, &p.ExpiresAt, &p.CreatedAt)
	return p, err
}

func (s *Store) IssuePayload(ctx context.Context, p model.IssuedPayload, b *model.BuildRecord) error {
	if p.PayloadID == "" {
		return fmt.Errorf("issue payload: missing payload_id")
	}
	if p.Status == "" {
		p.Status = model.PayloadActive
	}
	if p.Source == "" {
		p.Source = "manual"
	}
	if p.ManifestJSON == "" {
		p.ManifestJSON = "{}"
	}
	if p.BehaviorSnapshotJSON == "" {
		p.BehaviorSnapshotJSON = "{}"
	}
	if p.TransportSnapshotJSON == "" {
		p.TransportSnapshotJSON = "{}"
	}
	if p.PackagingSnapshotJSON == "" {
		p.PackagingSnapshotJSON = "{}"
	}
	if p.RecipeSnapshotJSON == "" {
		p.RecipeSnapshotJSON = "{}"
	}
	now := doctime.Now()
	if !p.CreatedAt.Valid() {
		p.CreatedAt = now
	}
	return s.RunInTx(ctx, func(txCtx context.Context) error {
		exec := s.executor(txCtx)
		if err := execOp(txCtx, exec, "insert issued payload",
			`INSERT INTO issued_payloads (`+issuedCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.PayloadID, p.BuildID, p.RecipeID, p.CampaignID, p.TargetID, p.TargetLabel, p.Source, p.KeyID,
			p.OutputKind, p.ArtifactFilename, p.ArtifactSHA256, p.ManifestJSON, p.BehaviorSnapshotJSON, p.TransportSnapshotJSON,
			p.PackagingSnapshotJSON, p.RecipeSnapshotJSON, p.ArtifactPassword, p.Status, p.RevokedAt, p.ExpiresAt, p.CreatedAt); err != nil {
			return err
		}
		if b != nil {
			if b.PayloadID == "" {
				b.PayloadID = p.PayloadID
			}
			if b.ID == "" {
				b.ID = p.BuildID
			}
			return insertBuildRecord(txCtx, exec, b)
		}
		return nil
	})
}

func (s *Store) GetIssuedPayload(ctx context.Context, payloadID string) (model.IssuedPayload, error) {
	p, err := getOne(ctx, s.reader(ctx), `SELECT `+issuedCols+` FROM issued_payloads WHERE payload_id = ?`, []any{payloadID}, scanIssued)
	if err != nil {
		return p, wrapErr("get issued payload", err)
	}
	return p, nil
}

func (s *Store) RevokeIssuedPayload(ctx context.Context, payloadID string) error {
	n, err := execAffected(ctx, s.executor(ctx),
		`UPDATE issued_payloads SET status='revoked', revoked_at=? WHERE payload_id=? AND status='active'`, doctime.Now(), payloadID)
	if err != nil {
		return wrapErr("revoke issued payload", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListIssuedPayloads(ctx context.Context, campaignID string, page, pageSize int) ([]model.IssuedPayload, int, error) {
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

// Search compatibility helpers used by global search.
func (s *Store) SearchProfiles(ctx context.Context, kind, search string, limit int) ([]model.ProfileRecord, error) {
	table, err := profileTable(kind)
	if err != nil {
		return nil, err
	}
	return searchLike(ctx, s.reader(ctx), table, profileSelectCols(kind), "updated_at DESC, rowid DESC", search, []string{"name", "description"}, limit, scanProfile(kind))
}

// ---- Custom Runtime Headers ----

const runtimeHeaderCols = `name, description, content, created_at, updated_at`

func scanRuntimeHeader(r rowScanner) (model.RuntimeHeader, error) {
	var h model.RuntimeHeader
	err := r.Scan(&h.Name, &h.Description, &h.Content, &h.CreatedAt, &h.UpdatedAt)
	h.Builtin = false
	return h, err
}

func (s *Store) ListRuntimeHeaders(ctx context.Context) ([]model.RuntimeHeader, error) {
	items, err := queryAll(ctx, s.reader(ctx),
		`SELECT `+runtimeHeaderCols+` FROM runtime_headers ORDER BY LOWER(name) ASC`, nil, scanRuntimeHeader)
	if err != nil {
		return nil, wrapErr("list runtime headers", err)
	}
	if items == nil {
		items = []model.RuntimeHeader{}
	}
	return items, nil
}

func (s *Store) GetRuntimeHeader(ctx context.Context, name string) (model.RuntimeHeader, error) {
	h, err := getOne(ctx, s.reader(ctx),
		`SELECT `+runtimeHeaderCols+` FROM runtime_headers WHERE name = ?`, []any{strings.TrimSpace(name)}, scanRuntimeHeader)
	if err != nil {
		return h, wrapErr("get runtime header", err)
	}
	return h, nil
}

func (s *Store) CreateRuntimeHeader(ctx context.Context, h model.RuntimeHeader) (model.RuntimeHeader, error) {
	if err := model.ValidateCustomHeader(&h); err != nil {
		return model.RuntimeHeader{}, err
	}
	now := doctime.Now()
	h.Builtin = false
	h.CreatedAt, h.UpdatedAt = now, now
	if _, err := s.executor(ctx).ExecContext(ctx,
		`INSERT INTO runtime_headers (`+runtimeHeaderCols+`) VALUES (?, ?, ?, ?, ?)`,
		h.Name, h.Description, h.Content, h.CreatedAt, h.UpdatedAt); err != nil {
		if isUniqueViolation(err) {
			return model.RuntimeHeader{}, ErrHeaderExists
		}
		return model.RuntimeHeader{}, wrapErr("create runtime header", err)
	}
	return h, nil
}

func (s *Store) UpdateRuntimeHeader(ctx context.Context, h model.RuntimeHeader) (model.RuntimeHeader, error) {
	if err := model.ValidateCustomHeader(&h); err != nil {
		return model.RuntimeHeader{}, err
	}
	now := doctime.Now()
	n, err := execAffected(ctx, s.executor(ctx),
		`UPDATE runtime_headers SET description = ?, content = ?, updated_at = ? WHERE name = ?`,
		h.Description, h.Content, now, h.Name)
	if err != nil {
		return model.RuntimeHeader{}, wrapErr("update runtime header", err)
	}
	if n == 0 {
		return model.RuntimeHeader{}, ErrNotFound
	}
	return s.GetRuntimeHeader(ctx, h.Name)
}

func (s *Store) DeleteRuntimeHeader(ctx context.Context, name string) error {
	n, err := execAffected(ctx, s.executor(ctx),
		`DELETE FROM runtime_headers WHERE name = ?`, strings.TrimSpace(name))
	if err != nil {
		return wrapErr("delete runtime header", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Ensure imports used.
var _ = time.Now
