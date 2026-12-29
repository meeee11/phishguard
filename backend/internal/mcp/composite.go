package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"unicode/utf8"

	"phishguard/internal/redact"
)

func callJSON(ctx context.Context, call InternalCaller, method, path string, q url.Values, body any, expectedRoute string) (any, int, string) {
	status, _, respBody := call(ctx, Request{
		Method:        method,
		Path:          path,
		Query:         q,
		Body:          body,
		ExpectedRoute: expectedRoute,
	})
	if status < 200 || status >= 300 {
		return nil, status, string(respBody)
	}
	if len(respBody) == 0 {
		return map[string]any{}, status, ""
	}
	var out any
	if err := json.Unmarshal(respBody, &out); err != nil {
		return string(respBody), status, ""
	}
	return out, status, ""
}

func compactAssetRows(raw any, keep []string) map[string]any {
	var (
		rows  []any
		total any
	)
	switch v := raw.(type) {
	case []any:
		rows = v
		total = len(v)
	case map[string]any:
		rows, _ = v["data"].([]any)
		if t, ok := v["total"]; ok {
			total = t
		}
	default:
		return map[string]any{"total": 0, "items": []any{}}
	}
	items := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		row, ok := r.(map[string]any)
		if !ok {
			continue
		}
		slim := make(map[string]any, len(keep))
		for _, k := range keep {
			if v, exists := row[k]; exists && v != "" && v != nil {
				slim[k] = v
			} else if k == "member_count" {
				if members, ok := row["members"].([]any); ok {
					slim[k] = len(members)
				}
			}
		}
		items = append(items, slim)
	}
	if total == nil {
		total = len(items)
	}
	return map[string]any{"total": total, "items": items}
}

func runDrillOverview(ctx context.Context, call InternalCaller, _ Args) callToolResult {
	settings, hasSettings := mcpSettingsFromContext(ctx)
	allowGroup := func(g string) bool { return !hasSettings || settings.GroupAllowed(g) }
	q20 := url.Values{"page": {"1"}, "page_size": {"20"}}
	q10 := url.Values{"page": {"1"}, "page_size": {"10"}}

	var (
		mu            sync.Mutex
		wg            sync.WaitGroup
		out           = map[string]any{}
		assets        = map[string]any{}
		partialErrors = map[string]any{}
	)
	recordPartialErr := func(key string, status int, errBody string) {
		if status >= 200 && status < 300 {
			return
		}
		msg := strings.TrimSpace(errBody)
		if msg == "" {
			msg = http.StatusText(status)
		}
		mu.Lock()
		partialErrors[key] = map[string]any{"status": status, "error": msg}
		mu.Unlock()
	}
	spawn := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}

	if allowGroup("dashboard") {
		spawn(func() {
			readiness, st, eb := callJSON(ctx, call, http.MethodGet, "/api/dashboard/readiness", nil, nil, "GET /api/dashboard/readiness")
			recordPartialErr("readiness", st, eb)
			mu.Lock()
			out["readiness"] = readiness
			mu.Unlock()
		})
	}
	if allowGroup("ops") {
		spawn(func() {
			ops, st, eb := callJSON(ctx, call, http.MethodGet, "/api/operations/status", nil, nil, "GET /api/operations/status")
			recordPartialErr("ops", st, eb)
			mu.Lock()
			out["ops"] = ops
			mu.Unlock()
		})
	}
	if allowGroup("settings") {
		spawn(func() {
			mcpCfg, st, eb := callJSON(ctx, call, http.MethodGet, "/api/settings/mcp", nil, nil, "GET /api/settings/mcp")
			recordPartialErr("mcp", st, eb)
			mu.Lock()
			out["mcp"] = mcpCfg
			mu.Unlock()
		})
	}
	if allowGroup("smtp") {
		spawn(func() {
			smtpRaw, st, eb := callJSON(ctx, call, http.MethodGet, "/api/smtp-accounts", q20, nil, "GET /api/smtp-accounts")
			recordPartialErr("smtp_accounts", st, eb)
			mu.Lock()
			assets["smtp_accounts"] = compactAssetRows(smtpRaw, []string{"id", "name", "mode", "from_address", "status", "last_test_ok", "is_default"})
			mu.Unlock()
		})
		spawn(func() {
			poolsRaw, st, eb := callJSON(ctx, call, http.MethodGet, "/api/smtp-pools", nil, nil, "GET /api/smtp-pools")
			recordPartialErr("smtp_pools", st, eb)
			mu.Lock()
			assets["smtp_pools"] = compactAssetRows(poolsRaw, []string{"id", "name", "strategy", "member_count"})
			mu.Unlock()
		})
	}
	if allowGroup("sites") {
		spawn(func() {
			sitesRaw, st, eb := callJSON(ctx, call, http.MethodGet, "/api/site-services", q20, nil, "GET /api/site-services")
			recordPartialErr("sites", st, eb)
			mu.Lock()
			assets["sites"] = compactAssetRows(sitesRaw, []string{"id", "name", "serving_mode", "status", "public_url", "bind_addr", "port", "scenario_id"})
			mu.Unlock()
		})
	}
	if allowGroup("scenarios") {
		spawn(func() {
			scenariosRaw, st, eb := callJSON(ctx, call, http.MethodGet, "/api/scenarios/catalog", q20, nil, "GET /api/scenarios/catalog")
			recordPartialErr("scenarios", st, eb)
			mu.Lock()
			assets["scenarios"] = compactAssetRows(scenariosRaw, []string{"id", "name", "status", "entry_path", "page_count", "transition_count"})
			mu.Unlock()
		})
	}
	if allowGroup("templates") {
		spawn(func() {
			templatesRaw, st, eb := callJSON(ctx, call, http.MethodGet, "/api/email-templates", q20, nil, "GET /api/email-templates")
			recordPartialErr("templates", st, eb)
			mu.Lock()
			assets["templates"] = compactAssetRows(templatesRaw, []string{"id", "name", "subject", "type", "status"})
			mu.Unlock()
		})
	}
	if allowGroup("rosters") {
		spawn(func() {
			rostersRaw, st, eb := callJSON(ctx, call, http.MethodGet, "/api/rosters", q20, nil, "GET /api/rosters")
			recordPartialErr("rosters", st, eb)
			mu.Lock()
			assets["rosters"] = compactAssetRows(rostersRaw, []string{"id", "name", "latest_version_no", "version_count"})
			mu.Unlock()
		})
	}
	if allowGroup("campaigns") {
		spawn(func() {
			campaignsRaw, st, eb := callJSON(ctx, call, http.MethodGet, "/api/campaigns", q10, nil, "GET /api/campaigns")
			recordPartialErr("recent_campaigns", st, eb)
			mu.Lock()
			out["recent_campaigns"] = compactAssetRows(campaignsRaw, []string{"id", "name", "status", "target_count", "sent_count", "opened_count", "clicked_count", "submitted_count", "scheduled_at"})
			mu.Unlock()
		})
	}
	wg.Wait()
	out["assets"] = assets
	if len(partialErrors) > 0 {
		out["partial_errors"] = partialErrors
	}
	b, _ := json.Marshal(out)
	return callText(string(b), false, out)
}

func campaignIsFinishedOrArchived(raw any) (bool, string) {
	m, ok := raw.(map[string]any)
	if !ok {
		return false, ""
	}
	if arch, ok := m["archived_at"]; ok && arch != nil {
		if n, ok := arch.(float64); ok && n > 0 {
			return true, "archived"
		}
	}
	st, _ := m["status"].(string)
	st = strings.ToLower(strings.TrimSpace(st))
	if st == "completed" || st == "cancelled" {
		return true, st
	}
	return false, st
}

func runCampaignSummary(ctx context.Context, call InternalCaller, args Args) callToolResult {
	rawCID := args.String("campaign_id")
	if err := validatePathParam("campaign_id", rawCID); err != nil {
		return callText("bad arguments: "+err.Error(), true, nil)
	}
	cid := url.PathEscape(rawCID)
	camp, status, errBody := callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid, nil, nil, "GET /api/campaigns/{campaign_id}")
	if status < 200 || status >= 300 {
		if errBody == "" {
			errBody = http.StatusText(status)
		}
		return callText(errBody, true, nil)
	}

	var (
		mu                     sync.Mutex
		wg                     sync.WaitGroup
		precheck, funnel, jobs any
		partialErrors          = map[string]any{}
	)
	recordErr := func(key string, st int, eb string) {
		if st >= 200 && st < 300 {
			return
		}
		msg := strings.TrimSpace(eb)
		if msg == "" {
			msg = http.StatusText(st)
		}
		mu.Lock()
		partialErrors[key] = map[string]any{"status": st, "error": msg}
		mu.Unlock()
	}
	if finished, reason := campaignIsFinishedOrArchived(camp); finished {
		precheck = map[string]any{"skipped": true, "reason": "not applicable for " + reason + " campaign"}
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var st int
			var eb string
			precheck, st, eb = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/precheck", nil, nil, "GET /api/campaigns/{campaign_id}/precheck")
			recordErr("precheck", st, eb)
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		var st int
		var eb string
		funnel, st, eb = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/funnel", nil, nil, "GET /api/campaigns/{campaign_id}/funnel")
		recordErr("funnel", st, eb)
	}()
	go func() {
		defer wg.Done()
		var st int
		var eb string
		jobs, st, eb = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/jobs", nil, nil, "GET /api/campaigns/{campaign_id}/jobs")
		recordErr("jobs", st, eb)
	}()
	wg.Wait()

	out := map[string]any{
		"campaign": camp,
		"precheck": precheck,
		"funnel":   funnel,
		"jobs":     jobs,
	}
	if len(partialErrors) > 0 {
		out["partial_errors"] = partialErrors
	}
	b, _ := json.Marshal(out)
	return callText(string(b), false, out)
}

func maskFieldValue(raw any) any {
	s, ok := raw.(string)
	if !ok {
		return raw
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || strings.HasPrefix(trimmed, "***") || strings.EqualFold(trimmed, "[redacted]") {
		return s
	}
	return fmt.Sprintf("*** (%d chars)", utf8.RuneCountInString(s))
}

func maskFieldsMap(m map[string]any) {
	for k, v := range m {
		if redact.IsSensitiveField(k) {
			m[k] = maskFieldValue(v)
		}
	}
}

func maskFormSubmissionsPayload(raw any) any {
	root, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	maskSubmissionRows := func(rows []any) {
		for _, item := range rows {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if fields, ok := row["fields"].(map[string]any); ok {
				maskFieldsMap(fields)
			}
			if pages, ok := row["pages"].([]any); ok {
				for _, pItem := range pages {
					if pg, ok := pItem.(map[string]any); ok {
						if pf, ok := pg["fields"].(map[string]any); ok {
							maskFieldsMap(pf)
						}
					}
				}
			}
			if steps, ok := row["steps"].([]any); ok {
				for _, stItem := range steps {
					if step, ok := stItem.(map[string]any); ok {
						if sf, ok := step["fields"].(map[string]any); ok {
							maskFieldsMap(sf)
						}
					}
				}
			}
		}
	}
	if rows, ok := root["submissions"].([]any); ok {
		maskSubmissionRows(rows)
	}
	if rows, ok := root["data"].([]any); ok {
		maskSubmissionRows(rows)
	}
	if vars, ok := root["variables"].(map[string]any); ok {
		maskFieldsMap(vars)
	}
	return root
}

func maskMetadataJSONString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed[0] != '{' {
		return raw
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil || obj == nil {
		return raw
	}
	maskFieldsMap(obj)
	for _, nestedKey := range []string{"fields", "page_fields", "submitted_fields", "variables"} {
		if m, ok := obj[nestedKey].(map[string]any); ok {
			maskFieldsMap(m)
		}
	}
	if steps, ok := obj["steps"].([]any); ok {
		for _, st := range steps {
			if sm, ok := st.(map[string]any); ok {
				if sf, ok := sm["fields"].(map[string]any); ok {
					maskFieldsMap(sf)
				}
			}
		}
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return string(b)
}

func maskEventMetadataPayload(raw any) any {
	maskRows := func(rows []any) {
		for _, item := range rows {
			rm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			for _, key := range []string{"metadata_json", "metadata"} {
				if s, ok := rm[key].(string); ok && s != "" {
					rm[key] = maskMetadataJSONString(s)
				} else if m, ok := rm[key].(map[string]any); ok {
					maskFieldsMap(m)
					if f, ok := m["fields"].(map[string]any); ok {
						maskFieldsMap(f)
					}
				}
			}
		}
	}
	if rows, ok := raw.([]any); ok {
		maskRows(rows)
		return rows
	}
	root, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	for _, listKey := range []string{"data", "items", "events"} {
		if rows, ok := root[listKey].([]any); ok {
			maskRows(rows)
		}
	}
	return root
}

func maskSensitiveToolResult(toolName string, res callToolResult) callToolResult {
	if res.IsError {
		return res
	}
	var maskFn func(any) any
	switch toolName {
	case "campaigns_form_submissions", "persons_submissions", "flow_status":
		maskFn = maskFormSubmissionsPayload
	case "campaigns_target_events", "flow_journey", "sites_timeline":
		maskFn = maskEventMetadataPayload
	default:
		return res
	}
	var raw any
	if res.StructuredContent != nil {
		raw = res.StructuredContent
	} else if len(res.Content) > 0 && res.Content[0].Text != "" {
		if err := json.Unmarshal([]byte(res.Content[0].Text), &raw); err != nil {
			return res
		}
	} else {
		return res
	}
	masked := maskFn(raw)
	b, err := json.Marshal(masked)
	if err != nil {
		return res
	}
	structured := res.StructuredContent
	if _, ok := masked.(map[string]any); ok {
		structured = masked
	}
	return callText(string(b), false, structured)
}

func runCampaignDebrief(ctx context.Context, call InternalCaller, args Args) callToolResult {
	rawCID := args.String("campaign_id")
	if err := validatePathParam("campaign_id", rawCID); err != nil {
		return callText("bad arguments: "+err.Error(), true, nil)
	}
	includeSubs := true
	if args.Has("include_submissions") {
		includeSubs = args.Bool("include_submissions")
	}
	subLimit := args.Int("submission_limit")
	if subLimit <= 0 {
		subLimit = 50
	} else if subLimit > 100 {
		subLimit = 100
	}
	cid := url.PathEscape(rawCID)

	var (
		wg          sync.WaitGroup
		reportRaw   any
		repStatus   int
		repErrBody  string
		subsRaw     any
		subsStatus  int
		subsErrBody string
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		q := url.Values{"format": {"json"}, "download": {"0"}}
		reportRaw, repStatus, repErrBody = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/report", q, nil, "GET /api/campaigns/{campaign_id}/report")
	}()
	if includeSubs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := url.Values{"page": {"1"}, "page_size": {fmt.Sprintf("%d", subLimit)}, "mode": {"target"}}
			subsRaw, subsStatus, subsErrBody = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/form-submissions", q, nil, "GET /api/campaigns/{campaign_id}/form-submissions")
		}()
	}
	wg.Wait()

	if repStatus < 200 || repStatus >= 300 {
		if strings.TrimSpace(repErrBody) == "" {
			repErrBody = http.StatusText(repStatus)
		}
		return callText(repErrBody, true, nil)
	}
	out := map[string]any{
		"report": reportRaw,
	}
	if includeSubs {
		if subsStatus >= 200 && subsStatus < 300 {
			out["submissions_masked"] = true
			out["form_submissions"] = maskFormSubmissionsPayload(subsRaw)
		} else {
			errMsg := strings.TrimSpace(subsErrBody)
			if errMsg == "" {
				errMsg = http.StatusText(subsStatus)
			}
			out["submissions_masked"] = false
			out["partial_errors"] = map[string]any{
				"form_submissions": map[string]any{"status": subsStatus, "error": errMsg},
			}
		}
	}
	b, _ := json.Marshal(out)
	return callText(string(b), false, out)
}

func runAudiencePrepareRoster(ctx context.Context, call InternalCaller, args Args) callToolResult {
	if settings, ok := mcpSettingsFromContext(ctx); ok && (!settings.GroupAllowed("persons") || !settings.GroupAllowed("rosters")) {
		return callText("Refused: audience_prepare_roster requires both 'persons' and 'rosters' MCP tool groups to be enabled.", true, nil)
	}
	rosterName := strings.TrimSpace(args.String("roster_name"))
	rosterID := strings.TrimSpace(args.String("roster_id"))
	if rosterName == "" && rosterID == "" {
		return callText("bad arguments: provide roster_name (creates or appends by name) or roster_id", true, nil)
	}
	rawPeople, ok := args.Raw("people").([]any)
	if !ok || len(rawPeople) == 0 {
		return callText("bad arguments: people must be a non-empty array of person objects", true, nil)
	}
	people := make([]any, 0, len(rawPeople))
	for _, item := range rawPeople {
		switch v := item.(type) {
		case string:
			if email := strings.TrimSpace(v); email != "" {
				people = append(people, map[string]any{"email": email})
			}
		default:
			people = append(people, item)
		}
	}
	if len(people) == 0 {
		return callText("bad arguments: people contains no valid entries", true, nil)
	}

	importBody := map[string]any{
		"people": people,
	}
	if rosterName != "" {
		importBody["roster_name"] = rosterName
	}
	if rosterID != "" {
		importBody["roster_id"] = rosterID
	}
	if note := strings.TrimSpace(args.String("note")); note != "" {
		importBody["note"] = note
	}
	if pm := strings.TrimSpace(args.String("placement_mode")); pm != "" {
		importBody["placement_mode"] = pm
	}

	// Derive a deterministic, token-scoped command_id for Step 1 (/api/persons/import)
	// so retrying after a Step 2 publish failure replays Step 1 without duplicating
	// roster versions and distinct MCP tokens never collide in shared.Commands.
	var impQuery url.Values
	if cmdID := strings.TrimSpace(args.String("command_id")); cmdID != "" {
		tokID := mcpTokenIDFromContext(ctx)
		sum := sha256.Sum256([]byte(tokID + "\x00" + cmdID))
		derived := "mcp-apr:" + hex.EncodeToString(sum[:16])
		impQuery = url.Values{"command_id": {derived}}
	}
	impRaw, impStatus, impErr := callJSON(ctx, call, http.MethodPost, "/api/persons/import", impQuery, importBody, "POST /api/persons/import")
	if impStatus < 200 || impStatus >= 300 {
		if strings.TrimSpace(impErr) == "" {
			impErr = http.StatusText(impStatus)
		}
		return callText(impErr, true, nil)
	}
	impMap, _ := impRaw.(map[string]any)
	versionID, _ := impMap["version_id"].(string)
	out := map[string]any{
		"roster_id":         impMap["roster_id"],
		"roster_version_id": versionID,
		"version_no":        impMap["version_no"],
		"created":           impMap["created"],
		"updated":           impMap["updated"],
		"unplaced":          impMap["unplaced"],
		"member_count":      impMap["member_count"],
		"closed_placements": impMap["closed_placements"],
		"published":         false,
	}

	publish := true
	if args.Has("publish") {
		publish = args.Bool("publish")
	}
	if publish && versionID != "" {
		pubPath := "/api/roster-versions/" + url.PathEscape(versionID) + "/publish"
		_, pubStatus, pubErr := callJSON(ctx, call, http.MethodPost, pubPath, nil, nil, "POST /api/roster-versions/{version_id}/publish")
		if pubStatus < 200 || pubStatus >= 300 {
			if strings.TrimSpace(pubErr) == "" {
				pubErr = http.StatusText(pubStatus)
			}
			out["publish_error"] = pubErr
			b, _ := json.Marshal(out)
			return callText(string(b), true, out)
		}
		out["published"] = true
	}
	b, _ := json.Marshal(out)
	return callText(string(b), false, out)
}
