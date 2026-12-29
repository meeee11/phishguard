package flow

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"phishguard/internal/doctime"
	domainflow "phishguard/internal/domain/flow"
	domaintracking "phishguard/internal/domain/tracking"
	"phishguard/internal/dropevent"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/i18n"
)

type SandboxRequest struct {
	PageID         string            `json:"page_id,omitempty" mcp:"optional;desc=Specific page ID to render (defaults to entry page)"`
	PagePath       string            `json:"page_path,omitempty" mcp:"optional;desc=Alternative to page_id: page path such as /login"`
	Variables      map[string]string `json:"variables,omitempty" mcp:"optional;desc=Simulated session variables"`
	SessionState   map[string]string `json:"session_state,omitempty" mcp:"optional;desc=Simulated flow session state map"`
	SubmittedPages []string          `json:"submitted_pages,omitempty" mcp:"optional;desc=Paths already submitted in this simulated session"`
	VisitedPages   []string          `json:"visited_pages,omitempty" mcp:"optional;desc=Paths already visited in this simulated session"`
	TriggerType    string            `json:"trigger_type,omitempty" mcp:"optional;enum=form_submit|button_click|auto_timer|page_load;desc=Optional trigger to evaluate transitions against"`
	FormData       map[string]string `json:"form_data,omitempty" mcp:"optional;desc=Simulated form field values when trigger_type=form_submit"`
	FormID         string            `json:"form_id,omitempty" mcp:"optional"`
	ClickPath      string            `json:"click_path,omitempty" mcp:"optional;desc=Target path when trigger_type=button_click"`
	ButtonAction   string            `json:"button_action,omitempty" mcp:"optional"`
	SampleEmail    string            `json:"sample_email,omitempty" mcp:"optional"`
	SampleName     string            `json:"sample_name,omitempty" mcp:"optional"`
	SampleOrgPath  string            `json:"sample_org_path,omitempty" mcp:"optional"`
	SampleTags     string            `json:"sample_tags,omitempty" mcp:"optional"`
	DeviceType     string            `json:"device_type,omitempty" mcp:"optional;enum=desktop|mobile|tablet"`
	UsePublished   bool              `json:"use_published,omitempty" mcp:"optional;desc=Evaluate published snapshot instead of live draft"`
}

type SandboxPageSummary struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	Title        string `json:"title"`
	PageType     string `json:"page_type"`
	IsEntry      bool   `json:"is_entry"`
	SubmitPolicy string `json:"submit_policy,omitempty"`
}

type SandboxAutoplayHint struct {
	Action        string            `json:"action"`
	FormID        string            `json:"form_id,omitempty"`
	ButtonPath    string            `json:"button_path,omitempty"`
	ButtonAction  string            `json:"button_action,omitempty"`
	DelayMs       int               `json:"delay_ms,omitempty"`
	FieldHints    map[string]string `json:"field_hints,omitempty"`
	OtherBranches int               `json:"other_branches,omitempty"`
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
	AutoplayHint       *SandboxAutoplayHint `json:"autoplay_hint,omitempty"`
	Trace              []EvalTraceStep      `json:"trace,omitempty"`
	Pages              []SandboxPageSummary `json:"pages"`
}

const jsTrackEvalSnippet = `var _dlRe=/\.(pdf|docx?|xlsx?|pptx?|zip|rar|7z|tar|gz|csv|txt|rtf|dmg|pkg|msi)(\?.*)?$/i;
function _ruleMatchesKind(rk,ek){if(!rk||rk==='selector'||rk==='url')return true;if(rk==='button')return ek==='button';if(rk==='download')return ek==='download';if(rk==='link')return ek==='link'||ek==='download';return true;}
function _matchRule(r,el,rawHref,absHref,txt,ek){if(!_ruleMatchesKind(r.kind,ek))return false;var m=r.match,v=r.value||'';if(!v)return false;if(m==='href'){if(!rawHref&&!absHref)return false;if(rawHref===v||absHref===v)return true;try{var u1=new URL(rawHref,location.href),u2=new URL(v,location.href);return u1.origin===u2.origin&&u1.pathname+u1.search===u2.pathname+u2.search;}catch(_e){return false;}}if(m==='id')return el.id===v;if(m==='text')return txt===v;if(m==='selector'){try{return !!(el.matches&&el.matches(v));}catch(_e){return false;}}if(m==='url_contains'){if(!rawHref&&!absHref)return false;return rawHref.indexOf(v)!==-1||absHref.indexOf(v)!==-1;}if(m==='url_prefix'){if(!rawHref&&!absHref)return false;return rawHref.indexOf(v)===0||absHref.indexOf(v)===0;}return false;}function _evalEl(el,rawHref,absHref,ek){var txt=String(el.textContent||'').replace(/\s+/g,' ').trim(),lbl=el.getAttribute('data-track-label')||el.getAttribute('aria-label')||txt.slice(0,120)||rawHref,goal=el.getAttribute('data-track-goal')==='1'||el.getAttribute('data-track-goal')==='true';if(el.hasAttribute('data-no-track'))return{ok:false,label:lbl,goal:goal,reason:'data-no-track'};var rs=(_tcfg&&_tcfg.r)||[],broad=null;for(var i=0;i<rs.length;i++){var r=rs[i];if(!_matchRule(r,el,rawHref,absHref,txt,ek))continue;var res={ok:!!r.track,label:r.label||lbl,goal:goal||!!r.goal,reason:(r.track?'rule_include:':'rule_exclude:')+r.value};if(r.match==='href'||r.match==='id'||r.match==='text')return res;if(!broad)broad=res;}if(broad)return broad;var dt=el.getAttribute('data-track');if(dt&&dt!=='0'&&dt!=='false')return{ok:true,label:lbl,goal:goal,reason:'data-track'};if(_tcfg&&_tcfg.m==='only_selected')return{ok:false,label:lbl,goal:goal,reason:'whitelist'};return{ok:true,label:lbl,goal:goal,reason:'default'};}`

const sandboxBridgeScriptBody = `(function(){if(window.__pgSandboxBound)return;window.__pgSandboxBound=true;
var submitForm=function(form){if(!form||form.tagName!=='FORM')return;var data={};if(typeof FormData!=='undefined'){new FormData(form).forEach(function(v,k){data[k]=String(v);});}for(var els=form.elements||[],i=0;i<els.length;i++){var el=els[i];if(!el||!el.name||el.disabled)continue;if((el.type==='checkbox'||el.type==='radio')&&!el.checked)continue;if(!(el.name in data))data[el.name]=String(el.value||'');}window.parent.postMessage({type:'pg-sandbox-submit',formData:data,formId:form.getAttribute('data-flow-form')||form.id||''},'*');};
document.addEventListener('submit',function(ev){var form=ev.target;if(!form||form.tagName!=='FORM')return;ev.preventDefault();ev.stopPropagation();if(ev.stopImmediatePropagation)ev.stopImmediatePropagation();submitForm(form);},true);
window.doSubmit=function(){var f=document.querySelector('form');if(f)submitForm(f);};
document.addEventListener('click',function(ev){var el=ev.target&&ev.target.closest?ev.target.closest('[data-flow-action],[data-flow-navigate]'):null;if(!el)return;ev.preventDefault();ev.stopPropagation();window.parent.postMessage({type:'pg-sandbox-click',action:el.getAttribute('data-flow-action')||'',path:el.getAttribute('data-flow-navigate')||''},'*');},true);
var actor={runId:0,timers:[],raf:0,active:false,root:null,cursor:null,badge:null,pos:{x:80,y:80},hlEl:null,hlPrev:''};
var clearHl=function(){if(actor.hlEl){actor.hlEl.style.boxShadow=actor.hlPrev;actor.hlEl=null;actor.hlPrev='';}};
var stopActor=function(hide){actor.runId++;actor.active=false;for(var i=0;i<actor.timers.length;i++)clearTimeout(actor.timers[i]);actor.timers=[];if(actor.raf){cancelAnimationFrame(actor.raf);actor.raf=0;}clearHl();if(hide&&actor.root){actor.root.style.opacity='0';}};
var wait=function(ms,rid,fn){var id=setTimeout(function(){if(actor.runId!==rid)return;fn();},Math.max(16,ms));actor.timers.push(id);};
var ensureCursor=function(){if(actor.root)return;var st=document.createElement('style');st.textContent='@keyframes pgRipple{0%{transform:translate(-50%,-50%) scale(.25);opacity:.9}100%{transform:translate(-50%,-50%) scale(2.4);opacity:0}}';document.head&&document.head.appendChild(st);var r=document.createElement('div');r.style.cssText='position:fixed;inset:0;pointer-events:none;z-index:2147483647;opacity:0;transition:opacity .18s ease';var c=document.createElement('div');c.style.cssText='position:fixed;top:0;left:0;transform:translate3d(80px,80px,0);will-change:transform;display:flex;align-items:flex-start;gap:4px';c.innerHTML='<svg width="24" height="24" viewBox="0 0 24 24" style="filter:drop-shadow(0 2px 4px rgba(15,23,42,.38));transition:transform .09s ease"><path d="M4 2.5L19.5 11.2L12.6 13.1L9.6 20.2L4 2.5Z" fill="#0f172a" stroke="#ffffff" stroke-width="1.8" stroke-linejoin="round"/></svg>';var b=document.createElement('span');b.style.cssText='margin-top:16px;padding:3px 8px;border-radius:999px;background:rgba(15,23,42,.92);color:#fff;font:600 11px/1.2 system-ui,-apple-system,sans-serif;white-space:nowrap;box-shadow:0 4px 12px rgba(15,23,42,.24);display:none';c.appendChild(b);r.appendChild(c);document.body&&document.body.appendChild(r);actor.root=r;actor.cursor=c;actor.badge=b;};
var setPos=function(x,y){actor.pos={x:x,y:y};if(actor.cursor)actor.cursor.style.transform='translate3d('+x.toFixed(1)+'px,'+y.toFixed(1)+'px,0)';};
var setLabel=function(txt){if(!actor.badge)return;if(txt){actor.badge.textContent=txt;actor.badge.style.display='inline-block';}else{actor.badge.style.display='none';}};
var spawnRipple=function(x,y){if(!actor.root)return;var d=document.createElement('div');d.style.cssText='position:fixed;left:'+x+'px;top:'+y+'px;width:22px;height:22px;border-radius:50%;border:2px solid #2563eb;background:rgba(37,99,235,.18);animation:pgRipple .48s cubic-bezier(.16,1,.3,1) forwards';actor.root.appendChild(d);setTimeout(function(){d.remove();},520);var svg=actor.cursor&&actor.cursor.querySelector('svg');if(svg){svg.style.transform='scale(.84)';setTimeout(function(){svg.style.transform='scale(1)';},110);}};
var moveTo=function(el,speed,rid,label,done){if(!el){done();return;}if(el.scrollIntoView)el.scrollIntoView({behavior:'smooth',block:'center',inline:'nearest'});wait(Math.round(110/speed),rid,function(){var rect=el.getBoundingClientRect();var tx=Math.max(12,Math.min(window.innerWidth-16,rect.left+rect.width*0.5));var ty=Math.max(12,Math.min(window.innerHeight-16,rect.top+rect.height*0.5));var sx=actor.pos.x,sy=actor.pos.y;var mx=(sx+tx)/2+(ty-sy)*0.08,my=(sy+ty)/2-(tx-sx)*0.08;var dist=Math.hypot(tx-sx,ty-sy);var dur=Math.max(160,Math.min(540,180+dist*0.55))/speed;var t0=performance.now();setLabel(label);var step=function(now){if(actor.runId!==rid)return;var p=Math.min(1,(now-t0)/dur);var e=1-Math.pow(1-p,3);var u=1-e;var x=u*u*sx+2*u*e*mx+e*e*tx;var y=u*u*sy+2*u*e*my+e*e*ty;setPos(x,y);if(p<1){actor.raf=requestAnimationFrame(step);}else{actor.raf=0;done();}};actor.raf=requestAnimationFrame(step);});};
var isVisible=function(el){if(!el||el.disabled)return false;var t=(el.type||'').toLowerCase();if(t==='hidden'||t==='submit'||t==='button'||t==='reset'||t==='image'||t==='file')return false;var r=el.getBoundingClientRect();return r.width>0&&r.height>0;};
var inferValue=function(el,hints,sample,hasEmailField,retry){var nm=el.name||'';if(hints&&nm&&hints[nm])return hints[nm];var low=(nm+' '+(el.id||'')+' '+(el.placeholder||'')+' '+(el.getAttribute('autocomplete')||'')).toLowerCase();var tp=(el.type||'text').toLowerCase();if(tp==='password'||/pass|pwd|密码|口令/.test(low))return retry?'Demo@2026#2':'Demo@2026!';if(/otp|totp|mfa|verify|captcha|sms|code|验证码|确认码|动态码/.test(low))return retry?'882914':'654321';if(/emp|staff|badge|工号|员工编号/.test(low))return retry?'EMP-2049':'EMP-2048';if(tp==='email'||/email|mail|邮箱/.test(low))return sample.email||'alice@example.com';if(tp==='tel'||/phone|mobile|tel|手机/.test(low))return '13800138000';if(/dept|org|部门|组织/.test(low))return sample.org||'Engineering';if(/user|account|login|账号/.test(low))return hasEmailField?(sample.name||'alice'):(sample.email||'alice@example.com');if(/name|姓名/.test(low))return sample.name||'Alice Zhang';if(tp==='number')return retry?'882914':'123456';return retry?'Demo Retry':'Demo Input';};
var setNativeVal=function(el,v){el.value=v;el.dispatchEvent(new Event('input',{bubbles:true}));el.dispatchEvent(new Event('change',{bubbles:true}));};
var typeInto=function(el,val,speed,rid,done){clearHl();actor.hlEl=el;actor.hlPrev=el.style.boxShadow||'';el.style.boxShadow='0 0 0 3px rgba(37,99,235,.32)';if(el.focus)el.focus();var tag=(el.tagName||'').toUpperCase();var tp=(el.type||'').toLowerCase();if(tag==='SELECT'){for(var i=0;i<el.options.length;i++){if(el.options[i].value){el.selectedIndex=i;break;}}el.dispatchEvent(new Event('change',{bubbles:true}));wait(Math.round(160/speed),rid,function(){clearHl();done();});return;}if(tp==='checkbox'||tp==='radio'){el.checked=true;el.dispatchEvent(new Event('change',{bubbles:true}));wait(Math.round(140/speed),rid,function(){clearHl();done();});return;}setNativeVal(el,'');var idx=0;var per=Math.max(18,Math.min(54,Math.round(720/Math.max(1,val.length))))/speed;var next=function(){if(actor.runId!==rid)return;idx++;setNativeVal(el,val.slice(0,idx));if(idx<val.length){wait(per,rid,next);}else{wait(Math.round(150/speed),rid,function(){clearHl();done();});}};wait(Math.round(90/speed),rid,next);};
var notifyCursor=function(){window.parent.postMessage({type:'pg-sandbox-cursor',x:Math.round(actor.pos.x),y:Math.round(actor.pos.y)},'*');};
var onHuman=function(ev){if(!actor.active||!ev.isTrusted)return;stopActor(true);window.parent.postMessage({type:'pg-sandbox-play-interrupted'},'*');};
document.addEventListener('pointerdown',onHuman,true);document.addEventListener('keydown',onHuman,true);
var normNav=function(p){p=String(p||'').trim();if(!p)return '';return p.charAt(0)==='/'?p:'/'+p;};
window.addEventListener('message',function(ev){var d=ev.data;if(!d||typeof d!=='object')return;
if(d.type==='pg-sandbox-feedback'){var f=document.querySelector('form');if(f&&d.clearFields&&d.clearFields.length){for(var i=0;i<d.clearFields.length;i++){var el=f.querySelector('[name='+JSON.stringify(d.clearFields[i])+']');if(el)el.value='';}}if(f&&d.focusField){var fel=f.querySelector('[name='+JSON.stringify(d.focusField)+']');if(fel&&fel.focus)fel.focus();}if(!d.message)return;if(d.feedbackMode==='inline'){var box=null;if(d.errorSelector){try{box=document.querySelector(d.errorSelector);}catch(_e){}}if(!box&&f)box=f.querySelector('[data-flow-error]');if(!box)box=document.querySelector('[data-flow-error]');if(!box&&f){box=document.createElement('div');box.setAttribute('data-flow-error','1');box.style.cssText='margin:10px 0;padding:10px 12px;border-radius:8px;background:#fef2f2;border:1px solid #fecaca;color:#b91c1c;font-size:13px';f.insertBefore(box,f.firstChild);}if(box){box.textContent=d.message;box.style.display='block';}}return;}
if(d.type==='pg-sandbox-play-cancel'){stopActor(true);return;}
if(d.type!=='pg-sandbox-play-step')return;
stopActor(false);var rid=actor.runId;actor.active=true;ensureCursor();if(d.startCursor&&typeof d.startCursor.x==='number'&&typeof d.startCursor.y==='number'){setPos(d.startCursor.x,d.startCursor.y);}actor.root.style.opacity='1';
var speed=Number(d.speed)||1;var labels=d.labels||{typing:'Typing...',clicking:'Click',submitting:'Submit'};var sample=d.sample||{};
if(d.action==='button_click'){var btn=null;if(d.buttonAction)btn=document.querySelector('[data-flow-action='+JSON.stringify(d.buttonAction)+']');if(!btn&&d.buttonPath){btn=document.querySelector('[data-flow-navigate='+JSON.stringify(d.buttonPath)+']');if(!btn){var wantNav=normNav(d.buttonPath);var navs=document.querySelectorAll('[data-flow-navigate]');for(var ni=0;ni<navs.length;ni++){if(normNav(navs[ni].getAttribute('data-flow-navigate'))===wantNav){btn=navs[ni];break;}}}}if(!btn)btn=document.querySelector('[data-flow-action],[data-flow-navigate]');if(!btn){stopActor(true);window.parent.postMessage({type:'pg-sandbox-play-error',runId:d.runId,reason:'no_button'},'*');return;}moveTo(btn,speed,rid,labels.clicking,function(){spawnRipple(actor.pos.x,actor.pos.y);notifyCursor();wait(Math.round(180/speed),rid,function(){actor.active=false;window.parent.postMessage({type:'pg-sandbox-click',action:btn.getAttribute('data-flow-action')||'',path:btn.getAttribute('data-flow-navigate')||''},'*');});});return;}
if(d.action==='form_submit'){var form=null;if(d.formId)form=document.querySelector('form[data-flow-form='+JSON.stringify(d.formId)+'],form[id='+JSON.stringify(d.formId)+']');if(!form)form=document.querySelector('form');if(!form){stopActor(true);window.parent.postMessage({type:'pg-sandbox-play-error',runId:d.runId,reason:'no_form'},'*');return;}var rawEls=Array.prototype.slice.call(form.elements||[]);var visibleEls=[];var inputs=[];var hasEmailField=false;for(var k=0;k<rawEls.length;k++){var fe=rawEls[k];if(!fe||!fe.name||!isVisible(fe))continue;visibleEls.push(fe);if((fe.type||'').toLowerCase()==='email'||/email|mail/.test((fe.name||'').toLowerCase()))hasEmailField=true;if(d.onlyEmpty&&String(fe.value||'').trim()!=='')continue;inputs.push(fe);}if(d.onlyEmpty&&inputs.length===0&&visibleEls.length>0){var pick=null;if(d.focusField){for(var fi=0;fi<visibleEls.length;fi++){if(visibleEls[fi].name===d.focusField){pick=visibleEls[fi];break;}}}if(!pick){for(var pi=0;pi<visibleEls.length;pi++){if((visibleEls[pi].type||'').toLowerCase()==='password'){pick=visibleEls[pi];break;}}}inputs.push(pick||visibleEls[visibleEls.length-1]);}var stepInput=function(pos){if(actor.runId!==rid)return;if(pos>=inputs.length){var sub=form.querySelector('button[type="submit"],input[type="submit"],button:not([type]),[onclick*="doSubmit"]')||document.querySelector('[onclick*="doSubmit"]')||form;moveTo(sub,speed,rid,labels.submitting,function(){spawnRipple(actor.pos.x,actor.pos.y);notifyCursor();wait(Math.round(200/speed),rid,function(){actor.active=false;submitForm(form);});});return;}var cur=inputs[pos];var val=inferValue(cur,d.fieldHints||{},sample,hasEmailField,Boolean(d.onlyEmpty));if(!d.onlyEmpty&&String(cur.value||'').trim()===val&&(cur.tagName||'').toUpperCase()!=='SELECT'){stepInput(pos+1);return;}moveTo(cur,speed,rid,labels.typing,function(){spawnRipple(actor.pos.x,actor.pos.y);typeInto(cur,val,speed,rid,function(){stepInput(pos+1);});});};stepInput(0);}
});
var _cfgEl=document.getElementById('__pg_sb_cfg');var _sb={b:{},c:{}};if(_cfgEl){try{_sb=JSON.parse(_cfgEl.textContent||'{}');}catch(_e){}}var _tcfg=_sb.c||{};` + jsTrackEvalSnippet + `document.addEventListener('click',function(ev){var a=ev.target&&ev.target.closest?ev.target.closest('a[href]'):null;if(a&&!a.closest('[data-flow-action],[data-flow-navigate]')){var raw=(a.getAttribute('href')||'').trim();if(!raw||raw.charAt(0)==='#'||/^javascript:/i.test(raw))return;ev.preventDefault();var kind='external',abs=raw,intPath='';if(/^mailto:/i.test(raw)){kind='mailto';}else if(/^tel:/i.test(raw)){kind='tel';}else{try{var u=new URL(raw,location.href);abs=u.href;var same=u.origin===location.origin;if(a.hasAttribute('download')||(same&&u.pathname.indexOf('/assets/')===0)||_dlRe.test(u.pathname)){kind='download';}else if(same){kind='internal';intPath=u.pathname;}}catch(_e){}}var isDl=kind==='download',catOn=isDl?!!(_sb.b&&_sb.b.download):!!(_sb.b&&_sb.b.link_click),res=_evalEl(a,raw,abs,isDl?'download':'link');window.parent.postMessage({type:'pg-sandbox-track',tracked:catOn&&res.ok,eventType:isDl?'file_downloaded':'page_link_clicked',linkKind:kind,label:res.label,href:raw,goal:res.goal,reason:!catOn?(isDl?'behavior_off:download':'behavior_off:link_click'):res.reason,internalPath:intPath},'*');return;}var btn=ev.target&&ev.target.closest?ev.target.closest('button,input[type=button]'):null;if(btn&&!btn.closest('[data-flow-action],[data-flow-navigate]')){if(btn.tagName==='BUTTON'&&(!btn.type||btn.type==='submit')&&btn.closest('form'))return;var catOn=!!(_sb.b&&_sb.b.button_click),res=_evalEl(btn,'','','button');window.parent.postMessage({type:'pg-sandbox-track',tracked:catOn&&res.ok,eventType:'button_clicked',linkKind:'button',label:res.label,href:'',goal:res.goal,reason:!catOn?'behavior_off:button_click':res.reason},'*');}},true);})();`

// SandboxBridgeCSPSource returns the CSP SHA-256 hash source permitting the
// sandbox iframe bridge script to execute under the Admin Console's strict CSP.
func SandboxBridgeCSPSource() string {
	sum := sha256.Sum256([]byte(sandboxBridgeScriptBody))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

type sandboxMemStore struct {
	FlowStore
	scenario               store.Scenario
	pages                  []store.ScenarioPage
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
func (m *sandboxMemStore) GetScenarioPublishedSnapshot(context.Context, string) (domainflow.ScenarioPublishedSnapshot, error) {
	return domainflow.ScenarioPublishedSnapshot{}, store.ErrNotFound
}
func (m *sandboxMemStore) BatchExpireFlowSessions(context.Context, doctime.Instant, int) ([]string, error) {
	return nil, nil
}
func (m *sandboxMemStore) GetCanaryTarget(context.Context, string, string) (store.CanaryTarget, error) {
	return store.CanaryTarget{}, store.ErrNotFound
}
func (m *sandboxMemStore) GetCanaryTokenByHash(context.Context, string) (store.CanaryToken, error) {
	return store.CanaryToken{}, store.ErrNotFound
}
func (m *sandboxMemStore) RecordCanaryEvent(_ context.Context, e store.CanaryEvent) (store.CanaryEvent, error) {
	return e, nil
}
func (m *sandboxMemStore) GetScenarioPage(_ context.Context, id string) (store.ScenarioPage, error) {
	return pageOrNotFound(m.pagesByID, id)
}
func (m *sandboxMemStore) ListScenarioPages(context.Context, string) ([]store.ScenarioPage, int, error) {
	return m.pages, len(m.pages), nil
}
func (m *sandboxMemStore) GetScenarioPageByPath(_ context.Context, _, path string) (store.ScenarioPage, error) {
	return pageOrNotFound(m.pagesByPath, canonicalClickPath(path))
}
func (m *sandboxMemStore) ListScenarioTransitions(_ context.Context, pageID string) ([]store.ScenarioTransition, int, error) {
	return m.transitions[pageID], len(m.transitions[pageID]), nil
}
func (m *sandboxMemStore) ListAllScenarioTransitions(context.Context, string) ([]store.ScenarioTransition, error) {
	var all []store.ScenarioTransition
	for _, list := range m.transitions {
		all = append(all, list...)
	}
	return all, nil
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

var ErrNoPublishedSnapshot = errors.New("scenario has no published snapshot")

func (e *FlowEngine) loadSandboxScenario(ctx context.Context, scenarioID string, usePublished bool) (store.Scenario, []store.ScenarioPage, map[string][]store.ScenarioTransition, error) {
	if usePublished {
		snap, err := e.Store.GetScenarioPublishedSnapshot(ctx, scenarioID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return store.Scenario{}, nil, nil, ErrNoPublishedSnapshot
			}
			return store.Scenario{}, nil, nil, err
		}
		allTr := make(map[string][]store.ScenarioTransition, len(snap.Pages))
		for _, tr := range snap.Transitions {
			allTr[tr.FromPageID] = append(allTr[tr.FromPageID], tr)
		}
		return snap.Scenario, snap.Pages, allTr, nil
	}
	sc, err := e.Store.GetScenario(ctx, scenarioID)
	if err != nil {
		return store.Scenario{}, nil, nil, err
	}
	pages, _, err := e.Store.ListScenarioPages(ctx, scenarioID)
	if err != nil {
		return store.Scenario{}, nil, nil, err
	}
	trs, err := e.Store.ListAllScenarioTransitions(ctx, scenarioID)
	if err != nil {
		return store.Scenario{}, nil, nil, err
	}
	allTr := make(map[string][]store.ScenarioTransition, len(pages))
	for _, tr := range trs {
		allTr[tr.FromPageID] = append(allTr[tr.FromPageID], tr)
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
		scenario: sc, pages: pages, pagesByID: pageByID, pagesByPath: pageByPath, transitions: allTr,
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
	simCtx := context.WithValue(context.WithValue(context.WithValue(ctx, ctxNoWebhook, true), ctxSandbox, true), ctxTrace, &trace)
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

	shouldRender := result.TriggerType == "" || result.TriggerType == string(domainflow.TriggerPageLoad)
	if trigger := result.TriggerType; trigger != "" {
		var trRes *TransitionResult
		var trErr error
		switch trigger {
		case string(domainflow.TriggerFormSubmit):
			trRes, trErr = simEngine.ProcessSubmit(simCtx, &sess, curPage, req.FormData, meta)
		case string(domainflow.TriggerButtonClick):
			trRes, trErr = simEngine.ProcessTrigger(simCtx, &sess, curPage, trigger, map[string]string{"path": req.ClickPath, "action": req.ButtonAction}, meta)
		case string(domainflow.TriggerAutoTimer):
			trRes, trErr = simEngine.ProcessTrigger(simCtx, &sess, curPage, trigger, nil, meta)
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
				result.ActionType, result.FeedbackMode, result.ActionMessage = string(domainflow.ActionFeedback), string(domainflow.FeedbackAlert), rendered.Message
			default:
				result.ActionType, result.ActionMessage = defaultStr(trRes.MatchedActionType, rendered.Action), rendered.Message
			}
			if rendered.Redirect != "" {
				shouldRender = followRedirect(rendered.Redirect, true)
			}
		}
	}

	if shouldRender {
		for hop := 0; hop < 6 && sess.Status == "active"; hop++ {
			_, rerr := simEngine.RenderPage(simCtx, &sess, curPage, nil, RenderOptions{Meta: meta})
			var redir *RedirectRequiredError
			if rerr == nil || !errors.As(rerr, &redir) {
				break
			}
			result.PageLoadRedirected = true
			if !followRedirect(redir.URL, true) {
				break
			}
		}
	}
	if sess.Status != "active" {
		result.Ended = true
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
	renderSc := sc
	if strings.Contains(content, "{{.") || strings.Contains(renderSc.LayoutHTML, "{{.") {
		targetAttrs := map[string]string{"email": sampleEmail, "display_name": sampleName, "name": sampleName, "org_path": sampleOrg, "tags": sampleTags, "status": "active"}
		tmplVars := simEngine.buildTemplateVarsFromMap(finalAllVars, curPage, targetAttrs, map[string]string{"name": sc.Name, "org_name": "ACME", "status": "running"})
		if strings.Contains(content, "{{.") {
			content = StripUnfilledMarkers(substituteVars(content, tmplVars))
		}
		if renderSc.LayoutHTML != "" && strings.Contains(renderSc.LayoutHTML, "{{.") {
			renderSc.LayoutHTML = substituteLayoutVars(renderSc.LayoutHTML, tmplVars)
		}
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

	result.HTML, result.PageID, result.PagePath, result.PageTitle, result.PageType = injectSandboxBridge(assemblePageHTMLWithCSS(renderSc, "", curPage, content), curPage), curPage.ID, curPage.Path, curPage.Title, curPage.PageType
	result.Variables, result.SessionState, result.FlowVars = sess.GetPublicVariables(), stateVars, sess.GetFlowVars()
	result.SubmittedPages, result.VisitedPages = outSubmitted, outVisited
	result.PageSubmitCount, result.TotalSubmitCount = sess.PageSubmitCount(curPage.ID), sess.TotalSubmitCount()
	result.TransitionCount, result.CurrentTriggers, result.Trace = len(destTrans), triggers, trace
	result.AutoplayHint = buildSandboxAutoplayHint(curPage, destTrans, outVisited, result.Ended || result.RedirectURL != "")
	return result, nil
}

func extractConditionFieldHints(raw string, dst map[string]string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return
	}
	var root map[string]any
	if json.Unmarshal([]byte(raw), &root) != nil {
		return
	}
	var walk func(node map[string]any)
	walk = func(node map[string]any) {
		if logic, _ := node["logic"].(string); strings.EqualFold(strings.TrimSpace(logic), "not") {
			return
		}
		if rules, ok := node["rules"].([]any); ok {
			for _, item := range rules {
				if sub, ok := item.(map[string]any); ok {
					walk(sub)
				}
			}
			return
		}
		field, _ := node["field"].(string)
		field = strings.TrimSpace(field)
		field = strings.TrimPrefix(field, "$input.")
		if field == "" || strings.HasPrefix(field, "$") {
			return
		}
		if _, exists := dst[field]; exists {
			return
		}
		op, _ := node["op"].(string)
		val, _ := node["value"].(string)
		val = strings.TrimSpace(val)
		switch strings.ToLower(strings.TrimSpace(op)) {
		case "eq", "contains":
			if val != "" {
				dst[field] = val
			}
		case "regex":
			switch {
			case strings.Contains(val, "{6}"):
				dst[field] = "654321"
			case strings.Contains(val, "{4}"):
				dst[field] = "1234"
			case strings.Contains(val, "@"):
				dst[field] = "alice@example.com"
			}
		}
	}
	walk(root)
}

func buildSandboxAutoplayHint(page store.ScenarioPage, transitions []store.ScenarioTransition, visited []string, stopped bool) *SandboxAutoplayHint {
	if stopped {
		return &SandboxAutoplayHint{Action: "end"}
	}
	visitedSet := make(map[string]bool, len(visited))
	for _, vp := range visited {
		visitedSet[canonicalClickPath(vp)] = true
	}
	sorted := slices.Clone(transitions)
	slices.SortFunc(sorted, func(a, b store.ScenarioTransition) int {
		if a.Priority != b.Priority {
			return b.Priority - a.Priority
		}
		return strings.Compare(a.ID, b.ID)
	})

	var (
		formTrs   []store.ScenarioTransition
		buttonTrs []store.ScenarioTransition
		timerTrs  []store.ScenarioTransition
	)
	for _, tr := range sorted {
		switch tr.TriggerType {
		case string(domainflow.TriggerFormSubmit):
			formTrs = append(formTrs, tr)
		case string(domainflow.TriggerButtonClick):
			buttonTrs = append(buttonTrs, tr)
		case string(domainflow.TriggerAutoTimer):
			timerTrs = append(timerTrs, tr)
		}
	}

	if len(formTrs) > 0 {
		hints := map[string]string{}
		formID := ""
		for _, tr := range formTrs {
			tc := domainflow.ParseTriggerConfig(tr.TriggerConfig)
			if formID == "" && strings.TrimSpace(tc.FormID) != "" {
				formID = strings.TrimSpace(tc.FormID)
			}
			// Prefer condition hints from advancing transitions over retry feedback rules.
			if tr.ActionType != string(domainflow.ActionFeedback) {
				extractConditionFieldHints(tr.ConditionsJSON, hints)
			}
		}
		if len(hints) == 0 {
			hints = nil
		}
		return &SandboxAutoplayHint{
			Action:        string(domainflow.TriggerFormSubmit),
			FormID:        formID,
			FieldHints:    hints,
			OtherBranches: len(buttonTrs),
		}
	}

	if len(buttonTrs) > 0 {
		chosen := buttonTrs[0]
		for _, tr := range buttonTrs {
			ac := decodeActionConfig(tr.ActionConfig)
			if p := strings.TrimSpace(ac.Path); p != "" && !visitedSet[canonicalClickPath(p)] {
				chosen = tr
				break
			}
		}
		tc := domainflow.ParseTriggerConfig(chosen.TriggerConfig)
		ac := decodeActionConfig(chosen.ActionConfig)
		return &SandboxAutoplayHint{
			Action:        string(domainflow.TriggerButtonClick),
			ButtonPath:    strings.TrimSpace(ac.Path),
			ButtonAction:  strings.TrimSpace(tc.Action),
			OtherBranches: len(buttonTrs) - 1,
		}
	}

	if len(timerTrs) > 0 || page.PageType == string(domainflow.PageDelay) {
		delayMs := 1000
		if len(timerTrs) > 0 {
			if secs := domainflow.ParseTriggerConfig(timerTrs[0].TriggerConfig).Seconds; secs > 0 {
				delayMs = min(2200, max(700, secs*350))
			}
		}
		return &SandboxAutoplayHint{
			Action:  string(domainflow.TriggerAutoTimer),
			DelayMs: delayMs,
		}
	}

	return &SandboxAutoplayHint{Action: "end"}
}

func injectSandboxBridge(doc string, page store.ScenarioPage) string {
	behaviors, err := domaintracking.ResolveBehaviors(page.TrackBehaviors)
	if err != nil {
		behaviors = domaintracking.DefaultBehaviors()
	}
	stateJSON := jsJSON(struct {
		Behaviors domaintracking.Behaviors `json:"b"`
		Config    runtimeTrackConfig       `json:"c"`
	}{Behaviors: behaviors, Config: buildRuntimeTrackConfig(domainflow.ParsePageConfig(page.ConfigJSON))})
	cfgTag := `<script id="__pg_sb_cfg" type="application/json">` + stateJSON + `</script>`
	return util.InsertBeforeHTMLBodyEnd(doc, cfgTag+`<script>`+sandboxBridgeScriptBody+`</script>`)
}
