package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"fishtool/internal/doctime"
	"fishtool/internal/logutil"
	"fishtool/internal/payload/model"
)

const v4SchemaSQL = `
CREATE TABLE IF NOT EXISTS behavior_profiles (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  schema_version INTEGER NOT NULL DEFAULT 4,
  config_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS transport_profiles (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  schema_version INTEGER NOT NULL DEFAULT 4,
  builtin INTEGER NOT NULL DEFAULT 0,
  config_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS packaging_profiles (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  schema_version INTEGER NOT NULL DEFAULT 4,
  config_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS resource_revisions (
  kind TEXT NOT NULL,
  resource_id TEXT NOT NULL,
  revision INTEGER NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  content_sha256 TEXT NOT NULL,
  config_json TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  PRIMARY KEY (kind, resource_id, revision));
CREATE INDEX IF NOT EXISTS idx_resource_revisions_resource ON resource_revisions(kind, resource_id, revision DESC);
CREATE TABLE IF NOT EXISTS build_recipes (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  arch TEXT NOT NULL DEFAULT 'x64' CHECK (arch IN ('x64', 'x86')),
  refs_json TEXT NOT NULL DEFAULT '{}',
  endpoint_json TEXT NOT NULL DEFAULT '{}',
  output_name TEXT NOT NULL DEFAULT 'agent.exe',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS build_records (
  id TEXT PRIMARY KEY,
  recipe_id TEXT NOT NULL DEFAULT '',
  recipe_revision INTEGER NOT NULL DEFAULT 0,
  arch TEXT NOT NULL DEFAULT 'x64',
  build_kind TEXT NOT NULL DEFAULT '',
  refs_json TEXT NOT NULL DEFAULT '{}',
  endpoint_json TEXT NOT NULL DEFAULT '{}',
  campaign_id TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  target_label TEXT NOT NULL DEFAULT '',
  payload_id TEXT NOT NULL DEFAULT '',
  result TEXT NOT NULL DEFAULT 'success',
  error_message TEXT NOT NULL DEFAULT '',
  duration_ms INTEGER NOT NULL DEFAULT 0,
  hit_tier TEXT NOT NULL DEFAULT '',
  stage_timings_json TEXT NOT NULL DEFAULT '{}',
  snapshot_json TEXT NOT NULL DEFAULT '{}',
  output_kind TEXT NOT NULL DEFAULT '',
  artifact_filename TEXT NOT NULL DEFAULT '',
  artifact_sha256 TEXT NOT NULL DEFAULT '',
  manifest_json TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_build_records_recipe ON build_records(recipe_id, created_at DESC);
CREATE TABLE IF NOT EXISTS issued_payloads (
  payload_id TEXT PRIMARY KEY,
  build_id TEXT NOT NULL DEFAULT '',
  recipe_id TEXT NOT NULL DEFAULT '',
  campaign_id TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  target_label TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'manual',
  key_id TEXT NOT NULL DEFAULT '',
  output_kind TEXT NOT NULL DEFAULT '',
  artifact_filename TEXT NOT NULL DEFAULT '',
  artifact_sha256 TEXT NOT NULL DEFAULT '',
  manifest_json TEXT NOT NULL DEFAULT '{}',
  behavior_snapshot_json TEXT NOT NULL DEFAULT '{}',
  transport_snapshot_json TEXT NOT NULL DEFAULT '{}',
  packaging_snapshot_json TEXT NOT NULL DEFAULT '{}',
  recipe_snapshot_json TEXT NOT NULL DEFAULT '{}',
  artifact_password TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','revoked','expired')),
  revoked_at INTEGER,
  expires_at INTEGER,
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_issued_payloads_campaign ON issued_payloads(campaign_id, created_at DESC);
CREATE TABLE IF NOT EXISTS payload_runs (
  id TEXT PRIMARY KEY,
  payload_id TEXT NOT NULL,
  listener_id TEXT NOT NULL DEFAULT '',
  host_id TEXT NOT NULL DEFAULT '',
  session_id TEXT NOT NULL DEFAULT '',
  source_ip TEXT NOT NULL DEFAULT '',
  client_version TEXT NOT NULL DEFAULT '',
  started_at INTEGER NOT NULL,
  received_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_payload_runs_payload ON payload_runs(payload_id);
CREATE TABLE IF NOT EXISTS payload_observations (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL DEFAULT '',
  payload_id TEXT NOT NULL,
  host_id TEXT NOT NULL DEFAULT '',
  instance TEXT NOT NULL DEFAULT '',
  module_type TEXT NOT NULL DEFAULT '',
  schema_version INTEGER NOT NULL DEFAULT 1,
  data_json TEXT NOT NULL DEFAULT '{}',
  captured_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_payload_observations_payload ON payload_observations(payload_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_payload_observations_host ON payload_observations(host_id, created_at DESC);
CREATE TABLE IF NOT EXISTS beacon_hosts (
  id TEXT PRIMARY KEY,
  fingerprint TEXT NOT NULL UNIQUE,
  hostname TEXT NOT NULL DEFAULT '',
  username TEXT NOT NULL DEFAULT '',
  domain TEXT NOT NULL DEFAULT '',
  os_version TEXT NOT NULL DEFAULT '',
  mac_addresses TEXT NOT NULL DEFAULT '',
  internal_ips TEXT NOT NULL DEFAULT '',
  public_ip TEXT NOT NULL DEFAULT '',
  first_seen_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  checkin_count INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS host_payload_links (
  host_id TEXT NOT NULL,
  payload_id TEXT NOT NULL,
  campaign_id TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  target_label TEXT NOT NULL DEFAULT '',
  first_seen_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  checkin_count INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (host_id, payload_id));
CREATE TABLE IF NOT EXISTS host_identities (
  kind TEXT NOT NULL,
  value_hash TEXT NOT NULL,
  host_id TEXT NOT NULL,
  confidence REAL NOT NULL DEFAULT 1.0,
  first_seen_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  PRIMARY KEY (kind, value_hash));
CREATE INDEX IF NOT EXISTS idx_host_identities_host ON host_identities(host_id);
CREATE TABLE IF NOT EXISTS host_merge_conflicts (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  value_hash TEXT NOT NULL,
  host_id TEXT NOT NULL,
  other_host_id TEXT NOT NULL,
  resolver_version TEXT NOT NULL,
  detail_json TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS evidence_blobs (
  sha256 TEXT PRIMARY KEY,
  size_bytes INTEGER NOT NULL,
  mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
  rel_path TEXT NOT NULL,
  ref_count INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS evidence_links (
  id TEXT PRIMARY KEY,
  payload_id TEXT NOT NULL,
  run_id TEXT NOT NULL DEFAULT '',
  host_id TEXT NOT NULL DEFAULT '',
  campaign_id TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL DEFAULT 'evidence',
  name TEXT NOT NULL,
  blob_sha256 TEXT NOT NULL REFERENCES evidence_blobs(sha256),
  pinned INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_evidence_links_payload ON evidence_links(payload_id, category, received_at DESC);
CREATE INDEX IF NOT EXISTS idx_evidence_links_host ON evidence_links(host_id, received_at DESC);
CREATE INDEX IF NOT EXISTS idx_evidence_links_campaign ON evidence_links(campaign_id, received_at DESC);
CREATE TABLE IF NOT EXISTS payload_seq_windows (
  payload_id TEXT NOT NULL,
  session_id BLOB NOT NULL,
  max_seq INTEGER NOT NULL DEFAULT 0,
  bitmap INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (payload_id, session_id));
`

type legacyAgentProfileRow struct {
	id, name, description, arch, configJSON string
	revision                                int
	createdAt, updatedAt                    doctime.Instant
}

type legacyDeliveryProfileRow struct {
	id, name, description, configJSON string
	revision                          int
	createdAt                         doctime.Instant
}

type legacyRecipeRow struct {
	id, name, description, listenerID, callbackHost, arch string
	callbackPort                                          int
	agentProfileID, deliveryProfileID, outputName         string
	agentRev, deliveryRev, revision                       int
	createdAt                                             doctime.Instant
}

type legacyBuildRow struct {
	id, recipeID, arch, buildKind, campaignID, targetID, targetLabel, payloadID string
	recipeRev, agentRev, deliveryRev                                            int
	agentProfileID, deliveryProfileID                                           string
	result, errorMessage, stageTimings, snapshot, outputKind                    string
	artifactFilename, artifactSHA, manifest                                     string
	durationMs                                                                  int64
	createdAt                                                                   doctime.Instant
}

type legacyIssuedRow struct {
	payloadID, buildID, recipeID, campaignID, targetID, targetLabel, source string
	keyID, outputKind, artifactFilename, artifactSHA, manifest              string
	agentSnapshot, deliverySnapshot, artifactPassword                       string
	status                                                                  string
	revokedAt, expiresAt                                                    sql.NullInt64
	createdAt                                                               doctime.Instant
}

type legacyHostRow struct {
	id, fingerprint, hostname, username, domain, osVersion string
	macs, ips, publicIP                                    string
	firstSeen, lastSeen, createdAt, updatedAt              doctime.Instant
	checkin                                                int
}

type legacyEvidenceRow struct {
	id, payloadID, runID, hostID, category, name, storageName, contentType string
	sha256                                                                 string
	size                                                                   int64
	receivedAt, createdAt                                                  doctime.Instant
}

type legacyAgentCfg struct {
	SchemaVersion int                    `json:"schema_version"`
	Arch          string                 `json:"arch"`
	Modules       []model.ModuleInstance `json:"modules"`
	Actions       []struct {
		Type    string          `json:"type"`
		Params  json.RawMessage `json:"params,omitempty"`
		When    string          `json:"when,omitempty"`
		OnError string          `json:"on_error,omitempty"`
	} `json:"actions"`
	Wire struct {
		Transport   string            `json:"transport"`
		Method      string            `json:"method"`
		Path        string            `json:"path"`
		Headers     map[string]string `json:"headers"`
		ContentType string            `json:"content_type"`
		UserAgent   string            `json:"user_agent"`
		BodyFormat  string            `json:"body_format"`
		Layout      json.RawMessage   `json:"layout"`
	} `json:"wire"`
	Runtime    model.RuntimeOptions `json:"runtime"`
	Executable struct {
		IconAttachmentID      string `json:"icon_attachment_id"`
		ResourcesAttachmentID string `json:"resources_attachment_id"`
		StripManifest         bool   `json:"strip_manifest"`
		SignatureAttachmentID string `json:"signature_attachment_id"`
	} `json:"executable"`
	SourceMode   string `json:"source_mode"`
	CustomSource string `json:"custom_source"`
}

// preflightV4Migration performs a zero-write scan of legacy rows before the
// v4 migration transaction starts. Invalid condition DSL entries abort with an
// exact list unless FISHTOOL_SKIP_INVALID_WHEN=1 is set.
func preflightV4Migration(ctx context.Context, db *sql.DB) error {
	if ok, err := tableExists(ctx, db, "agent_profiles"); err != nil {
		return err
	} else if ok {
		rows, err := db.QueryContext(ctx, `SELECT id, config_json FROM agent_profiles ORDER BY id`)
		if err != nil {
			return fmt.Errorf("preflight agent_profiles: %w", err)
		}
		var issues []string
		for rows.Next() {
			var id, cfg string
			if err := rows.Scan(&id, &cfg); err != nil {
				rows.Close()
				return err
			}
			var legacy legacyAgentCfg
			if err := json.Unmarshal([]byte(cfg), &legacy); err != nil {
				issues = append(issues, fmt.Sprintf("agent_profile %s: invalid config_json: %v", id, err))
				continue
			}
			for idx, act := range legacy.Actions {
				if strings.TrimSpace(act.When) == "" {
					continue
				}
				if _, err := model.ParseLegacyCondition(act.When); err != nil {
					issues = append(issues, fmt.Sprintf("(%s, action_index=%d, raw_when=%q): %v", id, idx, act.When, err))
				}
			}
		}
		rows.Close()
		if len(issues) > 0 && !v4SkipInvalidWhen() {
			return fmt.Errorf("v4 migration preflight found %d invalid legacy condition(s) (zero writes performed; set FISHTOOL_SKIP_INVALID_WHEN=1 to migrate with warnings): %s", len(issues), strings.Join(issues, "; "))
		}
		if len(issues) > 0 {
			logutil.Warnf("v4 migration preflight: skipping %d invalid condition(s) because FISHTOOL_SKIP_INVALID_WHEN=1", len(issues))
		}
	}
	if ok, err := tableExists(ctx, db, "build_recipes"); err != nil {
		return err
	} else if ok {
		agentExists := map[string]bool{}
		if okA, _ := tableExists(ctx, db, "agent_profiles"); okA {
			if rs, err := db.QueryContext(ctx, `SELECT id FROM agent_profiles`); err == nil {
				for rs.Next() {
					var id string
					if rs.Scan(&id) == nil {
						agentExists[id] = true
					}
				}
				rs.Close()
			}
		}
		deliveryExists := map[string]bool{}
		if okD, _ := tableExists(ctx, db, "delivery_profiles"); okD {
			if rs, err := db.QueryContext(ctx, `SELECT id FROM delivery_profiles`); err == nil {
				for rs.Next() {
					var id string
					if rs.Scan(&id) == nil {
						deliveryExists[id] = true
					}
				}
				rs.Close()
			}
		}
		rows, err := db.QueryContext(ctx, `SELECT id, agent_profile_id, delivery_profile_id FROM build_recipes ORDER BY id`)
		if err != nil {
			return fmt.Errorf("preflight build_recipes: %w", err)
		}
		var issues []string
		for rows.Next() {
			var id, aid, did string
			if err := rows.Scan(&id, &aid, &did); err != nil {
				rows.Close()
				return err
			}
			if aid != "" && !agentExists[aid] {
				issues = append(issues, fmt.Sprintf("recipe %s references missing agent_profile %s", id, aid))
			}
			if did != "" && !deliveryExists[did] {
				issues = append(issues, fmt.Sprintf("recipe %s references missing delivery_profile %s", id, did))
			}
		}
		rows.Close()
		if len(issues) > 0 {
			return fmt.Errorf("v4 migration preflight found broken recipe references (zero writes performed): %s", strings.Join(issues, "; "))
		}
	}
	return nil
}

func v4SkipInvalidWhen() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("FISHTOOL_SKIP_INVALID_WHEN")))
	return v == "1" || v == "true" || v == "yes"
}

func applyMigrationV4PayloadArchitecture(ctx context.Context, tx *sql.Tx) error {
	// 1. Rename legacy tables so new tables can take the canonical names.
	legacyTables := []string{
		"agent_profiles", "agent_profile_revisions", "delivery_profiles", "delivery_profile_revisions",
		"build_recipes", "payload_builds", "issued_payloads", "beacon_hosts", "host_payload_links",
		"payload_runs", "payload_observations", "beacon_evidence", "payload_replay_sessions",
	}
	renamed := map[string]bool{}
	for _, t := range legacyTables {
		ok, err := tableExists(ctx, tx, t)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		legacyName := "legacy_" + t
		if exists, err := tableExists(ctx, tx, legacyName); err != nil {
			return err
		} else if exists {
			continue
		}
		if _, err := tx.ExecContext(ctx, `ALTER TABLE `+t+` RENAME TO `+legacyName); err != nil {
			return fmt.Errorf("rename legacy table %s: %w", t, err)
		}
		renamed[t] = true
	}

	// 2. Create v4 tables.
	if err := execSQLStatements(ctx, tx, v4SchemaSQL); err != nil {
		return fmt.Errorf("create v4 schema: %w", err)
	}
	// 3. Listener codec mode column.
	if _, err := tx.ExecContext(ctx, `ALTER TABLE beacon_listeners ADD COLUMN codec_mode TEXT NOT NULL DEFAULT 'auto'`); err != nil {
		if !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("add listener codec_mode: %w", err)
		}
	}

	// Legacy listener protocol is retired: force all listeners to stopped so
	// old wire endpoints cannot silently keep serving after migration.
	if _, err := tx.ExecContext(ctx, `UPDATE beacon_listeners SET status = 'stopped', updated_at = ? WHERE status = 'running'`, doctime.Now()); err != nil {
		return fmt.Errorf("stop legacy listeners: %w", err)
	}

	now := doctime.Now()
	// 4. Seed builtin transports.
	builtinNames := []string{"内置 HTTPS (raw)", "内置 HTTPS (JSON)", "内置 HTTPS (Form)"}
	for i, tp := range model.BuiltinTransportProfiles() {
		raw, _ := json.Marshal(tp)
		id := []string{model.BuiltinTransportRawID, model.BuiltinTransportJSONID, model.BuiltinTransportFormID}[i]
		sum := sha256.Sum256(raw)
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO transport_profiles (id, name, description, revision, schema_version, builtin, config_json, created_at, updated_at) VALUES (?, ?, ?, 1, 4, 1, ?, ?, ?)`,
			id, builtinNames[i], "系统内置只读传输预设", string(raw), now, now); err != nil {
			return fmt.Errorf("seed builtin transport %s: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'system', ?)`,
			model.KindTransport, id, builtinNames[i], "系统内置只读传输预设", hex.EncodeToString(sum[:]), string(raw), "builtin preset", now); err != nil {
			return fmt.Errorf("seed builtin transport revision %s: %w", id, err)
		}
	}

	// 5. Copy direct telemetry tables.
	if renamed["beacon_hosts"] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO beacon_hosts (id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at) SELECT id, fingerprint, hostname, username, domain, os_version, mac_addresses, internal_ips, public_ip, first_seen_at, last_seen_at, checkin_count, created_at, updated_at FROM legacy_beacon_hosts`); err != nil {
			return fmt.Errorf("copy hosts: %w", err)
		}
		if err := backfillHostIdentitiesV4(ctx, tx, now); err != nil {
			return err
		}
	}
	if renamed["host_payload_links"] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO host_payload_links (host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count) SELECT host_id, payload_id, campaign_id, target_id, target_label, first_seen_at, last_seen_at, checkin_count FROM legacy_host_payload_links`); err != nil {
			return fmt.Errorf("copy host links: %w", err)
		}
	}
	if renamed["payload_runs"] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO payload_runs (id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at) SELECT id, payload_id, listener_id, host_id, session_id, source_ip, client_version, started_at, received_at, created_at FROM legacy_payload_runs`); err != nil {
			return fmt.Errorf("copy runs: %w", err)
		}
	}
	if renamed["payload_observations"] {
		if _, err := tx.ExecContext(ctx, `INSERT INTO payload_observations (id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at) SELECT id, run_id, payload_id, host_id, instance, module_type, schema_version, data_json, captured_at, created_at FROM legacy_payload_observations`); err != nil {
			return fmt.Errorf("copy observations: %w", err)
		}
	}
	if renamed["payload_replay_sessions"] {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO payload_seq_windows (payload_id, session_id, max_seq, bitmap, updated_at) SELECT payload_id, session_id, max_seq, 1, updated_at FROM legacy_payload_replay_sessions`); err != nil {
			return fmt.Errorf("copy replay sessions: %w", err)
		}
	}

	// 6. Convert builder data.
	agentRows, deliveryRows, recipeRows, err := readLegacyBuilderRows(ctx, tx, renamed)
	if err != nil {
		return err
	}
	if err := migrateLegacyBuilder(ctx, tx, agentRows, deliveryRows, recipeRows, now); err != nil {
		return err
	}
	if err := migrateLegacyBuildsAndIssued(ctx, tx, renamed, now); err != nil {
		return err
	}
	if renamed["beacon_evidence"] {
		if err := migrateLegacyEvidenceRows(ctx, tx, now); err != nil {
			return err
		}
	}

	// 7. Drop legacy tables.
	for _, t := range legacyTables {
		if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS legacy_`+t); err != nil {
			return fmt.Errorf("drop legacy table %s: %w", t, err)
		}
	}
	_ = logutil.Infof
	return nil
}

func readLegacyBuilderRows(ctx context.Context, tx *sql.Tx, renamed map[string]bool) ([]legacyAgentProfileRow, []legacyDeliveryProfileRow, []legacyRecipeRow, error) {
	var agents []legacyAgentProfileRow
	var deliveries []legacyDeliveryProfileRow
	var recipes []legacyRecipeRow
	if renamed["agent_profiles"] {
		rows, err := tx.QueryContext(ctx, `SELECT id, name, description, revision, arch, config_json, created_at, updated_at FROM legacy_agent_profiles ORDER BY created_at ASC`)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read legacy agent_profiles: %w", err)
		}
		for rows.Next() {
			var r legacyAgentProfileRow
			if err := rows.Scan(&r.id, &r.name, &r.description, &r.revision, &r.arch, &r.configJSON, &r.createdAt, &r.updatedAt); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			agents = append(agents, r)
		}
		rows.Close()
	}
	if renamed["delivery_profiles"] {
		rows, err := tx.QueryContext(ctx, `SELECT id, name, description, revision, config_json, created_at FROM legacy_delivery_profiles ORDER BY created_at ASC`)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read legacy delivery_profiles: %w", err)
		}
		for rows.Next() {
			var r legacyDeliveryProfileRow
			if err := rows.Scan(&r.id, &r.name, &r.description, &r.revision, &r.configJSON, &r.createdAt); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			deliveries = append(deliveries, r)
		}
		rows.Close()
	}
	if renamed["build_recipes"] {
		rows, err := tx.QueryContext(ctx, `SELECT id, name, description, revision, listener_id, callback_host, callback_port, arch, agent_profile_id, agent_profile_revision, delivery_profile_id, delivery_profile_revision, output_name, created_at FROM legacy_build_recipes ORDER BY created_at ASC`)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("read legacy build_recipes: %w", err)
		}
		for rows.Next() {
			var r legacyRecipeRow
			if err := rows.Scan(&r.id, &r.name, &r.description, &r.revision, &r.listenerID, &r.callbackHost, &r.callbackPort, &r.arch, &r.agentProfileID, &r.agentRev, &r.deliveryProfileID, &r.deliveryRev, &r.outputName, &r.createdAt); err != nil {
				rows.Close()
				return nil, nil, nil, err
			}
			recipes = append(recipes, r)
		}
		rows.Close()
	}
	return agents, deliveries, recipes, nil
}

func legacyConditionToNode(raw string) (*model.ConditionNode, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	node, err := model.ParseLegacyCondition(raw)
	if err != nil {
		return nil, err
	}
	return node, nil
}

func migrateLegacyBuilder(ctx context.Context, tx *sql.Tx, agents []legacyAgentProfileRow, deliveries []legacyDeliveryProfileRow, recipes []legacyRecipeRow, now doctime.Instant) error {
	deliveryByID := map[string]legacyDeliveryProfileRow{}
	for _, d := range deliveries {
		deliveryByID[d.id] = d
	}
	agentByID := map[string]legacyAgentProfileRow{}
	for _, a := range agents {
		agentByID[a.id] = a
	}
	// Packaging profiles are de-duplicated across all recipes by canonical
	// (metadata + delivery) hash and get deterministic pp-mig-<hash12> ids.
	type pkgInfo struct{ id, name, description, config, sum string }
	packages := map[string]pkgInfo{}
	recipePkg := map[string]string{}
	resolvePkg := func(agentID, deliveryID string) (string, error) {
		agentRow := agentByID[agentID]
		deliveryRow := deliveryByID[deliveryID]
		var legacy legacyAgentCfg
		if agentID != "" {
			if err := json.Unmarshal([]byte(agentRow.configJSON), &legacy); err != nil {
				return "", fmt.Errorf("decode legacy agent_profile %s for packaging: %w", agentID, err)
			}
		}
		var del model.DeliveryProfileConfig
		if deliveryID != "" {
			if err := json.Unmarshal([]byte(deliveryRow.configJSON), &del); err != nil {
				return "", fmt.Errorf("decode legacy delivery_profile %s: %w", deliveryID, err)
			}
		}
		del.SchemaVersion = 4
		pkg := model.PackagingProfile{
			SchemaVersion: 4,
			Metadata: model.PackageMetadataConfig{
				IconAttachmentID: legacy.Executable.IconAttachmentID, ResourcesAttachmentID: legacy.Executable.ResourcesAttachmentID,
				StripManifest: legacy.Executable.StripManifest, SignatureAttachmentID: legacy.Executable.SignatureAttachmentID,
			},
			Delivery: del,
		}
		pJSON, _ := json.Marshal(pkg)
		pSum := sha256.Sum256(pJSON)
		hash := hex.EncodeToString(pSum[:])
		if existing, ok := packages[hash]; ok {
			return existing.id, nil
		}
		name := strings.TrimSpace(deliveryRow.name + " / " + agentRow.name)
		if name == "" {
			name = "Migrated package " + hash[:12]
		}
		info := pkgInfo{id: "pp-mig-" + hash[:12], name: name, description: "由 v2 delivery+appearance 去重迁移生成", config: string(pJSON), sum: hash}
		packages[hash] = info
		return info.id, nil
	}
	for _, r := range recipes {
		id, perr := resolvePkg(r.agentProfileID, r.deliveryProfileID)
		if perr != nil {
			return perr
		}
		recipePkg[r.id] = id
	}
	referencedDelivery := map[string]bool{}
	for _, r := range recipes {
		referencedDelivery[r.deliveryProfileID] = true
	}
	for _, d := range deliveries {
		if referencedDelivery[d.id] {
			continue
		}
		if _, perr := resolvePkg("", d.id); perr != nil {
			return perr
		}
	}
	transportIDByAgent := map[string]string{}
	for _, a := range agents {
		var legacy legacyAgentCfg
		if err := json.Unmarshal([]byte(a.configJSON), &legacy); err != nil {
			return fmt.Errorf("decode legacy agent_profile %s: %w", a.id, err)
		}
		behavior := model.BehaviorProfile{
			SchemaVersion: 4, Runtime: legacy.Runtime,
			SourceMode: legacy.SourceMode, CustomSource: legacy.CustomSource,
		}
		if behavior.SourceMode == "" {
			behavior.SourceMode = "declarative"
		}
		behavior.Modules = legacy.Modules
		for _, act := range legacy.Actions {
			node, err := legacyConditionToNode(act.When)
			if err != nil {
				if v4SkipInvalidWhen() {
					logutil.Warnf("v4 migration: skipping invalid condition on %s action %s: %q (%v)", a.id, act.Type, act.When, err)
					node = nil
				} else {
					return fmt.Errorf("legacy agent_profile %s action %s when %q: %w", a.id, act.Type, act.When, err)
				}
			}
			behavior.Actions = append(behavior.Actions, model.ActionStep{Type: act.Type, Params: act.Params, When: node, OnError: act.OnError})
		}
		bJSON, _ := json.Marshal(behavior)
		bSum := sha256.Sum256(bJSON)
		if _, err := tx.ExecContext(ctx, `INSERT INTO behavior_profiles (id, name, description, revision, schema_version, config_json, created_at, updated_at) VALUES (?, ?, ?, 1, 4, ?, ?, ?)`,
			a.id, a.name, a.description, string(bJSON), a.createdAt, a.updatedAt); err != nil {
			return fmt.Errorf("insert behavior profile %s: %w", a.id, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'migration', ?)`,
			model.KindBehavior, a.id, a.name, a.description, hex.EncodeToString(bSum[:]), string(bJSON), "migrated from v2", now); err != nil {
			return err
		}

		// Transport generated from old wire profile.
		codec := "raw"
		ct := strings.ToLower(legacy.Wire.ContentType)
		bf := strings.ToLower(legacy.Wire.BodyFormat)
		switch {
		case bf == "form" || strings.Contains(ct, "x-www-form-urlencoded"):
			codec = "form_b64"
		case bf == "json" || bf == "ndjson" || strings.Contains(ct, "json"):
			codec = "json_b64"
		}
		tp := model.TransportProfile{
			SchemaVersion: 4, Transport: "https_post", Method: legacy.Wire.Method, Path: legacy.Wire.Path,
			Headers: legacy.Wire.Headers, UserAgent: legacy.Wire.UserAgent, Codec: codec,
		}
		model.NormalizeTransportProfile(&tp)
		// Preserve non-default paths/methods even if Normalize filled them.
		if strings.TrimSpace(legacy.Wire.Method) != "" {
			tp.Method = legacy.Wire.Method
		}
		if strings.TrimSpace(legacy.Wire.Path) != "" {
			tp.Path = legacy.Wire.Path
		}
		tp.Builtin = false
		tJSON, _ := json.Marshal(tp)
		tSum := sha256.Sum256(tJSON)
		matchedBuiltin := ""
		for i, builtin := range model.BuiltinTransportProfiles() {
			bp := builtin
			bp.Builtin = false
			bJSON, _ := json.Marshal(bp)
			if string(bJSON) == string(tJSON) {
				matchedBuiltin = []string{model.BuiltinTransportRawID, model.BuiltinTransportJSONID, model.BuiltinTransportFormID}[i]
				break
			}
		}
		if matchedBuiltin != "" {
			transportIDByAgent[a.id] = matchedBuiltin
			continue
		}
		tID := "tp-mig-" + hex.EncodeToString(tSum[:])[:12]
		tName := strings.TrimSpace(a.name + " 传输")
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO transport_profiles (id, name, description, revision, schema_version, builtin, config_json, created_at, updated_at) VALUES (?, ?, ?, 1, 4, 0, ?, ?, ?)`,
			tID, tName, "由 v2 wire 配置去重迁移生成", string(tJSON), a.createdAt, a.updatedAt); err != nil {
			return fmt.Errorf("insert transport %s: %w", tID, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'migration', ?)`,
			model.KindTransport, tID, tName, "由 v2 wire 配置去重迁移生成", hex.EncodeToString(tSum[:]), string(tJSON), "migrated from v2 wire", now); err != nil {
			return err
		}
		transportIDByAgent[a.id] = tID
	}

	// Insert packaging profiles (deterministic order by hash).
	pkgHashes := make([]string, 0, len(packages))
	for h := range packages {
		pkgHashes = append(pkgHashes, h)
	}
	sort.Strings(pkgHashes)
	for _, h := range pkgHashes {
		info := packages[h]
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO packaging_profiles (id, name, description, revision, schema_version, config_json, created_at, updated_at) VALUES (?, ?, ?, 1, 4, ?, ?, ?)`,
			info.id, info.name, info.description, info.config, now, now); err != nil {
			return fmt.Errorf("insert packaging %s: %w", info.id, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, 1, ?, ?, ?, ?, ?, 'migration', ?)`,
			model.KindPackaging, info.id, info.name, info.description, info.sum, info.config, "migrated from v2 delivery+appearance", now); err != nil {
			return err
		}
	}

	// Recipes.
	for _, r := range recipes {
		arch := model.Arch(strings.ToLower(strings.TrimSpace(r.arch)))
		if !arch.Valid() {
			arch = model.ArchX64
		}
		rev := r.revision
		if rev < 1 {
			rev = 1
		}
		tID := transportIDByAgent[r.agentProfileID]
		var transportRef *model.ResourceRef
		if tID != "" {
			transportRef = &model.ResourceRef{ID: tID, Revision: 1, Pin: "pinned"}
		}
		pkgID := recipePkg[r.id]
		if pkgID == "" && r.agentProfileID != "" && r.deliveryProfileID != "" {
			pkgID = "packaging-" + r.deliveryProfileID
		}
		recipe := model.BuildRecipe{
			ID: r.id, Name: r.name, Description: r.description, Revision: rev, Arch: arch,
			Refs: model.RecipeRefs{
				Behavior:  model.ResourceRef{ID: r.agentProfileID, Revision: 1, Pin: "pinned"},
				Packaging: model.ResourceRef{ID: pkgID, Revision: 1, Pin: "pinned"},
				Transport: transportRef,
			},
			Endpoint:   model.EndpointBinding{ListenerID: r.listenerID, CallbackHost: r.callbackHost, CallbackPort: r.callbackPort},
			OutputName: r.outputName, CreatedAt: r.createdAt, UpdatedAt: now,
		}
		refsJSON, _ := json.Marshal(recipe.Refs)
		endpointJSON, _ := json.Marshal(recipe.Endpoint)
		if _, err := tx.ExecContext(ctx, `INSERT INTO build_recipes (id, name, description, revision, arch, refs_json, endpoint_json, output_name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			recipe.ID, recipe.Name, recipe.Description, recipe.Revision, string(recipe.Arch), string(refsJSON), string(endpointJSON), recipe.OutputName, recipe.CreatedAt, recipe.UpdatedAt); err != nil {
			return fmt.Errorf("insert recipe %s: %w", recipe.ID, err)
		}
		rJSON, _ := json.Marshal(recipe)
		rSum := sha256.Sum256(rJSON)
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO resource_revisions (kind, resource_id, revision, name, description, content_sha256, config_json, note, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'migration', ?)`,
			model.KindRecipe, recipe.ID, recipe.Revision, recipe.Name, recipe.Description, hex.EncodeToString(rSum[:]), string(rJSON), "migrated from v2 recipe", now); err != nil {
			return err
		}
	}
	return nil
}

func migrateLegacyBuildsAndIssued(ctx context.Context, tx *sql.Tx, renamed map[string]bool, now doctime.Instant) error {
	if renamed["payload_builds"] {
		rows, err := tx.QueryContext(ctx, `SELECT id, recipe_id, recipe_revision, agent_profile_id, agent_profile_revision, delivery_profile_id, delivery_profile_revision, arch, build_kind, campaign_id, target_id, target_label, payload_id, result, error_message, duration_ms, stage_timings_json, snapshot_json, output_kind, artifact_filename, artifact_sha256, manifest_json, created_at FROM legacy_payload_builds ORDER BY created_at ASC`)
		if err != nil {
			return fmt.Errorf("read legacy payload_builds: %w", err)
		}
		var builds []legacyBuildRow
		for rows.Next() {
			var r legacyBuildRow
			if err := rows.Scan(&r.id, &r.recipeID, &r.recipeRev, &r.agentProfileID, &r.agentRev, &r.deliveryProfileID, &r.deliveryRev, &r.arch, &r.buildKind, &r.campaignID, &r.targetID, &r.targetLabel, &r.payloadID, &r.result, &r.errorMessage, &r.durationMs, &r.stageTimings, &r.snapshot, &r.outputKind, &r.artifactFilename, &r.artifactSHA, &r.manifest, &r.createdAt); err != nil {
				rows.Close()
				return err
			}
			builds = append(builds, r)
		}
		rows.Close()
		for _, b := range builds {
			refs := map[string]any{
				"behavior":          map[string]any{"id": b.agentProfileID, "revision": b.agentRev, "pin": "pinned"},
				"packaging":         map[string]any{"id": b.deliveryProfileID, "revision": b.deliveryRev, "pin": "pinned"},
				"legacy_build_kind": b.buildKind,
			}
			refsJSON, _ := json.Marshal(refs)
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO build_records (id, recipe_id, recipe_revision, arch, build_kind, refs_json, endpoint_json, campaign_id, target_id, target_label, payload_id, result, error_message, duration_ms, hit_tier, stage_timings_json, snapshot_json, output_kind, artifact_filename, artifact_sha256, manifest_json, created_at) VALUES (?, ?, ?, ?, ?, ?, '{}', ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?)`,
				b.id, b.recipeID, b.recipeRev, b.arch, b.buildKind, string(refsJSON), b.campaignID, b.targetID, b.targetLabel, b.payloadID, b.result, b.errorMessage, b.durationMs, orEmpty(b.stageTimings, "{}"), orEmpty(b.snapshot, "{}"), b.outputKind, b.artifactFilename, b.artifactSHA, orEmpty(b.manifest, "{}"), b.createdAt); err != nil {
				return fmt.Errorf("insert migrated build %s: %w", b.id, err)
			}
		}
	}
	if renamed["issued_payloads"] {
		rows, err := tx.QueryContext(ctx, `SELECT payload_id, build_id, recipe_id, campaign_id, target_id, target_label, source, key_id, output_kind, artifact_filename, artifact_sha256, manifest_json, agent_snapshot_json, delivery_snapshot_json, artifact_password, status, revoked_at, expires_at, created_at FROM legacy_issued_payloads ORDER BY created_at ASC`)
		if err != nil {
			return fmt.Errorf("read legacy issued_payloads: %w", err)
		}
		var issuedRows []legacyIssuedRow
		for rows.Next() {
			var r legacyIssuedRow
			if err := rows.Scan(&r.payloadID, &r.buildID, &r.recipeID, &r.campaignID, &r.targetID, &r.targetLabel, &r.source, &r.keyID, &r.outputKind, &r.artifactFilename, &r.artifactSHA, &r.manifest, &r.agentSnapshot, &r.deliverySnapshot, &r.artifactPassword, &r.status, &r.revokedAt, &r.expiresAt, &r.createdAt); err != nil {
				rows.Close()
				return err
			}
			issuedRows = append(issuedRows, r)
		}
		rows.Close()
		for _, p := range issuedRows {
			status := p.status
			if status == model.PayloadActive {
				// Old RSA protocol is retired; keep records for reporting only.
				status = model.PayloadExpired
			}
			var revokedAt, expiresAt any
			if p.revokedAt.Valid {
				revokedAt = p.revokedAt.Int64
			}
			if p.expiresAt.Valid {
				expiresAt = p.expiresAt.Int64
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO issued_payloads (payload_id, build_id, recipe_id, campaign_id, target_id, target_label, source, key_id, output_kind, artifact_filename, artifact_sha256, manifest_json, behavior_snapshot_json, transport_snapshot_json, packaging_snapshot_json, recipe_snapshot_json, artifact_password, status, revoked_at, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '{}', ?, '{}', ?, ?, ?, ?, ?)`,
				p.payloadID, p.buildID, p.recipeID, p.campaignID, p.targetID, p.targetLabel, p.source, p.keyID, p.outputKind, p.artifactFilename, p.artifactSHA, orEmpty(p.manifest, "{}"), orEmpty(p.agentSnapshot, "{}"), orEmpty(p.deliverySnapshot, "{}"), p.artifactPassword, status, revokedAt, expiresAt, p.createdAt); err != nil {
				return fmt.Errorf("insert migrated issued payload %s: %w", p.payloadID, err)
			}
		}
	}
	return nil
}

func migrateLegacyEvidenceRows(ctx context.Context, tx *sql.Tx, now doctime.Instant) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, payload_id, run_id, host_id, category, name, storage_name, content_type, size_bytes, sha256, received_at, created_at FROM legacy_beacon_evidence ORDER BY created_at ASC`)
	if err != nil {
		return fmt.Errorf("read legacy beacon_evidence: %w", err)
	}
	var evs []legacyEvidenceRow
	for rows.Next() {
		var r legacyEvidenceRow
		if err := rows.Scan(&r.id, &r.payloadID, &r.runID, &r.hostID, &r.category, &r.name, &r.storageName, &r.contentType, &r.size, &r.sha256, &r.receivedAt, &r.createdAt); err != nil {
			rows.Close()
			return err
		}
		evs = append(evs, r)
	}
	rows.Close()
	for _, ev := range evs {
		sha := strings.ToLower(strings.TrimSpace(ev.sha256))
		if len(sha) != 64 {
			sum := sha256.Sum256([]byte(ev.id))
			sha = hex.EncodeToString(sum[:])
		}
		relPath := ev.category + "/" + ev.payloadID + "/" + ev.storageName
		campaignID := ""
		_ = tx.QueryRowContext(ctx, `SELECT campaign_id FROM issued_payloads WHERE payload_id = ?`, ev.payloadID).Scan(&campaignID)
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO evidence_blobs (sha256, size_bytes, mime_type, rel_path, ref_count, created_at) VALUES (?, ?, ?, ?, 0, ?)`,
			sha, ev.size, orEmpty(ev.contentType, "application/octet-stream"), relPath, ev.createdAt); err != nil {
			return fmt.Errorf("migrate evidence blob %s: %w", ev.id, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO evidence_links (id, payload_id, run_id, host_id, campaign_id, category, name, blob_sha256, pinned, received_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
			ev.id, ev.payloadID, ev.runID, ev.hostID, campaignID, ev.category, ev.name, sha, ev.receivedAt, ev.createdAt); err != nil {
			return fmt.Errorf("migrate evidence link %s: %w", ev.id, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE evidence_blobs SET ref_count = ref_count + 1 WHERE sha256 = ?`, sha); err != nil {
			return err
		}
	}
	return nil
}

func orEmpty(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func backfillHostIdentitiesV4(ctx context.Context, tx *sql.Tx, now doctime.Instant) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, fingerprint, hostname, username, domain, mac_addresses FROM beacon_hosts`)
	if err != nil {
		return err
	}
	type row struct{ id, fp, hostname, username, domain, macs string }
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.fp, &r.hostname, &r.username, &r.domain, &r.macs); err != nil {
			rows.Close()
			return err
		}
		list = append(list, r)
	}
	rows.Close()
	for _, r := range list {
		if strings.HasPrefix(r.fp, "unknown|") {
			continue
		}
		hostLower := strings.ToLower(strings.TrimSpace(r.hostname))
		macs := normalizeMACListMigration(r.macs)
		if hostLower == "" && macs == "" {
			continue
		}
		composite := hostLower + "|" + strings.ToLower(strings.TrimSpace(r.username)) + "|" + strings.ToLower(strings.TrimSpace(r.domain)) + "|" + macs
		sum := sha256.Sum256([]byte(composite))
		valueHash := hex.EncodeToString(sum[:])
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO host_identities (kind, value_hash, host_id, confidence, first_seen_at, last_seen_at) VALUES ('composite', ?, ?, 0.8, ?, ?)`,
			valueHash, r.id, now, now); err != nil {
			return err
		}
	}
	return nil
}

func normalizeMACListMigration(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p == "" || p == "00:00:00:00:00:00" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// MigrateLegacyEvidenceCAS moves legacy evidence files into the content
// addressed layout and deduplicates blobs. It is idempotent and safe on fresh
// databases.
func (s *Store) MigrateLegacyEvidenceCAS(ctx context.Context, evidenceDir string) (int, error) {
	if strings.TrimSpace(evidenceDir) == "" {
		return 0, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT sha256, rel_path, size_bytes, mime_type FROM evidence_blobs WHERE rel_path NOT LIKE 'blobs/%'`)
	if err != nil {
		return 0, err
	}
	type row struct {
		sha, rel, mime string
		size           int64
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.sha, &r.rel, &r.size, &r.mime); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, r)
	}
	rows.Close()
	moved := 0
	for _, r := range list {
		srcPath := legacyEvidencePath(evidenceDir, r.rel)
		if srcPath == "" {
			continue
		}
		data, rerr := os.ReadFile(srcPath)
		if rerr != nil {
			continue
		}
		sum := sha256.Sum256(data)
		newSha := hex.EncodeToString(sum[:])
		newRel := "blobs/" + newSha[:2] + "/" + newSha[2:4] + "/" + newSha
		if err := writeLegacyBlob(evidenceDir, newRel, data); err != nil {
			return moved, err
		}
		err = s.RunInTx(ctx, func(txCtx context.Context) error {
			exec := s.executor(txCtx)
			nowMs := doctime.Now()
			if newSha != r.sha {
				if _, err := exec.ExecContext(txCtx, `INSERT OR IGNORE INTO evidence_blobs (sha256, size_bytes, mime_type, rel_path, ref_count, created_at) VALUES (?, ?, ?, ?, 0, ?)`,
					newSha, int64(len(data)), r.mime, newRel, nowMs); err != nil {
					return err
				}
				if _, err := exec.ExecContext(txCtx, `UPDATE evidence_links SET blob_sha256 = ? WHERE blob_sha256 = ?`, newSha, r.sha); err != nil {
					return err
				}
				if _, err := exec.ExecContext(txCtx, `UPDATE evidence_blobs SET ref_count = (SELECT COUNT(*) FROM evidence_links WHERE blob_sha256 = ?) WHERE sha256 = ?`, newSha, newSha); err != nil {
					return err
				}
				if _, err := exec.ExecContext(txCtx, `DELETE FROM evidence_blobs WHERE sha256 = ?`, r.sha); err != nil {
					return err
				}
			} else {
				if _, err := exec.ExecContext(txCtx, `UPDATE evidence_blobs SET rel_path = ?, size_bytes = ?, mime_type = ? WHERE sha256 = ?`, newRel, int64(len(data)), r.mime, r.sha); err != nil {
					return err
				}
				if _, err := exec.ExecContext(txCtx, `UPDATE evidence_blobs SET ref_count = (SELECT COUNT(*) FROM evidence_links WHERE blob_sha256 = ?) WHERE sha256 = ?`, r.sha, r.sha); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return moved, err
		}
		_ = os.Remove(srcPath)
		moved++
	}
	// Clean up blobs with zero refs left over.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM evidence_blobs WHERE ref_count <= 0 AND rel_path NOT LIKE 'blobs/%'`); err != nil {
		return moved, err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM evidence_blobs WHERE ref_count <= 0`); err != nil {
		return moved, err
	}
	return moved, nil
}

func legacyEvidencePath(base, rel string) string {
	root := filepath.Clean(base) + string(os.PathSeparator)
	full := filepath.Join(base, filepath.FromSlash(strings.ReplaceAll(rel, "\\", "/")))
	if !strings.HasPrefix(filepath.Clean(full), root) {
		return ""
	}
	return full
}

func writeLegacyBlob(base, rel string, data []byte) error {
	full := legacyEvidencePath(base, rel)
	if full == "" {
		return fmt.Errorf("invalid blob path")
	}
	if _, err := os.Stat(full); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".blob-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, full); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

var _ = errors.New
