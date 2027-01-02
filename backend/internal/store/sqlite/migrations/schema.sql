CREATE TABLE "attachments" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  content_type TEXT NOT NULL,
  storage_name TEXT NOT NULL UNIQUE,
  size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
  sha256 TEXT NOT NULL,
  created_at INTEGER NOT NULL);
CREATE TABLE "audit_logs" (
  id TEXT PRIMARY KEY,
  actor_user_id TEXT,
  actor_username TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  resource_type TEXT NOT NULL,
  resource_id TEXT,
  metadata_json TEXT NOT NULL DEFAULT '{}',
  ip TEXT,
  user_agent TEXT,
  created_at INTEGER NOT NULL);
CREATE VIRTUAL TABLE audit_logs_fts USING fts5(
  actor_username,
  action,
  resource_type,
  resource_id,
  metadata_json,
  ip,
  content='audit_logs',
  content_rowid='rowid',
  tokenize='trigram'
);
CREATE TRIGGER trg_audit_logs_fts_ai AFTER INSERT ON audit_logs BEGIN
  INSERT INTO audit_logs_fts(rowid, actor_username, action, resource_type, resource_id, metadata_json, ip)
  VALUES (NEW.rowid, NEW.actor_username, NEW.action, NEW.resource_type, COALESCE(NEW.resource_id,''), NEW.metadata_json, COALESCE(NEW.ip,''));
END;
CREATE TRIGGER trg_audit_logs_fts_ad AFTER DELETE ON audit_logs BEGIN
  INSERT INTO audit_logs_fts(audit_logs_fts, rowid, actor_username, action, resource_type, resource_id, metadata_json, ip)
  VALUES ('delete', OLD.rowid, OLD.actor_username, OLD.action, OLD.resource_type, COALESCE(OLD.resource_id,''), OLD.metadata_json, COALESCE(OLD.ip,''));
END;
CREATE TABLE "beacon_listeners" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  bind_addr TEXT NOT NULL DEFAULT '0.0.0.0',
  callback_host TEXT NOT NULL DEFAULT '',
  port INTEGER NOT NULL,
  codec_mode TEXT NOT NULL DEFAULT 'auto',
  status TEXT NOT NULL CHECK (status IN ('running', 'stopped')),
  started_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "behavior_profiles" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  schema_version INTEGER NOT NULL DEFAULT 1,
  config_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "transport_profiles" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  schema_version INTEGER NOT NULL DEFAULT 1,
  builtin INTEGER NOT NULL DEFAULT 0,
  config_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "packaging_profiles" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  revision INTEGER NOT NULL DEFAULT 1,
  schema_version INTEGER NOT NULL DEFAULT 1,
  config_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "resource_revisions" (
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
CREATE TABLE "build_recipes" (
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
CREATE TABLE "build_records" (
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
CREATE TABLE "issued_payloads" (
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
CREATE TABLE "payload_seq_windows" (
  payload_id TEXT NOT NULL,
  session_id BLOB NOT NULL,
  max_seq INTEGER NOT NULL DEFAULT 0,
  bitmap INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (payload_id, session_id));
CREATE TABLE "payload_runs" (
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
CREATE TABLE "payload_observations" (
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
CREATE TABLE "beacon_hosts" (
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
CREATE TABLE "host_payload_links" (
  host_id TEXT NOT NULL,
  payload_id TEXT NOT NULL,
  campaign_id TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  target_label TEXT NOT NULL DEFAULT '',
  first_seen_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  checkin_count INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (host_id, payload_id));
CREATE TABLE "host_identities" (
  kind TEXT NOT NULL,
  value_hash TEXT NOT NULL,
  host_id TEXT NOT NULL,
  first_seen_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  PRIMARY KEY (kind, value_hash));
CREATE TABLE "evidence_blobs" (
  sha256 TEXT PRIMARY KEY,
  size_bytes INTEGER NOT NULL,
  mime_type TEXT NOT NULL DEFAULT 'application/octet-stream',
  rel_path TEXT NOT NULL,
  ref_count INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL);
CREATE TABLE "evidence_links" (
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
CREATE TABLE "runtime_headers" (
  name TEXT PRIMARY KEY COLLATE NOCASE,
  description TEXT NOT NULL DEFAULT '',
  content TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "campaign_events" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  target_id TEXT NOT NULL,
  token_id TEXT,
  event_type TEXT NOT NULL CHECK (event_type IN (
    'email_sent',
    'email_failed',
    'email_opened',
    'link_clicked',
    'qr_scanned',
    'page_visited',
    'page_heartbeat',
    'input_focused',
    'input_blurred',
    'page_left',
    'input_typed',
    'button_clicked',
    'page_link_clicked',
    'file_downloaded',
    'form_submitted',
    'education_opened',
    'flow_completed',
    'payload_executed'
  )),
  ip TEXT,
  user_agent TEXT,
  referer TEXT,
  page_id TEXT,
  duration_ms INTEGER,
  path TEXT NOT NULL DEFAULT '',
  metadata_json TEXT NOT NULL DEFAULT '{}',
  scanner_suspected INTEGER NOT NULL DEFAULT 0 CHECK (scanner_suspected IN (0, 1)),
  invalid_token_suspected INTEGER NOT NULL DEFAULT 0 CHECK (invalid_token_suspected IN (0, 1)),
  created_at INTEGER NOT NULL,
  created_date TEXT NOT NULL DEFAULT '',
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE
);
CREATE TABLE "campaign_send_jobs" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('immediate', 'scheduled', 'interval', 'batch_schedule')),
  batch_no INTEGER NOT NULL DEFAULT 0,
  batch_size INTEGER NOT NULL DEFAULT 0,
  run_at INTEGER NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'cancelled')),
  attempts INTEGER NOT NULL DEFAULT 0,
  locked_at INTEGER,
  started_at INTEGER,
  finished_at INTEGER,
  sent_count INTEGER NOT NULL DEFAULT 0,
  failed_count INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  schedule_version INTEGER NOT NULL DEFAULT 0,
  target_ids_json TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE
);
CREATE TABLE "campaign_send_logs" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  target_id TEXT NOT NULL,
  email TEXT NOT NULL,
  -- Which mailbox actually sent (pools make this a per-email question).
  smtp_account_id TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL CHECK (action IN ('send', 'resend')),
  status TEXT NOT NULL CHECK (status IN ('sent', 'failed')),
  message TEXT NOT NULL DEFAULT '',
  created_at INTEGER,
  open_token_id TEXT NOT NULL DEFAULT '',
  click_token_id TEXT NOT NULL DEFAULT '',
  click_token_hash TEXT NOT NULL DEFAULT '',
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE,
  FOREIGN KEY (target_id) REFERENCES campaign_targets(id) ON DELETE CASCADE
);
CREATE TABLE "campaign_targets" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  person_id TEXT NOT NULL DEFAULT '',
  roster_version_id TEXT NOT NULL DEFAULT '',
  org_unit_id TEXT NOT NULL DEFAULT '',
  address TEXT NOT NULL,
  display_name TEXT,
  org_path_snapshot TEXT NOT NULL DEFAULT '',
  tags TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('active', 'removed')),
  send_status TEXT NOT NULL DEFAULT 'pending'
    CHECK (send_status IN ('pending', 'claimed', 'sent', 'failed')),
  send_error TEXT NOT NULL DEFAULT '',
  -- The claim columns are meaningful only while send_status = 'claimed'. They
  -- are cleared when the outcome is recorded, so a stale value cannot be read
  -- as a live claim.
  claim_action TEXT NOT NULL DEFAULT '' CHECK (claim_action IN ('', 'send', 'resend')),
  claim_at INTEGER,
  claim_job_id TEXT NOT NULL DEFAULT '',
  first_sent_at INTEGER,
  last_sent_at INTEGER,
  sent_count INTEGER NOT NULL DEFAULT 0,
  open_count INTEGER NOT NULL DEFAULT 0,
  click_count INTEGER NOT NULL DEFAULT 0,
  qr_count INTEGER NOT NULL DEFAULT 0,
  page_link_count INTEGER NOT NULL DEFAULT 0,
  download_count INTEGER NOT NULL DEFAULT 0,
  submit_count INTEGER NOT NULL DEFAULT 0,
  first_opened_at INTEGER,
  first_clicked_at INTEGER,
  first_qr_at INTEGER,
  first_interacted_at INTEGER,
  first_downloaded_at INTEGER,
  first_submitted_at INTEGER,
  first_executed_at INTEGER,
  last_opened_at INTEGER,
  last_clicked_at INTEGER,
  last_downloaded_at INTEGER,
  last_submitted_at INTEGER,
  last_event_at INTEGER,
  dwell_ms INTEGER NOT NULL DEFAULT 0,
  fields_touched_count INTEGER NOT NULL DEFAULT 0,
  touched_keys TEXT NOT NULL DEFAULT '',
  last_ua TEXT NOT NULL DEFAULT '',
  last_ua_at INTEGER,
  last_open_ua TEXT NOT NULL DEFAULT '',
  last_open_ua_at INTEGER,
  created_at INTEGER,
  updated_at INTEGER,
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE
);
CREATE TABLE "campaign_tracking_tokens" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  target_id TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  token_type TEXT NOT NULL CHECK (token_type IN ('open', 'click', 'qr', 'page')),
  parent_token_id TEXT,
  status TEXT NOT NULL CHECK (status IN ('active', 'revoked', 'expired')),
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER,
  revoke_reason TEXT,
  first_seen_at INTEGER,
  last_seen_at INTEGER,
  created_at INTEGER NOT NULL,
  label TEXT NOT NULL DEFAULT '',
  secret_enc TEXT,
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE,
  FOREIGN KEY (target_id) REFERENCES campaign_targets(id) ON DELETE CASCADE,
  FOREIGN KEY (parent_token_id) REFERENCES campaign_tracking_tokens(id) ON DELETE CASCADE
);
CREATE TABLE "campaigns" (
  id TEXT PRIMARY KEY,
  code TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  -- org_unit_id is the drill's organization (a node of the org tree);
  -- org_name is the label printed on the report, frozen at creation so a
  -- rename never rewrites a past report.
  org_unit_id TEXT NOT NULL DEFAULT '',
  -- The six lifecycle states of domain/campaign.CampaignStatus, and no
  -- others: 'pending_approval'/'approved' were listed here without any
  -- writer, reader, or domain constant — a row could exist that Valid() and
  -- CanTransitionTo both refuse, wedging every status operation on it.
  status TEXT NOT NULL CHECK (status IN (
    'draft',
    'scheduled',
    'running',
    'paused',
    'completed',
    'cancelled'
  )),
  smtp_account_id TEXT NOT NULL DEFAULT '',
  -- Alternative sender: a POOL of accounts (see smtp_pools). Exactly one of
  -- the two is set on a sendable campaign; precheck enforces it.
  smtp_pool_id TEXT NOT NULL DEFAULT '',
  email_template_id TEXT NOT NULL DEFAULT '',
  build_recipe_id TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  org_name TEXT NOT NULL DEFAULT '',
  track_pixel INTEGER NOT NULL DEFAULT 1 CHECK (track_pixel IN (0, 1)),
  redact_passwords INTEGER NOT NULL DEFAULT 0 CHECK (redact_passwords IN (0, 1)),
  send_batch_size INTEGER NOT NULL DEFAULT 10,
  send_interval_seconds INTEGER NOT NULL DEFAULT 60,
  site_service_id TEXT NOT NULL DEFAULT '',
  batch_schedule TEXT NOT NULL DEFAULT '',
  send_per_email_interval_seconds INTEGER NOT NULL DEFAULT 0,
  send_per_email_interval_max_seconds INTEGER NOT NULL DEFAULT 0,
  schedule_version INTEGER NOT NULL DEFAULT 0,
  -- Was TEXT NOT NULL DEFAULT ''; nullable now (see the header).
  scheduled_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  -- Archive (cold storage): the drill's rows and evidence files are packed
  -- into archives/<file> and removed from the live tables; archived_at is
  -- the restore switch. NULL = live.
  archived_at INTEGER,
  archive_file TEXT NOT NULL DEFAULT '',
  archive_size INTEGER NOT NULL DEFAULT 0,
  archive_summary TEXT NOT NULL DEFAULT '',
  custom_headers_json TEXT NOT NULL DEFAULT '',
  CHECK (NOT (smtp_account_id != '' AND smtp_pool_id != '')));
CREATE TABLE "campaign_sender_routes" (
  campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
  org_unit_id TEXT NOT NULL,
  smtp_account_id TEXT NOT NULL,
  PRIMARY KEY (campaign_id, org_unit_id)
);
CREATE INDEX idx_campaign_sender_routes_account ON campaign_sender_routes(smtp_account_id);
CREATE INDEX idx_campaign_sender_routes_org ON campaign_sender_routes(org_unit_id);
CREATE TABLE "drop_events" (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN (
    'email_block', 'duplicate_submit', 'scanner_suspected', 'invalid_token',
    'wrong_page_type', 'trigger_rejected', 'stale_page')),
  stored INTEGER NOT NULL DEFAULT 0,
  campaign_id TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL DEFAULT '',
  channel TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  created_at INTEGER
);
CREATE TABLE email_template_attachments (
  template_id TEXT NOT NULL,
  attachment_id TEXT NOT NULL,
  PRIMARY KEY (template_id, attachment_id),
  FOREIGN KEY (template_id) REFERENCES email_templates(id) ON DELETE CASCADE,
  FOREIGN KEY (attachment_id) REFERENCES attachments(id) ON DELETE CASCADE
);
CREATE TABLE "email_templates" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  subject TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('draft', 'active', 'archived')),
  html_body TEXT NOT NULL DEFAULT '',
  text_body TEXT NOT NULL DEFAULT '',
  type TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  link_labels TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "flow_sessions" (
  id TEXT PRIMARY KEY,
  page_token_hash TEXT NOT NULL UNIQUE,
  scenario_id TEXT NOT NULL,
  campaign_id TEXT NOT NULL,
  target_id TEXT NOT NULL,
  current_page_id TEXT NOT NULL,
  variables_json TEXT NOT NULL DEFAULT '{}',
  visited_pages TEXT NOT NULL DEFAULT '[]',
  submitted_pages TEXT NOT NULL DEFAULT '[]',
  started_at INTEGER NOT NULL,
  last_active_at INTEGER NOT NULL,
  finished_at INTEGER,
  status TEXT NOT NULL DEFAULT 'active');
CREATE TABLE "llm_configs" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  provider TEXT NOT NULL DEFAULT 'deepseek',
  api_base TEXT NOT NULL DEFAULT 'https://api.deepseek.com',
  api_key_encrypted TEXT,
  api_format TEXT NOT NULL DEFAULT 'openai',
  models TEXT NOT NULL DEFAULT '[]',
  model TEXT NOT NULL DEFAULT 'deepseek-chat',
  status TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
  notes TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
-- MCP bearer tokens: only the SHA-256 hash of the raw token is stored (the
-- raw value appears exactly once, in the create response). last_used_at /
-- revoked_at are NULL when unset.
-- read_only tokens may call read tools only (exploration / unattended
-- monitoring); the MCP layer refuses every mutating tool on them.
CREATE TABLE "mcp_tokens" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  read_only INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  last_used_at INTEGER,
  revoked_at INTEGER);
CREATE TABLE "memberships" (
  id TEXT PRIMARY KEY,
  person_id TEXT NOT NULL,
  org_unit_id TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  tags TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('import', 'manual', 'sync')),
  roster_version_id TEXT NOT NULL DEFAULT '',
  valid_from INTEGER NOT NULL,
  valid_to INTEGER,
  -- is_primary declares the person's MAIN placement — the one summary rows
  -- show first. A person may hold several concurrent placements (cross-team);
  -- the writer keeps at most one flagged row per person (partial unique index
  -- below is the backstop), and readers fall back to the earliest current
  -- placement when no row is flagged.
  is_primary INTEGER NOT NULL DEFAULT 0 CHECK (is_primary IN (0, 1)),
  created_at INTEGER,
  updated_at INTEGER, is_open INTEGER GENERATED ALWAYS AS (CASE WHEN valid_to IS NULL THEN 1 ELSE NULL END) VIRTUAL,
  FOREIGN KEY (person_id) REFERENCES persons(id) ON DELETE CASCADE,
  FOREIGN KEY (org_unit_id) REFERENCES org_units(id) ON DELETE RESTRICT
);
CREATE TABLE "notifications" (
  id TEXT PRIMARY KEY,
  level TEXT NOT NULL CHECK (level IN ('info', 'warning', 'critical')),
  type TEXT NOT NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',
  link TEXT NOT NULL DEFAULT '',
  campaign_id TEXT NOT NULL DEFAULT '',
  read INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL);
CREATE TABLE "org_units" (
  id TEXT PRIMARY KEY,
  parent_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL CHECK (kind IN ('company', 'department')),
  name TEXT NOT NULL,
  path TEXT NOT NULL DEFAULT '',
  code TEXT NOT NULL DEFAULT '',
  industry TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "person_addresses" (
  id TEXT PRIMARY KEY,
  person_id TEXT NOT NULL,
  address TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'work' CHECK (kind IN ('work', 'personal', 'other')),
  is_primary INTEGER NOT NULL DEFAULT 0 CHECK (is_primary IN (0, 1)),
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  FOREIGN KEY (person_id) REFERENCES persons(id) ON DELETE CASCADE
);
CREATE TABLE "persons" (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
  notes TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE roster_members (
  version_id TEXT NOT NULL,
  person_id TEXT NOT NULL,
  address_id TEXT NOT NULL DEFAULT '',
  -- The mailbox TEXT as it was when the version froze — history is a fact
  -- about that moment, not a live view of the address book. address_id stays
  -- as the enrollment link (dedup, re-pin), but every DISPLAY reads the
  -- snapshot first, so deleting or changing the live mailbox never rewrites
  -- what a published version says.
  address_snapshot TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (version_id, person_id),
  FOREIGN KEY (version_id) REFERENCES roster_versions(id) ON DELETE CASCADE,
  FOREIGN KEY (person_id) REFERENCES persons(id) ON DELETE CASCADE
);
CREATE TABLE "roster_versions" (
  id TEXT PRIMARY KEY,
  roster_id TEXT NOT NULL,
  version_no INTEGER NOT NULL,
  status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
  note TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  FOREIGN KEY (roster_id) REFERENCES rosters(id) ON DELETE CASCADE
);
CREATE TABLE "rosters" (
  id TEXT PRIMARY KEY,
  org_unit_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  notes TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "scenario_pages" (
  id TEXT PRIMARY KEY,
  scenario_id TEXT NOT NULL REFERENCES scenarios(id) ON DELETE CASCADE,
  path TEXT NOT NULL,
  title TEXT NOT NULL,
  page_type TEXT NOT NULL DEFAULT 'form',
  html_content TEXT NOT NULL DEFAULT '',
  config_json TEXT NOT NULL DEFAULT '{}',
  track_behaviors TEXT NOT NULL DEFAULT '["focus","blur","heartbeat","page_leave"]',
  require_token INTEGER NOT NULL DEFAULT 1,
  sort_order INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'active',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE(scenario_id, path)
);
CREATE TABLE "scenario_transitions" (
  id TEXT PRIMARY KEY,
  scenario_id TEXT NOT NULL REFERENCES scenarios(id) ON DELETE CASCADE,
  from_page_id TEXT NOT NULL REFERENCES scenario_pages(id) ON DELETE CASCADE,
  trigger_type TEXT NOT NULL,
  trigger_config TEXT NOT NULL DEFAULT '{}',
  conditions_json TEXT NOT NULL DEFAULT '{}',
  priority INTEGER NOT NULL DEFAULT 0,
  action_type TEXT NOT NULL,
  action_config TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL DEFAULT 'active',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "scenarios" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  layout_html TEXT NOT NULL DEFAULT '',
  theme_css TEXT NOT NULL DEFAULT '',
  entry_page_id TEXT,
  access_policy TEXT NOT NULL DEFAULT 'visited_or_current',
  status TEXT NOT NULL DEFAULT 'active',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  completion_path TEXT NOT NULL DEFAULT '',
  config_json TEXT NOT NULL DEFAULT '{}');
CREATE TABLE "scenario_published_snapshots" (
  scenario_id TEXT PRIMARY KEY REFERENCES scenarios(id) ON DELETE CASCADE,
  snapshot_json TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL);
CREATE TABLE "site_assets" (
  id TEXT PRIMARY KEY,
  site_id TEXT NOT NULL REFERENCES site_services(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  content_type TEXT NOT NULL,
  size_bytes INTEGER NOT NULL DEFAULT 0,
  sha256 TEXT NOT NULL DEFAULT '',
  storage_name TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  UNIQUE(site_id, name)
);
CREATE TABLE "site_hostnames" (
  id TEXT PRIMARY KEY,
  site_id TEXT NOT NULL REFERENCES site_services(id) ON DELETE CASCADE,
  hostname TEXT NOT NULL UNIQUE,
  is_primary INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL);
CREATE TABLE "site_services" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  port INTEGER NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('running', 'stopped')),
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  bind_addr TEXT NOT NULL DEFAULT '127.0.0.1',
  public_url TEXT NOT NULL DEFAULT '',
  scenario_id TEXT NOT NULL DEFAULT '',
  serving_mode TEXT NOT NULL DEFAULT 'port',
  scheme TEXT NOT NULL DEFAULT 'https',
  favicon_asset_id TEXT NOT NULL DEFAULT '',
  config_json TEXT NOT NULL DEFAULT '{}',
  cf_tunnel_token_enc TEXT NOT NULL DEFAULT '',
  request_count INTEGER NOT NULL DEFAULT 0,
  submission_count INTEGER NOT NULL DEFAULT 0);
CREATE TABLE "site_scenario_bindings" (
  site_id TEXT NOT NULL REFERENCES site_services(id) ON DELETE CASCADE,
  path_prefix TEXT NOT NULL DEFAULT '',
  scenario_id TEXT NOT NULL,
  PRIMARY KEY (site_id, path_prefix)
);
CREATE INDEX idx_site_scenario_bindings_scenario
  ON site_scenario_bindings(scenario_id, site_id);
CREATE TABLE "site_visit_logs" (
  id TEXT PRIMARY KEY,
  site_service_id TEXT NOT NULL,
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  referer TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL DEFAULT '/',
  target_email TEXT NOT NULL DEFAULT '',
  person_id TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL DEFAULT '',
  status INTEGER NOT NULL DEFAULT 0,
  duration_ms INTEGER NOT NULL DEFAULT 0,
  bytes INTEGER NOT NULL DEFAULT 0,
  host TEXT NOT NULL DEFAULT '',
  xff TEXT NOT NULL DEFAULT '',
  tracked INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL);
CREATE TABLE "smtp_accounts" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  host TEXT NOT NULL,
  port INTEGER NOT NULL,
  username TEXT,
  password_encrypted TEXT,
  from_address TEXT NOT NULL,
  from_name TEXT NOT NULL DEFAULT '',
  tls_mode TEXT NOT NULL CHECK (tls_mode IN ('none', 'starttls', 'tls')),
  mode TEXT NOT NULL DEFAULT 'relay',
  ehlo_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('active', 'disabled')),
  is_default INTEGER NOT NULL DEFAULT 0,
  last_test_at INTEGER,
  last_test_ok INTEGER NOT NULL DEFAULT 0,
  dkim_enabled INTEGER NOT NULL DEFAULT 0 CHECK (dkim_enabled IN (0, 1)),
  dkim_domain TEXT NOT NULL DEFAULT '',
  dkim_selector TEXT NOT NULL DEFAULT '',
  dkim_private_key_enc TEXT NOT NULL DEFAULT '',
  custom_headers_json TEXT NOT NULL DEFAULT '',
  warmup_enabled INTEGER NOT NULL DEFAULT 0 CHECK (warmup_enabled IN (0, 1)),
  warmup_start_cap INTEGER NOT NULL DEFAULT 0,
  warmup_daily_step INTEGER NOT NULL DEFAULT 0,
  warmup_started_at INTEGER,
  min_interval_sec INTEGER NOT NULL DEFAULT 0,
  daily_cap INTEGER NOT NULL DEFAULT 0,
  hourly_cap INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER,
  updated_at INTEGER);
CREATE TABLE "email_bounces" (
  email TEXT PRIMARY KEY,
  reason TEXT NOT NULL DEFAULT '',
  smtp_account_id TEXT NOT NULL DEFAULT '',
  campaign_id TEXT NOT NULL DEFAULT '',
  bounce_count INTEGER NOT NULL DEFAULT 1,
  last_bounced_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL);
CREATE TABLE "system_settings" (
  key TEXT PRIMARY KEY,
  value_json TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE TABLE "user_sessions" (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  status TEXT NOT NULL CHECK (status IN ('active', 'revoked', 'expired')),
  expires_at INTEGER NOT NULL,
  revoked_at INTEGER,
  created_at INTEGER NOT NULL,
  FOREIGN KEY (user_id) REFERENCES users(id)
);

-- A sender pool is a reusable set of SMTP accounts plus the rule for picking
-- one per email: rate-limit/spam-folder resilience (failover), volume
-- spreading (round-robin/weighted) and per-department sender identity
-- (routing). Campaigns bind EITHER smtp_account_id OR smtp_pool_id.
CREATE TABLE "smtp_pools" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  strategy TEXT NOT NULL DEFAULT 'round_robin' CHECK (strategy IN ('round_robin', 'failover', 'weighted')),
  notes TEXT NOT NULL DEFAULT '',
  created_at INTEGER,
  updated_at INTEGER,
  -- Names are the pool's handle in the console and in campaign config;
  -- duplicates make both ambiguous. (SQLite wants table constraints after
  -- every column.)
  CONSTRAINT ux_smtp_pools_name UNIQUE (name)
);
CREATE TABLE "smtp_pool_members" (
  pool_id TEXT NOT NULL REFERENCES smtp_pools(id) ON DELETE CASCADE,
  smtp_account_id TEXT NOT NULL,
  -- failover tries members in priority order (smaller first); weighted/RR
  -- spread by weight (RR ignores it beyond presence).
  priority INTEGER NOT NULL DEFAULT 0,
  weight INTEGER NOT NULL DEFAULT 1,
  -- daily_cap 0 = unlimited; otherwise this member carries at most cap sends
  -- per configured deployment day (defaults to UTC+8 / Asia/Shanghai).
  daily_cap INTEGER NOT NULL DEFAULT 0,
  hourly_cap INTEGER NOT NULL DEFAULT 0,
  min_interval_sec INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (pool_id, smtp_account_id),
  FOREIGN KEY (smtp_account_id) REFERENCES smtp_accounts(id) ON DELETE RESTRICT
);
CREATE TABLE "users" (
  id TEXT PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('active', 'disabled', 'locked')),
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE INDEX idx_attachments_created_at
  ON attachments(created_at);
CREATE INDEX idx_audit_logs_created_at ON audit_logs(created_at);
CREATE INDEX idx_beacon_listeners_status ON beacon_listeners(status);
CREATE INDEX idx_build_records_recipe ON build_records(recipe_id, created_at DESC);
CREATE INDEX idx_build_records_campaign ON build_records(campaign_id, created_at DESC);
CREATE INDEX idx_build_records_payload ON build_records(payload_id);
CREATE INDEX idx_issued_payloads_campaign ON issued_payloads(campaign_id, created_at DESC);
CREATE INDEX idx_issued_payloads_recipe ON issued_payloads(recipe_id);
CREATE INDEX idx_issued_payloads_status ON issued_payloads(status, created_at DESC);
CREATE INDEX idx_issued_payloads_key_status ON issued_payloads(key_id, status);
CREATE UNIQUE INDEX idx_payload_runs_session ON payload_runs(payload_id, session_id);
CREATE INDEX idx_payload_runs_payload ON payload_runs(payload_id);
CREATE INDEX idx_payload_runs_host ON payload_runs(host_id, received_at DESC);
CREATE INDEX idx_payload_observations_run ON payload_observations(run_id);
CREATE INDEX idx_payload_observations_payload ON payload_observations(payload_id, created_at DESC);
CREATE INDEX idx_payload_observations_host ON payload_observations(host_id, created_at DESC);
CREATE INDEX idx_beacon_hosts_last_seen ON beacon_hosts(last_seen_at DESC, id DESC);
CREATE INDEX idx_host_payload_links_payload ON host_payload_links(payload_id);
CREATE INDEX idx_host_identities_host ON host_identities(host_id);
CREATE INDEX idx_evidence_links_payload ON evidence_links(payload_id, category, received_at DESC);
CREATE INDEX idx_evidence_links_host ON evidence_links(host_id, received_at DESC);
CREATE INDEX idx_evidence_links_campaign ON evidence_links(campaign_id, received_at DESC);
CREATE INDEX idx_evidence_links_blob ON evidence_links(blob_sha256);
CREATE INDEX idx_campaign_events_campaign_created ON campaign_events(campaign_id, created_at);
CREATE INDEX idx_campaign_events_target_created ON campaign_events(target_id, created_at);
CREATE INDEX idx_campaign_send_jobs_campaign
  ON campaign_send_jobs(campaign_id, status, run_at);
CREATE INDEX idx_campaign_send_jobs_campaign_run_created
  ON campaign_send_jobs(campaign_id, run_at DESC, created_at DESC);
CREATE INDEX idx_campaign_send_jobs_due
  ON campaign_send_jobs(status, run_at);
CREATE INDEX idx_campaign_events_token ON campaign_events(token_id, created_at ASC);
CREATE INDEX idx_campaign_send_jobs_version
    ON campaign_send_jobs(campaign_id, schedule_version, kind, status);
CREATE INDEX idx_campaign_send_logs_campaign
ON campaign_send_logs(campaign_id, created_at);
CREATE INDEX idx_campaign_send_logs_target
ON campaign_send_logs(target_id);
CREATE INDEX idx_campaign_targets_campaign_created ON campaign_targets(campaign_id, created_at);
CREATE INDEX idx_campaign_targets_campaign_status ON campaign_targets(campaign_id, status, send_status, org_unit_id, created_at);
CREATE INDEX idx_campaign_targets_status_send ON campaign_targets(status, send_status);
CREATE INDEX idx_campaign_targets_claimed
ON campaign_targets(claim_at) WHERE send_status = 'claimed';
CREATE INDEX idx_campaign_targets_pending_created ON campaign_targets(campaign_id, send_status, status, created_at, id);
CREATE INDEX idx_campaign_targets_person ON campaign_targets(person_id);
CREATE INDEX idx_campaign_targets_roster_version ON campaign_targets(roster_version_id);
CREATE INDEX idx_campaign_tracking_tokens_campaign_target
  ON campaign_tracking_tokens(campaign_id, target_id);
CREATE INDEX idx_campaign_tracking_tokens_target
  ON campaign_tracking_tokens(target_id);
CREATE INDEX idx_campaign_tracking_tokens_parent
  ON campaign_tracking_tokens(parent_token_id);
CREATE INDEX idx_campaigns_code ON campaigns(code);
CREATE INDEX idx_campaigns_created_at ON campaigns(created_at);
CREATE INDEX idx_campaigns_org_unit ON campaigns(org_unit_id);
CREATE INDEX idx_campaigns_site_service ON campaigns(site_service_id);
CREATE INDEX idx_campaigns_build_recipe_id ON campaigns(build_recipe_id) WHERE build_recipe_id != '';
CREATE INDEX idx_drop_events_campaign ON drop_events(campaign_id, created_at);
CREATE INDEX idx_drop_events_created ON drop_events(created_at);
CREATE INDEX idx_email_bounces_last_bounced ON email_bounces(last_bounced_at DESC);
CREATE TABLE "drill_kits" (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('bundle', 'email', 'scenario')),
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  category TEXT NOT NULL DEFAULT 'general',
  channel TEXT NOT NULL DEFAULT '',
  difficulty TEXT NOT NULL DEFAULT '',
  accent_color TEXT NOT NULL DEFAULT '#2563eb',
  tags_json TEXT NOT NULL DEFAULT '[]',
  highlights_json TEXT NOT NULL DEFAULT '[]',
  email_snapshot_json TEXT NOT NULL DEFAULT '',
  scenario_snapshot_json TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL);
CREATE INDEX idx_drill_kits_kind_updated
  ON drill_kits(kind, updated_at DESC);
CREATE TABLE "mcp_tool_call_stats" (
  tool_name TEXT NOT NULL,
  tool_group TEXT NOT NULL,
  token_id TEXT NOT NULL DEFAULT '',
  call_count INTEGER NOT NULL DEFAULT 0,
  success_count INTEGER NOT NULL DEFAULT 0,
  error_count INTEGER NOT NULL DEFAULT 0,
  total_duration_ms INTEGER NOT NULL DEFAULT 0,
  last_called_at INTEGER,
  PRIMARY KEY (tool_name, token_id));
CREATE TABLE "site_callback_captures" (
  id TEXT PRIMARY KEY,
  site_service_id TEXT NOT NULL,
  rule_path TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL DEFAULT 'GET',
  request_path TEXT NOT NULL DEFAULT '/',
  query_json TEXT NOT NULL DEFAULT '{}',
  headers_json TEXT NOT NULL DEFAULT '{}',
  body_preview TEXT NOT NULL DEFAULT '',
  body_bytes INTEGER NOT NULL DEFAULT 0,
  body_truncated INTEGER NOT NULL DEFAULT 0 CHECK (body_truncated IN (0, 1)),
  content_type TEXT NOT NULL DEFAULT '',
  redacted_keys_json TEXT NOT NULL DEFAULT '[]',
  source_ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  referer TEXT NOT NULL DEFAULT '',
  origin TEXT NOT NULL DEFAULT '',
  campaign_id TEXT NOT NULL DEFAULT '',
  target_id TEXT NOT NULL DEFAULT '',
  token_id TEXT NOT NULL DEFAULT '',
  target_email TEXT NOT NULL DEFAULT '',
  attributed INTEGER NOT NULL DEFAULT 0 CHECK (attributed IN (0, 1)),
  created_at INTEGER NOT NULL);
CREATE INDEX idx_site_callback_captures_site_created
  ON site_callback_captures(site_service_id, created_at);
CREATE INDEX idx_site_callback_captures_campaign
  ON site_callback_captures(campaign_id, created_at);
CREATE INDEX idx_email_templates_created_at
  ON email_templates(created_at);
CREATE INDEX idx_email_templates_type_created_at
  ON email_templates(type, created_at);
CREATE INDEX idx_flow_sessions_active ON flow_sessions(status, last_active_at);
CREATE INDEX idx_flow_sessions_campaign ON flow_sessions(campaign_id);
CREATE INDEX idx_flow_sessions_target_active ON flow_sessions(target_id, last_active_at);
CREATE INDEX idx_llm_configs_created_at ON llm_configs(created_at);
CREATE INDEX idx_mcp_tokens_created_at ON mcp_tokens(created_at);
CREATE INDEX idx_notifications_created ON notifications(created_at);
CREATE INDEX idx_org_units_path ON org_units(path);
CREATE INDEX idx_roster_members_person ON roster_members(person_id);
CREATE INDEX idx_rosters_org_unit ON rosters(org_unit_id);
CREATE INDEX idx_rosters_updated_at ON rosters(updated_at);
CREATE INDEX idx_scenarios_status ON scenarios(status);
CREATE INDEX idx_site_hostnames_site ON site_hostnames(site_id);
CREATE INDEX idx_site_services_created_at
  ON site_services(created_at);
CREATE INDEX idx_site_visit_logs_created ON site_visit_logs(created_at);
CREATE INDEX idx_site_visit_logs_person
    ON site_visit_logs(person_id);
CREATE INDEX idx_site_visit_logs_site ON site_visit_logs(site_service_id, created_at);
CREATE INDEX idx_smtp_accounts_created_at
  ON smtp_accounts(created_at DESC);
CREATE UNIQUE INDEX idx_smtp_accounts_default
  ON smtp_accounts(is_default) WHERE is_default = 1;
CREATE INDEX idx_user_sessions_expires ON user_sessions(expires_at);
CREATE INDEX idx_user_sessions_user_status ON user_sessions(user_id, status);
CREATE UNIQUE INDEX ux_campaign_targets_active_address
ON campaign_targets(campaign_id, lower(trim(address))) WHERE status = 'active' OR send_status = 'sent';
CREATE UNIQUE INDEX ux_memberships_primary ON memberships(person_id) WHERE is_primary = 1;
CREATE UNIQUE INDEX ux_person_primary_address ON person_addresses(person_id) WHERE is_primary = 1;
CREATE UNIQUE INDEX ux_memberships_active_person_unit
		   ON memberships(person_id, org_unit_id) WHERE is_open = 1;
CREATE UNIQUE INDEX ux_org_units_parent_name ON org_units(parent_id, name);
CREATE UNIQUE INDEX ux_person_addresses_normalized
  ON person_addresses(lower(trim(address)));
-- Roster names are the handle CSV imports resolve by; the writer's
-- count-then-insert check needs this index as the concurrent-create authority
-- (see CreateRoster).
CREATE UNIQUE INDEX ux_rosters_name ON rosters(name);
CREATE UNIQUE INDEX ux_roster_versions_no
  ON roster_versions(roster_id, version_no);
CREATE TABLE "campaign_canary_targets" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  email TEXT NOT NULL,
  display_name TEXT NOT NULL DEFAULT '',
  smtp_account_id TEXT NOT NULL DEFAULT '',
  smtp_account_name TEXT NOT NULL DEFAULT '',
  send_status TEXT NOT NULL DEFAULT 'pending' CHECK (send_status IN ('pending', 'sent', 'failed')),
  send_error TEXT NOT NULL DEFAULT '',
  sent_at INTEGER,
  opened_at INTEGER,
  clicked_at INTEGER,
  qr_scanned_at INTEGER,
  visited_at INTEGER,
  downloaded_at INTEGER,
  submitted_at INTEGER,
  callback_at INTEGER,
  last_event_type TEXT NOT NULL DEFAULT '',
  last_event_at INTEGER,
  last_ip TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE);
CREATE INDEX idx_campaign_canary_targets_campaign
  ON campaign_canary_targets(campaign_id, created_at DESC);
CREATE TABLE "campaign_canary_tokens" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  canary_target_id TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  token_type TEXT NOT NULL CHECK (token_type IN ('open', 'click', 'qr', 'page')),
  parent_token_id TEXT,
  label TEXT NOT NULL DEFAULT '',
  expires_at INTEGER NOT NULL,
  first_seen_at INTEGER,
  last_seen_at INTEGER,
  created_at INTEGER NOT NULL,
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE,
  FOREIGN KEY (canary_target_id) REFERENCES campaign_canary_targets(id) ON DELETE CASCADE,
  FOREIGN KEY (parent_token_id) REFERENCES campaign_canary_tokens(id) ON DELETE CASCADE);
CREATE INDEX idx_campaign_canary_tokens_campaign
  ON campaign_canary_tokens(campaign_id);
CREATE INDEX idx_campaign_canary_tokens_target
  ON campaign_canary_tokens(canary_target_id);
CREATE INDEX idx_campaign_canary_tokens_parent
  ON campaign_canary_tokens(parent_token_id);
CREATE TABLE "campaign_canary_events" (
  id TEXT PRIMARY KEY,
  campaign_id TEXT NOT NULL,
  canary_target_id TEXT NOT NULL,
  token_id TEXT,
  event_type TEXT NOT NULL,
  page_id TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  metadata_json TEXT NOT NULL DEFAULT '{}',
  created_at INTEGER NOT NULL,
  FOREIGN KEY (campaign_id) REFERENCES campaigns(id) ON DELETE CASCADE,
  FOREIGN KEY (canary_target_id) REFERENCES campaign_canary_targets(id) ON DELETE CASCADE);
CREATE INDEX idx_campaign_canary_events_campaign_created
  ON campaign_canary_events(campaign_id, created_at DESC);
CREATE INDEX idx_campaign_canary_events_target
  ON campaign_canary_events(canary_target_id, created_at DESC);
CREATE INDEX idx_perf_ce_day_rollup
  ON campaign_events(created_at, event_type, created_date, target_id)
  WHERE scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ('email_sent','email_opened','link_clicked','qr_scanned','form_submitted');
CREATE INDEX idx_perf_ct_campaign_active_created
  ON campaign_targets(campaign_id, status, created_at);
CREATE INDEX idx_perf_ct_org_status_camp
  ON campaign_targets(org_unit_id, status, campaign_id, send_status, id);
CREATE INDEX idx_perf_ct_orphan_addr
  ON campaign_targets(lower(trim(address))) WHERE person_id = '';
CREATE INDEX idx_perf_persons_display
  ON persons(display_name, id);
CREATE INDEX idx_perf_svl_orphan_email
  ON site_visit_logs(lower(trim(target_email))) WHERE person_id = '' AND target_email != '';
CREATE INDEX idx_perf_mem_active_org
  ON memberships(org_unit_id, valid_from, valid_to, person_id);
CREATE INDEX idx_perf_mem_active_person
  ON memberships(person_id, is_primary DESC, valid_from ASC, id ASC, valid_to, org_unit_id, tags);
CREATE INDEX idx_perf_pa_person_primary
  ON person_addresses(person_id, is_primary DESC, created_at ASC, id ASC, address);
CREATE INDEX idx_perf_csl_smtp_action_status
  ON campaign_send_logs(smtp_account_id, action, status);
CREATE INDEX idx_perf_campaigns_smtp_account
  ON campaigns(smtp_account_id);
CREATE INDEX idx_perf_campaigns_email_template
  ON campaigns(email_template_id);
CREATE INDEX idx_perf_ce_form_sub
  ON campaign_events(campaign_id, created_at, target_id)
  WHERE event_type = 'form_submitted' AND scanner_suspected = 0 AND invalid_token_suspected = 0;
CREATE INDEX idx_scenario_transitions_scenario
  ON scenario_transitions(scenario_id, priority DESC);
CREATE INDEX idx_perf_csl_status_created
  ON campaign_send_logs(status, created_at, action, smtp_account_id);
CREATE INDEX idx_perf_campaigns_smtp_pool
  ON campaigns(smtp_pool_id);
CREATE INDEX idx_perf_audit_logs_action_created
  ON audit_logs(action, created_at DESC);
CREATE INDEX idx_perf_audit_logs_res_created
  ON audit_logs(resource_type, created_at DESC);
CREATE INDEX idx_perf_scc_site_attr_created
  ON site_callback_captures(site_service_id, attributed, created_at);
CREATE INDEX idx_perf_st_from_page_priority
  ON scenario_transitions(from_page_id, priority ASC);
CREATE INDEX idx_perf_site_services_updated
  ON site_services(updated_at);
CREATE INDEX idx_perf_scenarios_updated
  ON scenarios(updated_at);
CREATE INDEX idx_perf_campaigns_status_created
  ON campaigns(status, created_at);
CREATE INDEX idx_perf_notif_type_created
  ON notifications(type, created_at);
CREATE INDEX idx_perf_notif_read_created_level
  ON notifications(read, created_at, level);
CREATE INDEX idx_perf_svl_site_target_email
  ON site_visit_logs(site_service_id, target_email);
CREATE INDEX idx_perf_ce_recent_hits
  ON campaign_events(campaign_id, created_at)
  WHERE scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ('form_submitted','file_downloaded','payload_executed','link_clicked','qr_scanned','email_opened');
CREATE INDEX idx_perf_ce_page_flow
  ON campaign_events(campaign_id, target_id, created_at, event_type, path)
  WHERE scanner_suspected = 0 AND invalid_token_suspected = 0 AND event_type IN ('page_visited','form_submitted');
CREATE INDEX idx_perf_ce_scanner
  ON campaign_events(campaign_id, target_id, event_type)
  WHERE scanner_suspected = 1 AND invalid_token_suspected = 0;
CREATE INDEX idx_perf_ce_geo_ip
  ON campaign_events(campaign_id, ip, event_type, target_id)
  WHERE scanner_suspected = 0 AND invalid_token_suspected = 0 AND ip != '' AND event_type IN ('link_clicked','qr_scanned','page_link_clicked','file_downloaded','form_submitted','flow_completed','payload_executed');
CREATE INDEX idx_perf_user_sessions_revoked
  ON user_sessions(revoked_at) WHERE status = 'revoked' AND revoked_at IS NOT NULL;
CREATE INDEX idx_perf_eta_attachment
  ON email_template_attachments(attachment_id);
CREATE INDEX idx_perf_campaigns_live
  ON campaigns(archived_at, status, updated_at DESC);
CREATE INDEX idx_perf_site_services_status_updated
  ON site_services(status, updated_at DESC);
CREATE INDEX idx_perf_csj_failed_finished
  ON campaign_send_jobs(status, finished_at DESC) WHERE status = 'failed' AND finished_at IS NOT NULL;
CREATE INDEX idx_perf_scenarios_entry_page
  ON scenarios(entry_page_id) WHERE entry_page_id != '';
CREATE INDEX idx_perf_smtp_pool_members_account
  ON smtp_pool_members(smtp_account_id);
