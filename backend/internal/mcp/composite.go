package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"unicode/utf8"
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
	m, ok := raw.(map[string]any)
	if !ok {
		return map[string]any{"total": 0, "items": []any{}}
	}
	rows, _ := m["data"].([]any)
	if rows == nil {
		rows, _ = m["items"].([]any)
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
			}
		}
		items = append(items, slim)
	}
	total := any(len(items))
	if t, ok := m["total"]; ok {
		total = t
	}
	return map[string]any{"total": total, "items": items}
}

func runDrillOverview(ctx context.Context, call InternalCaller, _ Args) callToolResult {
	settings, hasSettings := mcpSettingsFromContext(ctx)
	allowGroup := func(g string) bool { return !hasSettings || settings.GroupAllowed(g) }
	q20 := url.Values{"page": {"1"}, "page_size": {"20"}}
	q10 := url.Values{"page": {"1"}, "page_size": {"10"}}

	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		out    = map[string]any{}
		assets = map[string]any{}
	)
	spawn := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}

	if allowGroup("dashboard") {
		spawn(func() {
			readiness, _, _ := callJSON(ctx, call, http.MethodGet, "/api/dashboard/readiness", nil, nil, "GET /api/dashboard/readiness")
			mu.Lock()
			out["readiness"] = readiness
			mu.Unlock()
		})
	}
	if allowGroup("ops") {
		spawn(func() {
			ops, _, _ := callJSON(ctx, call, http.MethodGet, "/api/operations/status", nil, nil, "GET /api/operations/status")
			mu.Lock()
			out["ops"] = ops
			mu.Unlock()
		})
	}
	if allowGroup("settings") {
		spawn(func() {
			mcpCfg, _, _ := callJSON(ctx, call, http.MethodGet, "/api/settings/mcp", nil, nil, "GET /api/settings/mcp")
			mu.Lock()
			out["mcp"] = mcpCfg
			mu.Unlock()
		})
	}
	if allowGroup("smtp") {
		spawn(func() {
			smtpRaw, _, _ := callJSON(ctx, call, http.MethodGet, "/api/smtp-accounts", q20, nil, "GET /api/smtp-accounts")
			mu.Lock()
			assets["smtp_accounts"] = compactAssetRows(smtpRaw, []string{"id", "name", "mode", "from_address", "health_status", "is_default"})
			mu.Unlock()
		})
		spawn(func() {
			poolsRaw, _, _ := callJSON(ctx, call, http.MethodGet, "/api/smtp-pools", nil, nil, "GET /api/smtp-pools")
			mu.Lock()
			assets["smtp_pools"] = compactAssetRows(poolsRaw, []string{"id", "name", "strategy", "member_count"})
			mu.Unlock()
		})
	}
	if allowGroup("sites") {
		spawn(func() {
			sitesRaw, _, _ := callJSON(ctx, call, http.MethodGet, "/api/site-services", q20, nil, "GET /api/site-services")
			mu.Lock()
			assets["sites"] = compactAssetRows(sitesRaw, []string{"id", "name", "serving_mode", "status", "runtime_status", "public_url", "bind_addr", "port", "scenario_id"})
			mu.Unlock()
		})
	}
	if allowGroup("scenarios") {
		spawn(func() {
			scenariosRaw, _, _ := callJSON(ctx, call, http.MethodGet, "/api/scenarios/catalog", q20, nil, "GET /api/scenarios/catalog")
			mu.Lock()
			assets["scenarios"] = compactAssetRows(scenariosRaw, []string{"id", "name", "status", "entry_path", "page_count", "transition_count"})
			mu.Unlock()
		})
	}
	if allowGroup("templates") {
		spawn(func() {
			templatesRaw, _, _ := callJSON(ctx, call, http.MethodGet, "/api/email-templates", q20, nil, "GET /api/email-templates")
			mu.Lock()
			assets["templates"] = compactAssetRows(templatesRaw, []string{"id", "name", "subject", "type", "status"})
			mu.Unlock()
		})
	}
	if allowGroup("rosters") {
		spawn(func() {
			rostersRaw, _, _ := callJSON(ctx, call, http.MethodGet, "/api/rosters", q20, nil, "GET /api/rosters")
			mu.Lock()
			assets["rosters"] = compactAssetRows(rostersRaw, []string{"id", "name", "active_version_id", "version_count", "member_count"})
			mu.Unlock()
		})
	}
	if allowGroup("campaigns") {
		spawn(func() {
			campaignsRaw, _, _ := callJSON(ctx, call, http.MethodGet, "/api/campaigns", q10, nil, "GET /api/campaigns")
			mu.Lock()
			out["recent_campaigns"] = compactAssetRows(campaignsRaw, []string{"id", "name", "status", "target_count", "scheduled_at", "started_at"})
			mu.Unlock()
		})
	}
	wg.Wait()
	out["assets"] = assets
	b, _ := json.Marshal(out)
	return callText(string(b), false, out)
}

func campaignIsFinishedOrArchived(raw any) (bool, string) {
	m, ok := raw.(map[string]any)
	if !ok {
		return false, ""
	}
	if arch, ok := m["archived_at"]; ok && arch != nil {
		if s, ok := arch.(string); ok && strings.TrimSpace(s) != "" {
			return true, "archived"
		}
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
		wg       sync.WaitGroup
		precheck any
		funnel   any
		jobs     any
	)
	if finished, reason := campaignIsFinishedOrArchived(camp); finished {
		precheck = map[string]any{"skipped": true, "reason": "not applicable for " + reason + " campaign"}
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			precheck, _, _ = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/precheck", nil, nil, "GET /api/campaigns/{campaign_id}/precheck")
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		funnel, _, _ = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/funnel", nil, nil, "GET /api/campaigns/{campaign_id}/funnel")
	}()
	go func() {
		defer wg.Done()
		jobs, _, _ = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/jobs", nil, nil, "GET /api/campaigns/{campaign_id}/jobs")
	}()
	wg.Wait()

	out := map[string]any{
		"campaign": camp,
		"precheck": precheck,
		"funnel":   funnel,
		"jobs":     jobs,
	}
	b, _ := json.Marshal(out)
	return callText(string(b), false, out)
}

var benignCodeKeys = map[string]bool{
	"country_code": true, "area_code": true, "zip_code": true, "postal_code": true,
	"org_code": true, "dept_code": true, "department_code": true, "employee_code": true,
	"staff_code": true, "user_code": true, "company_code": true, "region_code": true,
}

func isSensitiveFieldName(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" || benignCodeKeys[k] {
		return false
	}
	for _, sub := range []string{
		"password", "passwd", "pwd", "passcode", "secret", "token",
		"otp", "totp", "mfa", "cvv", "cvc", "credential",
		"private_key", "api_key", "access_key", "auth_code", "verify_code", "sms_code",
		"密码", "口令", "验证码", "密钥",
	} {
		if strings.Contains(k, sub) {
			return true
		}
	}
	if k == "pass" || k == "pin" || k == "code" || k == "auth" || k == "key" {
		return true
	}
	for _, suffix := range []string{"_pass", "_pin", "_code", "_secret", "_key"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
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
		if isSensitiveFieldName(k) {
			m[k] = maskFieldValue(v)
		}
	}
}

func maskFormSubmissionsPayload(raw any) any {
	root, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	rows, _ := root["submissions"].([]any)
	for _, item := range rows {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if fields, ok := row["fields"].(map[string]any); ok {
			maskFieldsMap(fields)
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
	return root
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
		wg         sync.WaitGroup
		reportRaw  any
		repStatus  int
		repErrBody string
		subsRaw    any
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
			subsRaw, _, _ = callJSON(ctx, call, http.MethodGet, "/api/campaigns/"+cid+"/form-submissions", q, nil, "GET /api/campaigns/{campaign_id}/form-submissions")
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
		"report":             reportRaw,
		"submissions_masked": true,
	}
	if includeSubs {
		out["form_submissions"] = maskFormSubmissionsPayload(subsRaw)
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
	// Normalize convenience aliases (e.g. "name" -> "display_name") before delegating to /api/persons/import.
	people := make([]any, 0, len(rawPeople))
	for _, item := range rawPeople {
		switch v := item.(type) {
		case string:
			if email := strings.TrimSpace(v); email != "" {
				people = append(people, map[string]any{"email": email})
			}
		case map[string]any:
			cp := make(map[string]any, len(v))
			for k, val := range v {
				cp[k] = val
			}
			if _, hasDN := cp["display_name"]; !hasDN {
				if name, ok := cp["name"].(string); ok && strings.TrimSpace(name) != "" {
					cp["display_name"] = strings.TrimSpace(name)
					delete(cp, "name")
				}
			}
			people = append(people, cp)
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

	impRaw, impStatus, impErr := callJSON(ctx, call, http.MethodPost, "/api/persons/import", nil, importBody, "POST /api/persons/import")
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
		"version_id":        versionID,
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
