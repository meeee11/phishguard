package flow

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"fishtool/internal/doctime"
	domainflow "fishtool/internal/domain/flow"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/dropevent"
	"fishtool/internal/store"
	"fishtool/pkg/i18n"
)

type SandboxRequest struct {
	PageID         string            `json:"page_id,omitempty"`
	PagePath       string            `json:"page_path,omitempty"`
	Variables      map[string]string `json:"variables,omitempty"`
	SessionState   map[string]string `json:"session_state,omitempty"`
	SubmittedPages []string          `json:"submitted_pages,omitempty"`
	VisitedPages   []string          `json:"visited_pages,omitempty"`
	TriggerType    string            `json:"trigger_type,omitempty"`
	FormData       map[string]string `json:"form_data,omitempty"`
	FormID         string            `json:"form_id,omitempty"`
	ClickPath      string            `json:"click_path,omitempty"`
	ButtonAction   string            `json:"button_action,omitempty"`
	SampleEmail    string            `json:"sample_email,omitempty"`
	SampleName     string            `json:"sample_name,omitempty"`
	SampleOrgPath  string            `json:"sample_org_path,omitempty"`
	SampleTags     string            `json:"sample_tags,omitempty"`
	DeviceType     string            `json:"device_type,omitempty"`
	UsePublished   bool              `json:"use_published,omitempty"`
}

type SandboxPageSummary struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	Title        string `json:"title"`
	PageType     string `json:"page_type"`
	IsEntry      bool   `json:"is_entry"`
	SubmitPolicy string `json:"submit_policy,omitempty"`
}

type SandboxResult struct {
	HTML               string               `json:"html"`
	PageID             string               `json:"page_id"`
	PagePath           string               `json:"page_path"`
	PageTitle          string               `json:"page_title"`
	PageType           string               `json:"page_type"`
	TriggerType        string               `json:"trigger_type,omitempty"`
	MatchedTransition  string               `json:"matched_transition,omitempty"`
	ActionType         string               `json:"action_type,omitempty"`
	ActionMessage      string               `json:"action_message,omitempty"`
	FeedbackMode       string               `json:"feedback_mode,omitempty"`
	ErrorSelector      string               `json:"error_selector,omitempty"`
	ClearFields        []string             `json:"clear_fields,omitempty"`
	FocusField         string               `json:"focus_field,omitempty"`
	DelayMs            int                  `json:"delay_ms,omitempty"`
	RedirectURL        string               `json:"redirect_url,omitempty"`
	Variables          map[string]string    `json:"variables"`
	SessionState       map[string]string    `json:"session_state,omitempty"`
	FlowVars           map[string]string    `json:"flow_vars,omitempty"`
	SubmittedPages     []string             `json:"submitted_pages,omitempty"`
	VisitedPages       []string             `json:"visited_pages,omitempty"`
	PageSubmitCount    int                  `json:"page_submit_count"`
	TotalSubmitCount   int                  `json:"total_submit_count"`
	PageLoadRedirected bool                 `json:"page_load_redirected,omitempty"`
	Ended              bool                 `json:"ended"`
	TransitionCount    int                  `json:"transition_count"`
	CurrentTriggers    []string             `json:"current_triggers,omitempty"`
	Trace              []EvalTraceStep      `json:"trace,omitempty"`
	Pages              []SandboxPageSummary `json:"pages"`
}

const sandboxBridgeScript = `<script>(function(){if(window.__pgSandboxBound)return;window.__pgSandboxBound=true;document.addEventListener('submit',function(ev){var form=ev.target;if(!form||form.tagName!=='FORM')return;ev.preventDefault();ev.stopPropagation();if(ev.stopImmediatePropagation)ev.stopImmediatePropagation();var data={};if(typeof FormData!=='undefined'){new FormData(form).forEach(function(v,k){data[k]=String(v);});}for(var els=form.elements||[],i=0;i<els.length;i++){var el=els[i];if(!el||!el.name||el.disabled)continue;if((el.type==='checkbox'||el.type==='radio')&&!el.checked)continue;if(!(el.name in data))data[el.name]=String(el.value||'');}window.parent.postMessage({type:'pg-sandbox-submit',formData:data,formId:form.getAttribute('data-flow-form')||form.id||''},'*');},true);window.doSubmit=function(){var f=document.querySelector('form');if(f)f.dispatchEvent(new Event('submit',{cancelable:true,bubbles:true}));};document.addEventListener('click',function(ev){var el=ev.target&&ev.target.closest?ev.target.closest('[data-flow-action],[data-flow-navigate]'):null;if(!el)return;ev.preventDefault();ev.stopPropagation();window.parent.postMessage({type:'pg-sandbox-click',action:el.getAttribute('data-flow-action')||'',path:el.getAttribute('data-flow-navigate')||''},'*');},true);window.addEventListener('message',function(ev){var d=ev.data;if(!d||d.type!=='pg-sandbox-feedback')return;var f=document.querySelector('form');if(f&&d.clearFields&&d.clearFields.length){for(var i=0;i<d.clearFields.length;i++){var el=f.querySelector('[name='+JSON.stringify(d.clearFields[i])+']');if(el)el.value='';}}if(f&&d.focusField){var fel=f.querySelector('[name='+JSON.stringify(d.focusField)+']');if(fel&&fel.focus)fel.focus();}if(!d.message)return;if(d.feedbackMode==='inline'){var box=d.errorSelector?document.querySelector(d.errorSelector):null;if(!box&&f)box=f.querySelector('[data-flow-error],#flow-error');if(!box)box=document.querySelector('[data-flow-error],#flow-error');if(!box&&f){box=document.createElement('div');box.setAttribute('data-flow-error','1');box.style.cssText='margin:10px 0;padding:10px 12px;border-radius:8px;background:#fef2f2;border:1px solid #fecaca;color:#b91c1c;font-size:13px';f.insertBefore(box,f.firstChild);}if(box){box.textContent=d.message;box.style.display='block';}}});})();</script>`

type sandboxMemStore struct {
	FlowStore
	scenario               store.Scenario
	pagesByID, pagesByPath map[string]store.ScenarioPage
	transitions            map[string][]store.ScenarioTransition
	session                store.FlowSession
	target                 store.CampaignTarget
	campaign               store.Campaign
	drops                  []store.DropEvent
}

func (m *sandboxMemStore) GetScenario(_ context.Context, id string) (store.Scenario, error) {
	if id != m.scenario.ID {
		return store.Scenario{}, store.ErrNotFound
	}
	return m.scenario, nil
}
func (m *sandboxMemStore) GetScenarioPage(_ context.Context, id string) (store.ScenarioPage, error) {
	return pageOrNotFound(m.pagesByID, id)
}
func (m *sandboxMemStore) GetScenarioPageByPath(_ context.Context, _, path string) (store.ScenarioPage, error) {
	return pageOrNotFound(m.pagesByPath, canonicalClickPath(path))
}
func (m *sandboxMemStore) ListScenarioTransitions(_ context.Context, pageID string) ([]store.ScenarioTransition, int, error) {
	return m.transitions[pageID], len(m.transitions[pageID]), nil
}
func (m *sandboxMemStore) GetFlowSessionByToken(context.Context, string) (store.FlowSession, error) {
	return m.session, nil
}
func (m *sandboxMemStore) UpdateFlowSession(_ context.Context, s store.FlowSession) (store.FlowSession, error) {
	m.session = s
	return s, nil
}
func (m *sandboxMemStore) FinishFlowSession(_ context.Context, _, status string) error {
	m.session.Status, m.session.FinishedAt = status, doctime.Now()
	return nil
}
func (m *sandboxMemStore) GetTrackingTokenByHash(context.Context, string) (store.TrackingToken, error) {
	return store.TrackingToken{}, store.ErrNotFound
}
func (m *sandboxMemStore) GetCampaign(context.Context, string) (store.Campaign, error) {
	return m.campaign, nil
}
func (m *sandboxMemStore) GetTarget(context.Context, string, string) (store.CampaignTarget, error) {
	return m.target, nil
}
func (m *sandboxMemStore) WriteCampaignEvent(context.Context, store.CampaignEvent) error { return nil }
func (m *sandboxMemStore) WriteDropEvent(_ context.Context, e store.DropEvent) error {
	m.drops = append(m.drops, e)
	return nil
}

func defaultStr(val, fallback string) string {
	if s := strings.TrimSpace(val); s != "" {
		return s
	}
	return fallback
}

func marshalJSONStr(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (e *FlowEngine) loadSandboxScenario(ctx context.Context, scenarioID string, usePublished bool) (store.Scenario, []store.ScenarioPage, map[string][]store.ScenarioTransition, error) {
	if usePublished {
		if sr, ok := e.Store.(snapshotReader); ok {
			if snap, err := sr.GetScenarioPublishedSnapshot(ctx, scenarioID); err == nil {
				snap.Scenario.Config.PublishMode = ""
				allTr := make(map[string][]store.ScenarioTransition, len(snap.Pages))
				for _, tr := range snap.Transitions {
					allTr[tr.FromPageID] = append(allTr[tr.FromPageID], tr)
				}
				return snap.Scenario, snap.Pages, allTr, nil
			}
		}
	}
	sc, err := e.Store.GetScenario(ctx, scenarioID)
	if err != nil {
		return store.Scenario{}, nil, nil, err
	}
	sc.Config.PublishMode = ""
	pages, _, err := e.Store.ListScenarioPages(ctx, scenarioID)
	if err != nil {
		return store.Scenario{}, nil, nil, err
	}
	allTr := make(map[string][]store.ScenarioTransition, len(pages))
	for _, p := range pages {
		trs, _, terr := e.Store.ListScenarioTransitions(ctx, p.ID)
		if terr != nil {
			return store.Scenario{}, nil, nil, terr
		}
		allTr[p.ID] = trs
	}
	return sc, pages, allTr, nil
}

func (e *FlowEngine) SimulateSandbox(ctx context.Context, scenarioID string, req SandboxRequest) (SandboxResult, error) {
	sc, pages, allTr, err := e.loadSandboxScenario(ctx, scenarioID, req.UsePublished)
	if err != nil {
		return SandboxResult{}, err
	}
	if len(pages) == 0 {
		return SandboxResult{Variables: map[string]string{}, CurrentTriggers: []string{}, Pages: []SandboxPageSummary{}}, nil
	}
	pageByID, pageByPath := make(map[string]store.ScenarioPage, len(pages)), make(map[string]store.ScenarioPage, len(pages))
	summaries := make([]SandboxPageSummary, 0, len(pages))
	for _, p := range pages {
		pageByID[p.ID], pageByPath[canonicalClickPath(p.Path)] = p, p
		summaries = append(summaries, SandboxPageSummary{
			p.ID, p.Path, p.Title, p.PageType, p.ID == sc.EntryPageID, string(domainflow.ParsePageConfig(p.ConfigJSON).EffectiveSubmitPolicy()),
		})
	}
	curPage, ok := pageByID[strings.TrimSpace(req.PageID)]
	if !ok && strings.TrimSpace(req.PagePath) != "" {
		curPage, ok = pageByPath[canonicalClickPath(req.PagePath)]
	}
	if !ok {
		if curPage, ok = pageByID[sc.EntryPageID]; !ok {
			curPage = pages[0]
		}
	}

	sampleEmail, sampleName, sampleOrg, sampleTags := defaultStr(req.SampleEmail, "alice@example.com"), defaultStr(req.SampleName, "Alice"), defaultStr(req.SampleOrgPath, "Engineering"), strings.TrimSpace(req.SampleTags)
	rawVars := make(map[string]string, len(req.Variables)+len(req.SessionState))
	maps.Copy(rawVars, req.SessionState)
	for k, v := range req.Variables {
		if !domainflow.IsInternalSessionVarKey(k) {
			rawVars[k] = v
		}
	}
	subSlice := req.SubmittedPages
	if subSlice == nil {
		subSlice = []string{}
	}
	visitedObjs := make([]map[string]string, 0, len(req.VisitedPages))
	for _, vp := range req.VisitedPages {
		if vp != "" {
			visitedObjs = append(visitedObjs, map[string]string{"path": vp})
		}
	}
	now := doctime.Now()
	mem := &sandboxMemStore{
		scenario: sc, pagesByID: pageByID, pagesByPath: pageByPath, transitions: allTr,
		session: store.FlowSession{
			ID: "sandbox-session", PageTokenHash: TokenHash("sandbox-token"), ScenarioID: sc.ID,
			CampaignID: "sandbox-campaign", TargetID: "sandbox-target", CurrentPageID: curPage.ID,
			VariablesJSON: marshalJSONStr(rawVars), VisitedPages: marshalJSONStr(visitedObjs), SubmittedPages: marshalJSONStr(subSlice),
			StartedAt: now, LastActiveAt: now, Status: "active",
		},
		target:   store.CampaignTarget{ID: "sandbox-target", CampaignID: "sandbox-campaign", Email: sampleEmail, DisplayName: sampleName, OrgPathSnapshot: sampleOrg, Tags: sampleTags, Status: "active"},
		campaign: store.Campaign{ID: "sandbox-campaign", Name: sc.Name, OrgName: "ACME", Status: "running"},
	}
	simEngine := &FlowEngine{Store: mem, Cache: &sessionCache{ttl: sessionTTL}, HTTPClient: e.HTTPClient, ValidateURL: e.ValidateURL, drops: dropevent.New(mem)}
	meta := SubmitMeta{
		FormID: strings.TrimSpace(req.FormID), ButtonAction: strings.TrimSpace(req.ButtonAction),
		DeviceTypeOverride: strings.TrimSpace(req.DeviceType), UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0.0.0",
	}
	if strings.EqualFold(meta.DeviceTypeOverride, "mobile") {
		meta.UserAgent = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile"
	}

	var trace []EvalTraceStep
	simCtx := context.WithValue(context.WithValue(ctx, ctxNoWebhook, true), ctxTrace, &trace)
	result := SandboxResult{TriggerType: strings.TrimSpace(req.TriggerType), Pages: summaries}
	sess := mem.session
	followRedirect := func(redirURL string, markEndedExternal bool) bool {
		if strings.HasPrefix(redirURL, "http://") || strings.HasPrefix(redirURL, "https://") {
			result.RedirectURL = redirURL
			result.Ended = result.Ended || markEndedExternal
			return false
		}
		if nextP, found := pageByPath[canonicalClickPath(redirURL)]; found {
			curPage = nextP
			sess.CurrentPageID, mem.session.CurrentPageID = curPage.ID, curPage.ID
			return true
		}
		result.ActionType, result.ActionMessage = "page_not_found", redirURL
		return false
	}

	if trigger := result.TriggerType; trigger != "" {
		var trRes *TransitionResult
		var trErr error
		switch trigger {
		case string(domainflow.TriggerFormSubmit):
			trRes, trErr = simEngine.ProcessSubmit(simCtx, i18n.ZH, &sess, curPage, req.FormData, meta)
		case string(domainflow.TriggerButtonClick):
			trRes, trErr = simEngine.ProcessTrigger(simCtx, i18n.ZH, &sess, curPage, trigger, map[string]string{"path": req.ClickPath, "action": req.ButtonAction}, meta)
		case string(domainflow.TriggerAutoTimer):
			trRes, trErr = simEngine.ProcessTrigger(simCtx, i18n.ZH, &sess, curPage, trigger, nil, meta)
		}
		if trErr != nil {
			result.ActionType, result.ActionMessage = "page_not_found", trErr.Error()
		} else if trRes != nil {
			rendered := trRes.Render(i18n.ZH)
			result.MatchedTransition, result.FeedbackMode, result.ErrorSelector = trRes.MatchedTransitionID, rendered.FeedbackMode, rendered.ErrorSelector
			result.ClearFields, result.FocusField, result.DelayMs, result.Ended = rendered.ClearFields, rendered.FocusField, rendered.DelayMs, sess.Status != "active"
			switch {
			case trRes.MatchedTransitionID == "" && len(mem.drops) == 0:
				result.ActionType, result.ActionMessage = "none", ""
			case trRes.MatchedTransitionID == "":
				result.ActionType, result.ActionMessage = "alert", rendered.Message
			default:
				result.ActionType, result.ActionMessage = defaultStr(trRes.MatchedActionType, rendered.Action), rendered.Message
			}
			if rendered.Redirect != "" {
				followRedirect(rendered.Redirect, false)
			}
		}
	}

	for hop := 0; hop < 6 && sess.Status == "active"; hop++ {
		_, rerr := simEngine.RenderPage(simCtx, i18n.ZH, &sess, curPage, nil, RenderOptions{Meta: meta})
		var redir *RedirectRequiredError
		if rerr == nil || !errors.As(rerr, &redir) {
			break
		}
		result.PageLoadRedirected = true
		if !followRedirect(redir.URL, true) {
			break
		}
	}

	destTrans := allTr[curPage.ID]
	triggers := make([]string, 0, len(destTrans))
	for _, tr := range destTrans {
		if !slices.Contains(triggers, tr.TriggerType) {
			triggers = append(triggers, tr.TriggerType)
		}
	}
	finalAllVars := parseSessionVars(sess.VariablesJSON)
	content := curPage.HTMLContent
	if strings.Contains(content, "{{.") {
		targetAttrs := map[string]string{"email": sampleEmail, "display_name": sampleName, "name": sampleName, "org_path": sampleOrg, "tags": sampleTags, "status": "active"}
		content = substituteVars(content, simEngine.buildTemplateVarsFromMap(finalAllVars, curPage, targetAttrs, map[string]string{"name": sc.Name, "org_name": "ACME", "status": "running"}))
	}
	stateVars := make(map[string]string)
	for k, v := range finalAllVars {
		if domainflow.IsInternalSessionVarKey(k) {
			stateVars[k] = v
		}
	}
	var outSubmitted []string
	_ = json.Unmarshal([]byte(sess.SubmittedPages), &outSubmitted)
	var visitedEntries []struct{ Path string }
	_ = json.Unmarshal([]byte(sess.VisitedPages), &visitedEntries)
	outVisited := make([]string, 0, len(visitedEntries))
	for _, ve := range visitedEntries {
		if ve.Path != "" {
			outVisited = append(outVisited, ve.Path)
		}
	}

	result.HTML, result.PageID, result.PagePath, result.PageTitle, result.PageType = injectSandboxBridge(assemblePageHTML(sc, curPage, content), curPage), curPage.ID, curPage.Path, curPage.Title, curPage.PageType
	result.Variables, result.SessionState, result.FlowVars = sess.GetPublicVariables(), stateVars, sess.GetFlowVars()
	result.SubmittedPages, result.VisitedPages = outSubmitted, outVisited
	result.PageSubmitCount, result.TotalSubmitCount = sess.PageSubmitCount(curPage.ID), sess.TotalSubmitCount()
	result.TransitionCount, result.CurrentTriggers, result.Trace = len(destTrans), triggers, trace
	return result, nil
}

func injectSandboxBridge(doc string, page store.ScenarioPage) string {
	behaviors, err := domaintracking.ResolveBehaviors("", page.TrackBehaviors)
	if err != nil {
		behaviors = domaintracking.DefaultBehaviors()
	}
	stateJSON := jsJSON(struct {
		Behaviors domaintracking.Behaviors `json:"b"`
		Config    runtimeTrackConfig       `json:"c"`
	}{Behaviors: behaviors, Config: buildRuntimeTrackConfig(page)})
	trackScript := `<script>(function(){var _sb=` + stateJSON + `;var _tcfg=_sb.c;` + jsTrackEvalSnippet + `document.addEventListener('click',function(ev){var a=ev.target&&ev.target.closest?ev.target.closest('a[href]'):null;if(a&&!a.closest('[data-flow-action],[data-flow-navigate]')){var raw=(a.getAttribute('href')||'').trim();if(!raw||raw.charAt(0)==='#'||/^javascript:/i.test(raw))return;ev.preventDefault();var kind='external',abs=raw,intPath='';if(/^mailto:/i.test(raw)){kind='mailto';}else if(/^tel:/i.test(raw)){kind='tel';}else{try{var u=new URL(raw,location.href);abs=u.href;var same=u.origin===location.origin;if(a.hasAttribute('download')||(same&&u.pathname.indexOf('/assets/')===0)||_dlRe.test(u.pathname)){kind='download';}else if(same){kind='internal';intPath=u.pathname;}}catch(_e){}}var isDl=kind==='download',catOn=isDl?!!_sb.b.download:!!_sb.b.link_click,res=_evalEl(a,raw,abs);window.parent.postMessage({type:'pg-sandbox-track',tracked:catOn&&res.ok,eventType:isDl?'file_downloaded':'page_link_clicked',linkKind:kind,label:res.label,href:raw,goal:res.goal,reason:!catOn?(isDl?'behavior_off:download':'behavior_off:link_click'):res.reason,internalPath:intPath},'*');return;}var btn=ev.target&&ev.target.closest?ev.target.closest('button,input[type=button]'):null;if(btn&&!btn.closest('[data-flow-action],[data-flow-navigate]')){if(btn.tagName==='BUTTON'&&(!btn.type||btn.type==='submit')&&btn.closest('form'))return;var catOn=!!_sb.b.button_click,res=_evalEl(btn,btn.id||'',btn.id||'');window.parent.postMessage({type:'pg-sandbox-track',tracked:catOn&&res.ok,eventType:'button_clicked',linkKind:'button',label:res.label,href:'',goal:res.goal,reason:!catOn?'behavior_off:button_click':res.reason},'*');}},true);})();</script>`
	return insertBeforeBodyEnd(doc, sandboxBridgeScript+trackScript, true)
}
