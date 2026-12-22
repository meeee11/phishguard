package sqlite

import (
	"context"
	"database/sql"
	"fmt"
)

type runtimePerfIndex struct{ table, name, stmt string }

const (
	funnelEventTypes = `'email_opened','link_clicked','qr_scanned','input_focused','input_blurred','input_typed','button_clicked','page_link_clicked','file_downloaded','form_submitted'`
	dayRollupTypes   = `'email_sent','email_opened','link_clicked','qr_scanned','form_submitted'`
	recentHitTypes   = `'form_submitted','file_downloaded','payload_executed','link_clicked','qr_scanned','email_opened'`
)

// runtimePerfIndexes are additive secondary indexes applied idempotently after Migrate.
var runtimePerfIndexes = []runtimePerfIndex{
	{"campaign_events", "idx_perf_ce_funnel", `CREATE INDEX IF NOT EXISTS idx_perf_ce_funnel ON campaign_events(campaign_id, target_id, event_type, created_date) WHERE scanner_suspected = 0 AND event_type IN (` + funnelEventTypes + `)`},
	{"campaign_events_archive", "idx_perf_cea_funnel", `CREATE INDEX IF NOT EXISTS idx_perf_cea_funnel ON campaign_events_archive(campaign_id, target_id, event_type, created_date) WHERE scanner_suspected = 0 AND event_type IN (` + funnelEventTypes + `)`},
	{"campaign_events", "idx_perf_ce_day_rollup", `CREATE INDEX IF NOT EXISTS idx_perf_ce_day_rollup ON campaign_events(created_at, event_type, created_date) WHERE scanner_suspected = 0 AND event_type IN (` + dayRollupTypes + `)`},
	{"campaign_events_archive", "idx_perf_cea_day_rollup", `CREATE INDEX IF NOT EXISTS idx_perf_cea_day_rollup ON campaign_events_archive(created_at, event_type, created_date) WHERE scanner_suspected = 0 AND event_type IN (` + dayRollupTypes + `)`},
	{"campaign_targets", "idx_perf_ct_org_status_camp", `CREATE INDEX IF NOT EXISTS idx_perf_ct_org_status_camp ON campaign_targets(org_unit_id, status, campaign_id, send_status, id)`},
	{"campaign_targets", "idx_perf_ct_orphan_addr", `CREATE INDEX IF NOT EXISTS idx_perf_ct_orphan_addr ON campaign_targets(lower(trim(address))) WHERE person_id = ''`},
	{"persons", "idx_perf_persons_display", `CREATE INDEX IF NOT EXISTS idx_perf_persons_display ON persons(display_name, id)`},
	{"site_visit_logs", "idx_perf_svl_orphan_email", `CREATE INDEX IF NOT EXISTS idx_perf_svl_orphan_email ON site_visit_logs(lower(trim(target_email))) WHERE person_id = '' AND target_email != ''`},
	{"memberships", "idx_perf_mem_active_org", `CREATE INDEX IF NOT EXISTS idx_perf_mem_active_org ON memberships(org_unit_id, valid_from, valid_to, person_id)`},
	{"memberships", "idx_perf_mem_active_person", `CREATE INDEX IF NOT EXISTS idx_perf_mem_active_person ON memberships(person_id, is_primary DESC, valid_from ASC, id ASC, valid_to, org_unit_id, tags)`},
	{"person_addresses", "idx_perf_pa_person_primary", `CREATE INDEX IF NOT EXISTS idx_perf_pa_person_primary ON person_addresses(person_id, is_primary DESC, created_at ASC, id ASC, address)`},
	{"campaign_send_logs", "idx_perf_csl_smtp_action_status", `CREATE INDEX IF NOT EXISTS idx_perf_csl_smtp_action_status ON campaign_send_logs(smtp_account_id, action, status)`},
	{"campaigns", "idx_perf_campaigns_smtp_account", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_smtp_account ON campaigns(smtp_account_id)`},
	{"campaigns", "idx_perf_campaigns_email_template", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_email_template ON campaigns(email_template_id)`},
	{"campaign_events", "idx_perf_ce_form_sub", `CREATE INDEX IF NOT EXISTS idx_perf_ce_form_sub ON campaign_events(campaign_id, created_at, target_id) WHERE event_type = 'form_submitted' AND scanner_suspected = 0`},
	{"campaign_events_archive", "idx_perf_cea_form_sub", `CREATE INDEX IF NOT EXISTS idx_perf_cea_form_sub ON campaign_events_archive(campaign_id, created_at, target_id) WHERE event_type = 'form_submitted' AND scanner_suspected = 0`},
	{"campaign_events", "idx_perf_ce_scanner_flag", `CREATE INDEX IF NOT EXISTS idx_perf_ce_scanner_flag ON campaign_events(campaign_id, event_type, created_at) WHERE scanner_suspected = 1`},
	{"campaign_events_archive", "idx_perf_cea_scanner_flag", `CREATE INDEX IF NOT EXISTS idx_perf_cea_scanner_flag ON campaign_events_archive(campaign_id, event_type, created_at) WHERE scanner_suspected = 1`},
	{"beacon_victims", "idx_beacon_victims_last_seen", `CREATE INDEX IF NOT EXISTS idx_beacon_victims_last_seen ON beacon_victims(last_seen_at DESC, id DESC)`},
	{"beacon_victims", "idx_beacon_victims_payload", `CREATE INDEX IF NOT EXISTS idx_beacon_victims_payload ON beacon_victims(payload_id) WHERE payload_id != ''`},
	{"scenario_transitions", "idx_scenario_transitions_scenario", `CREATE INDEX IF NOT EXISTS idx_scenario_transitions_scenario ON scenario_transitions(scenario_id)`},
	{"audit_logs", "idx_audit_logs_resource_type", `CREATE INDEX IF NOT EXISTS idx_audit_logs_resource_type ON audit_logs(resource_type)`},
	{"campaign_send_logs", "idx_perf_csl_status_created", `CREATE INDEX IF NOT EXISTS idx_perf_csl_status_created ON campaign_send_logs(status, created_at)`},
	{"campaigns", "idx_perf_campaigns_smtp_pool", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_smtp_pool ON campaigns(smtp_pool_id)`},
	{"audit_logs", "idx_perf_audit_logs_action_created", `CREATE INDEX IF NOT EXISTS idx_perf_audit_logs_action_created ON audit_logs(action, created_at DESC)`},
	{"audit_logs", "idx_perf_audit_logs_res_created", `CREATE INDEX IF NOT EXISTS idx_perf_audit_logs_res_created ON audit_logs(resource_type, created_at DESC)`},
	{"site_callback_captures", "idx_perf_scc_site_attr_created", `CREATE INDEX IF NOT EXISTS idx_perf_scc_site_attr_created ON site_callback_captures(site_service_id, attributed, created_at DESC)`},
	{"campaign_events", "idx_perf_ce_form_sub_created", `CREATE INDEX IF NOT EXISTS idx_perf_ce_form_sub_created ON campaign_events(created_at) WHERE event_type = 'form_submitted' AND scanner_suspected = 0`},
	{"scenario_transitions", "idx_perf_st_from_page_priority", `CREATE INDEX IF NOT EXISTS idx_perf_st_from_page_priority ON scenario_transitions(from_page_id, priority ASC)`},
	{"site_services", "idx_perf_site_services_updated", `CREATE INDEX IF NOT EXISTS idx_perf_site_services_updated ON site_services(updated_at DESC)`},
	{"scenarios", "idx_perf_scenarios_updated", `CREATE INDEX IF NOT EXISTS idx_perf_scenarios_updated ON scenarios(updated_at DESC)`},
	{"campaigns", "idx_perf_campaigns_status_created", `CREATE INDEX IF NOT EXISTS idx_perf_campaigns_status_created ON campaigns(status, created_at DESC)`},
	{"notifications", "idx_perf_notif_type_created", `CREATE INDEX IF NOT EXISTS idx_perf_notif_type_created ON notifications(type, created_at DESC)`},
	{"notifications", "idx_perf_notif_read_created_level", `CREATE INDEX IF NOT EXISTS idx_perf_notif_read_created_level ON notifications(read, created_at DESC, level)`},
	{"site_visit_logs", "idx_perf_svl_site_target_email", `CREATE INDEX IF NOT EXISTS idx_perf_svl_site_target_email ON site_visit_logs(site_service_id, target_email)`},
	{"campaign_events", "idx_perf_ce_recent_hits", `CREATE INDEX IF NOT EXISTS idx_perf_ce_recent_hits ON campaign_events(campaign_id, created_at DESC) WHERE scanner_suspected = 0 AND event_type IN (` + recentHitTypes + `)`},
	{"campaign_events", "idx_perf_ce_page_flow", `CREATE INDEX IF NOT EXISTS idx_perf_ce_page_flow ON campaign_events(campaign_id, event_type, target_id, created_at) WHERE scanner_suspected = 0 AND event_type IN ('page_visited','form_submitted')`},
	{"campaign_events_archive", "idx_perf_cea_page_flow", `CREATE INDEX IF NOT EXISTS idx_perf_cea_page_flow ON campaign_events_archive(campaign_id, event_type, target_id, created_at) WHERE scanner_suspected = 0 AND event_type IN ('page_visited','form_submitted')`},
	{"user_sessions", "idx_perf_user_sessions_expires", `CREATE INDEX IF NOT EXISTS idx_perf_user_sessions_expires ON user_sessions(expires_at)`},
	{"user_sessions", "idx_perf_user_sessions_revoked", `CREATE INDEX IF NOT EXISTS idx_perf_user_sessions_revoked ON user_sessions(revoked_at) WHERE status = 'revoked' AND revoked_at IS NOT NULL`},
	{"email_template_attachments", "idx_perf_eta_attachment", `CREATE INDEX IF NOT EXISTS idx_perf_eta_attachment ON email_template_attachments(attachment_id)`},
}

func ensureRuntimePerfIndexes(ctx context.Context, db *sql.DB) error {
	tables := make(map[string]struct{}, 48)
	indexes := make(map[string]struct{}, 96)
	err := forEachRow(ctx, db, `SELECT type, name FROM sqlite_master WHERE type IN ('table', 'index')`, nil, func(r rowScanner) error {
		var kind, name string
		if err := r.Scan(&kind, &name); err != nil {
			return err
		}
		if kind == "table" {
			tables[name] = struct{}{}
		} else {
			indexes[name] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("runtime perf indexes: inspect sqlite_master: %w", err)
	}

	var obsolete []string
	for _, oldName := range []string{"idx_perf_mem_open_org", "idx_perf_mem_open_person"} {
		if _, ok := indexes[oldName]; ok {
			obsolete = append(obsolete, oldName)
		}
	}

	var pending []runtimePerfIndex
	for _, idx := range runtimePerfIndexes {
		if _, ok := tables[idx.table]; !ok {
			continue
		}
		if _, ok := indexes[idx.name]; !ok {
			pending = append(pending, idx)
		}
	}
	if len(pending) == 0 && len(obsolete) == 0 {
		return nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("runtime perf indexes: begin tx: %w", err)
	}
	defer tx.Rollback()
	for _, oldName := range obsolete {
		if _, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS `+oldName); err != nil {
			return fmt.Errorf("drop obsolete perf index %s: %w", oldName, err)
		}
	}
	for _, idx := range pending {
		if _, err := tx.ExecContext(ctx, idx.stmt); err != nil {
			return fmt.Errorf("runtime perf index %s: %w", idx.name, err)
		}
	}
	return tx.Commit()
}
