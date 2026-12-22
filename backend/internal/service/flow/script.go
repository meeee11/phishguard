package flow

import (
	"encoding/json"
	"html"
	"strconv"
	"strings"
	"sync"

	domainflow "fishtool/internal/domain/flow"
	domaintracking "fishtool/internal/domain/tracking"
	"fishtool/internal/store"
)

const defaultDocumentCSS = `:root{color-scheme:light}*{box-sizing:border-box}body{margin:0;min-height:100vh;padding:32px 16px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif;line-height:1.6;color:#0f172a;background:linear-gradient(180deg,#f8fafc 0%,#eef2f7 100%)}h1,h2,h3{margin:0 0 10px;line-height:1.3;letter-spacing:-.01em}p{margin:0 0 14px;color:#475569}form{display:flex;flex-direction:column;gap:12px;max-width:420px;margin:24px auto;padding:28px;background:#fff;border:1px solid #e2e8f0;border-radius:14px;box-shadow:0 12px 30px -12px rgba(15,23,42,.12)}label{font-size:13px;font-weight:600;color:#1e293b}input,select,textarea{width:100%;padding:10px 12px;border:1px solid #cbd5e1;border-radius:10px;font:inherit;font-size:14px;background:#fff;color:#0f172a;transition:border-color .15s,box-shadow .15s}input:focus-visible,select:focus-visible,textarea:focus-visible{outline:none;border-color:#2563eb;box-shadow:0 0 0 3px rgba(37,99,235,.14)}button{padding:11px 16px;border:0;border-radius:10px;background:#2563eb;color:#fff;font:inherit;font-weight:600;font-size:14px;cursor:pointer;transition:background-color .15s}button:hover{background:#1d4ed8}`

// indexASCIIFold returns the byte offset of lowerNeedle (which must be all
// lowercase ASCII) inside s without allocating a lowercased copy of s.
func indexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return 0
	}
	if n > len(s) {
		return -1
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	limit := len(s) - n
	for i := 0; i <= limit; i++ {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// lastIndexASCIIFold returns the last byte offset of lowerNeedle (lowercase
// ASCII) inside s without allocating a lowercased copy of s.
func lastIndexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return len(s)
	}
	if n > len(s) {
		return -1
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	for i := len(s) - n; i >= 0; i-- {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func insertAfterOpenTag(content, lowerTag, snippet string) (string, bool) {
	if i := indexASCIIFold(content, lowerTag); i >= 0 {
		if j := strings.IndexByte(content[i:], '>'); j >= 0 {
			return content[:i+j+1] + snippet + content[i+j+1:], true
		}
	}
	return content, false
}

func EnsureDocumentShell(content, title string) string {
	escTitle := "<title>" + html.EscapeString(title) + "</title>"
	if indexASCIIFold(content, "<html") < 0 {
		return `<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">` + escTitle + "<style>" + defaultDocumentCSS + "</style></head><body>" + content + "</body></html>"
	}
	if indexASCIIFold(content, "<title") < 0 {
		if out, ok := insertAfterOpenTag(content, "<head", escTitle); ok {
			return out
		}
		if out, ok := insertAfterOpenTag(content, "<html", "<head>"+escTitle+"</head>"); ok {
			return out
		}
	}
	return content
}

var (
	flowScriptCacheMu sync.RWMutex
	flowScriptCache   = make(map[scriptCacheKey]string, 64)
	jsStrReplacer     = strings.NewReplacer("\\", "\\\\", "'", "\\'", "\n", "\\n", "\r", "\\r", "</", "<\\/", "<!--", "<\\!--", "\u2028", "\\u2028", "\u2029", "\\u2029")
	behaviorOrder     = [...]string{
		domaintracking.BehaviorFocus, domaintracking.BehaviorBlur, domaintracking.BehaviorInput, domaintracking.BehaviorHeartbeat,
		domaintracking.BehaviorPageLeave, domaintracking.BehaviorLinkClick, domaintracking.BehaviorDownload, domaintracking.BehaviorButtonClick,
	}
)

type scriptCacheKey struct {
	pageID, pageType, configJSON, flowPrefix, eventPrefix, assetsPrefix, mountPrefix string
	behaviorMask                                                                     uint16
	autoTimerSeconds                                                                 int
	autoTimerSilent                                                                  bool
	redactPasswords                                                                  bool
	cookieSession                                                                    bool
	tokenParam                                                                       string
}

func behaviorBitmask(behaviors domaintracking.Behaviors) uint16 {
	if behaviors == nil {
		return 0xff
	}
	var m uint16
	for i, k := range behaviorOrder {
		if behaviors[k] {
			m |= 1 << i
		}
	}
	return m
}

func cachedFlowJS(page store.ScenarioPage, opts scriptOptions) string {
	norm := normalizeRenderOptions(RenderOptions{FlowPrefix: opts.FlowPrefix, EventPrefix: opts.EventPrefix, AssetsPrefix: opts.AssetsPrefix, MountPrefix: opts.MountPrefix})
	key := scriptCacheKey{page.ID, page.PageType, page.ConfigJSON, norm.FlowPrefix, norm.EventPrefix, norm.AssetsPrefix, norm.MountPrefix, behaviorBitmask(opts.Behaviors), opts.AutoTimerSeconds, opts.AutoTimerSilent, opts.RedactPasswords, opts.CookieSession, opts.TokenParam}
	flowScriptCacheMu.RLock()
	js, ok := flowScriptCache[key]
	flowScriptCacheMu.RUnlock()
	if ok {
		return js
	}
	var cfg struct {
		DelaySeconds int    `json:"delay_seconds"`
		Message      string `json:"message"`
	}
	if page.ConfigJSON != "" && page.ConfigJSON != "{}" {
		_ = json.Unmarshal([]byte(page.ConfigJSON), &cfg)
	}
	if cfg.DelaySeconds <= 0 && opts.AutoTimerSeconds > 0 {
		cfg.DelaySeconds = opts.AutoTimerSeconds
	}
	js = buildFlowJS(page, cfg.DelaySeconds, cfg.Message, opts)
	flowScriptCacheMu.Lock()
	if len(flowScriptCache) >= flowScriptCacheCap {
		clear(flowScriptCache)
	}
	flowScriptCache[key] = js
	flowScriptCacheMu.Unlock()
	return js
}

const anonSubmitNotice = "请从邮件中的专属链接打开本页面后再提交。"

func jsStr(s string) string { return "'" + jsStrReplacer.Replace(s) + "'" }

type RenderOptions struct {
	FlowPrefix, EventPrefix, AssetsPrefix, MountPrefix string
	Meta                                               SubmitMeta
	RedactPasswords                                    bool
	RedactPasswordsResolved                            bool
	PageToken                                          string
	CookieSession                                      bool
	TokenParam                                         string
}

func trimPrefixOrDefault(s, def string) string {
	if v := strings.Trim(strings.TrimSpace(s), "/"); v != def {
		return v
	}
	return ""
}

func normalizeRenderOptions(opts RenderOptions) RenderOptions {
	if opts.FlowPrefix == "" && opts.EventPrefix == "" && opts.AssetsPrefix == "" && opts.MountPrefix == "" {
		return opts
	}
	mp := strings.Trim(strings.TrimSpace(opts.MountPrefix), "/")
	if mp != "" {
		mp = "/" + mp
	}
	return RenderOptions{
		FlowPrefix:              trimPrefixOrDefault(opts.FlowPrefix, "flow"),
		EventPrefix:             trimPrefixOrDefault(opts.EventPrefix, "event"),
		AssetsPrefix:            trimPrefixOrDefault(opts.AssetsPrefix, "assets"),
		MountPrefix:             mp,
		Meta:                    opts.Meta,
		RedactPasswords:         opts.RedactPasswords,
		RedactPasswordsResolved: opts.RedactPasswordsResolved,
		PageToken:               opts.PageToken,
		CookieSession:           opts.CookieSession,
		TokenParam:              opts.TokenParam,
	}
}

type scriptOptions struct {
	Behaviors                                          domaintracking.Behaviors
	Anonymous                                          bool
	FlowPrefix, EventPrefix, AssetsPrefix, MountPrefix string
	AutoTimerSeconds                                   int
	AutoTimerSilent                                    bool
	RedactPasswords                                    bool
	PageToken                                          string
	CookieSession                                      bool
	TokenParam                                         string
}

func insertBeforeBodyEnd(doc, snippet string, caseInsensitive bool) string {
	var idx int
	if caseInsensitive {
		idx = lastIndexASCIIFold(doc, "</body>")
		if idx == -1 {
			idx = lastIndexASCIIFold(doc, "</html>")
		}
	} else {
		idx = strings.LastIndex(doc, "</body>")
		if idx == -1 {
			idx = strings.LastIndex(doc, "</html>")
		}
	}
	if idx == -1 {
		return doc + snippet
	}
	return doc[:idx] + snippet + doc[idx:]
}

func jsJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return strings.ReplaceAll(string(b), "</", "<\\/")
}

type runtimeTrackConfig struct {
	Mode          string                        `json:"m,omitempty"`
	Rules         []domainflow.PageTrackingRule `json:"r,omitempty"`
	ExcludeFields []string                      `json:"ef,omitempty"`
	PreserveToken bool                          `json:"pt"`
}

func buildRuntimeTrackConfig(page store.ScenarioPage) runtimeTrackConfig {
	cfg := domainflow.ParsePageConfig(page.ConfigJSON)
	out := runtimeTrackConfig{PreserveToken: true}
	if cfg.Tracking == nil {
		return out
	}
	out.Mode, out.Rules = string(cfg.Tracking.Mode), cfg.Tracking.Rules
	out.PreserveToken = cfg.Tracking.EffectivePreserveTokenOnExcluded()
	if len(cfg.Tracking.ExcludeFields) > 0 {
		out.ExcludeFields = make([]string, 0, len(cfg.Tracking.ExcludeFields))
		for _, f := range cfg.Tracking.ExcludeFields {
			out.ExcludeFields = append(out.ExcludeFields, strings.ToLower(strings.TrimSpace(f)))
		}
	}
	return out
}

const jsTrackEvalSnippet = `var _dlRe=/\.(pdf|docx?|xlsx?|pptx?|zip|rar|7z|tar|gz|csv|txt|rtf|dmg|pkg|msi)(\?.*)?$/i;function _matchRule(r,el,rawHref,absHref,txt){var m=r.match,v=r.value||'';if(!v)return false;if(m==='href'){if(rawHref===v||absHref===v)return true;try{var u1=new URL(rawHref,location.href),u2=new URL(v,location.href);return u1.origin===u2.origin&&u1.pathname+u1.search===u2.pathname+u2.search;}catch(_e){return false;}}if(m==='id')return el.id===v;if(m==='text')return txt===v;if(m==='selector'){try{return !!(el.matches&&el.matches(v));}catch(_e){return false;}}if(m==='url_contains')return rawHref.indexOf(v)!==-1||absHref.indexOf(v)!==-1;if(m==='url_prefix')return rawHref.indexOf(v)===0||absHref.indexOf(v)===0;return false;}function _evalEl(el,rawHref,absHref){var txt=String(el.textContent||'').replace(/\s+/g,' ').trim(),lbl=el.getAttribute('data-track-label')||el.getAttribute('aria-label')||txt.slice(0,120)||rawHref,goal=el.getAttribute('data-track-goal')==='1'||el.getAttribute('data-track-goal')==='true';if(el.hasAttribute('data-no-track'))return{ok:false,label:lbl,goal:goal,reason:'data-no-track'};var rs=(_tcfg&&_tcfg.r)||[],broad=null;for(var i=0;i<rs.length;i++){var r=rs[i];if(!_matchRule(r,el,rawHref,absHref,txt))continue;var res={ok:!!r.track,label:r.label||lbl,goal:goal||!!r.goal,reason:(r.track?'rule_include:':'rule_exclude:')+r.value};if(r.match==='href'||r.match==='id'||r.match==='text')return res;if(!broad)broad=res;}if(broad)return broad;var dt=el.getAttribute('data-track');if(dt&&dt!=='0'&&dt!=='false')return{ok:true,label:lbl,goal:goal,reason:'data-track'};if(_tcfg&&_tcfg.m==='only_selected')return{ok:false,label:lbl,goal:goal,reason:'whitelist'};return{ok:true,label:lbl,goal:goal,reason:'default'};}`

func buildFlowJS(page store.ScenarioPage, delaySeconds int, delayMessage string, opts scriptOptions) string {
	behaviors := opts.Behaviors
	if behaviors == nil {
		behaviors = domaintracking.DefaultBehaviors()
	}
	norm := normalizeRenderOptions(RenderOptions{FlowPrefix: opts.FlowPrefix, EventPrefix: opts.EventPrefix, AssetsPrefix: opts.AssetsPrefix, MountPrefix: opts.MountPrefix})
	flowBaseJS, eventBaseJS, assetsBaseJS := jsStr("/"+defaultStr(norm.FlowPrefix, "flow")+"/"), jsStr("/"+defaultStr(norm.EventPrefix, "event")+"/"), jsStr("/"+defaultStr(norm.AssetsPrefix, "assets")+"/")
	trackCfgJS := jsJSON(buildRuntimeTrackConfig(page))
	hasLinkClick, hasDownload, hasBtnClick := behaviors[domaintracking.BehaviorLinkClick], behaviors[domaintracking.BehaviorDownload], behaviors[domaintracking.BehaviorButtonClick]
	hasInputTracking := behaviors[domaintracking.BehaviorFocus] || behaviors[domaintracking.BehaviorBlur] || behaviors[domaintracking.BehaviorInput]
	redactPw := opts.RedactPasswords || domainflow.ParsePageConfig(page.ConfigJSON).RedactPasswords
	redactPwJS := strconv.FormatBool(redactPw)
	tokenParam := opts.TokenParam
	if tokenParam == "" {
		tokenParam = "t"
	}
	cookieModeJS := strconv.FormatBool(opts.CookieSession)

	var buf strings.Builder
	buf.WriteString("<script>(function(){var _tp=" + jsStr(tokenParam) + ";var _ck=" + cookieModeJS + ";var _tk=window.__pgt||new URLSearchParams(location.search).get(_tp)||'';var _pid=" + jsStr(page.ID) + ";var _rpw=" + redactPwJS + ";")
	buf.WriteString("var _pwRe=/password|passwd|pwd|passphrase|passcode|passkey|user[_-]?pass|login[_-]?pass|new[_-]?pass|old[_-]?pass|confirm[_-]?pass|repass|upass|pass[12]|login[_-]?pw|user[_-]?pw|upw|pin_?code|mima|密码|口令|(?:^|\\.)(pass|pw|pin)(?:$|\\.)/i;function _tagPw(){try{var ins=document.querySelectorAll('input[type=password]');for(var i=0;i<ins.length;i++){ins[i].dataset.pgPw='1';}}catch(_e){}}_tagPw();if(document.readyState==='loading'){document.addEventListener('DOMContentLoaded',_tagPw);}function _isPw(el){if(!el)return false;if(String(el.type||'').toLowerCase()==='password'||(el.dataset&&el.dataset.pgPw==='1'))return true;return _pwRe.test(String(el.name||''));}")
	navPre := ""
	if norm.MountPrefix != "" {
		buf.WriteString("var _mpfx=" + jsStr(norm.MountPrefix) + ";function _mp(p){if(!p||p.charAt(0)!=='/'||p.indexOf('//')===0)return p;if(p===_mpfx||p.indexOf(_mpfx+'/')===0)return p;return _mpfx+p;}")
		navPre = "url=_mp(url);"
	}
	buf.WriteString("function _nav(url){" + navPre + "if(_ck||!_tk)return url;try{var u=new URL(url,location.href);if(u.origin!==location.origin)return url;u.searchParams.set(_tp,_tk);return u.pathname+u.search+u.hash;}catch(_e){return url;}}")
	buf.WriteString("function _busy(f,on){var b=f.querySelectorAll('button,input[type=submit]');for(var i=0;i<b.length;i++){b[i].disabled=on;}f.style.opacity=on?'0.6':'';}function _fb(res,f){try{window.dispatchEvent(new CustomEvent(res.custom_event||'pg:flow',{detail:res}));}catch(_e){}if(f&&res.clear_fields&&res.clear_fields.length){for(var ci=0;ci<res.clear_fields.length;ci++){try{var cel=f.querySelector('[name='+JSON.stringify(res.clear_fields[ci])+']');if(cel)cel.value='';}catch(_e){}}}if(f&&res.focus_field){try{var fel=f.querySelector('[name='+JSON.stringify(res.focus_field)+']');if(fel&&fel.focus)fel.focus();}catch(_e){}}if(!(res.action==='alert'||res.action==='feedback')||!res.message)return;if(res.feedback_mode==='inline'){var box=null;if(res.error_selector){try{box=document.querySelector(res.error_selector);}catch(_e){}}if(!box&&f)box=f.querySelector('[data-flow-error],#flow-error');if(!box)box=document.querySelector('[data-flow-error],#flow-error');if(!box&&f){box=document.createElement('div');box.setAttribute('data-flow-error','1');box.style.cssText='margin:10px 0;padding:10px 12px;border-radius:8px;background:#fef2f2;border:1px solid #fecaca;color:#b91c1c;font-size:13px';f.insertBefore(box,f.firstChild);}if(box){box.textContent=res.message;box.style.display='block';return;}}if(res.feedback_mode==='toast'){var t=document.getElementById('_pg_toast');if(!t){t=document.createElement('div');t.id='_pg_toast';t.style.cssText='position:fixed;top:20px;left:50%;transform:translateX(-50%);z-index:99999;padding:10px 16px;border-radius:8px;background:#111827;color:#fff;font-size:14px;box-shadow:0 8px 24px rgba(0,0,0,.22)';document.body.appendChild(t);}t.textContent=res.message;t.style.display='block';clearTimeout(t._tm);t._tm=setTimeout(function(){t.style.display='none';},4000);return;}alert(res.message);}document.addEventListener('submit',function(e){if(!_tk){e.preventDefault();alert(" + jsStr(anonSubmitNotice) + ");return;}e.preventDefault();var d={},pw=[],f=e.target,_fid=f.getAttribute('data-flow-form')||f.id||'';for(var els=f.elements,i=0;i<els.length;i++){var el=els[i];if(!el.name||el.disabled)continue;if((el.type==='checkbox'||el.type==='radio')&&!el.checked)continue;var val=String(el.value||'');var isP=_isPw(el);if(isP&&pw.indexOf(el.name)===-1)pw.push(el.name);d[el.name]=(_rpw&&isP&&val)?('[REDACTED:len='+val.length+']'):val;}_busy(f,true);setTimeout(function(){_busy(f,false);},10000);fetch(" + flowBaseJS + "+_tk+'/submit',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({event_type:'form_submitted',page_id:_pid,form_id:_fid,fields:d,password_fields:pw})}).then(function(r){return r.json()}).then(function(res){function _done(){if(res.redirect){window.location.href=_nav(res.redirect);return;}_busy(f,false);_fb(res,f);}if(res.delay_ms>0){setTimeout(_done,Math.min(res.delay_ms,5000));}else{_done();}}).catch(function(){_busy(f,false);});});window.doSubmit=function(){var f=document.querySelector('form');if(f)f.dispatchEvent(new Event('submit',{cancelable:true,bubbles:true}));};function _bev(t,m,dur,vis){if(!_tk)return;var _p=JSON.stringify({event_type:t,page_id:_pid,duration_ms:dur||0,visible_state:vis||'',metadata_json:typeof m==='string'?m:JSON.stringify(m)});if(navigator.sendBeacon){navigator.sendBeacon(" + eventBaseJS + "+_tk,new Blob([_p],{type:'application/json'}));}else{try{fetch(" + eventBaseJS + "+_tk,{method:'POST',headers:{'Content-Type':'application/json'},body:_p,keepalive:true});}catch(_e){}}}")

	if hasInputTracking || hasLinkClick || hasDownload || hasBtnClick {
		buf.WriteString("var _tcfg=" + trackCfgJS + ";")
	}
	if hasInputTracking {
		buf.WriteString("function _exf(el){if(!el)return true;if(el.hasAttribute&&el.hasAttribute('data-no-track'))return true;var ef=_tcfg.ef;if(!ef||!ef.length)return false;var n=String(el.name||'').toLowerCase();for(var i=0;i<ef.length;i++){if(ef[i]===n)return true;}return false;}")
	}
	valExpr := "String(el.value||'').slice(0,512)"
	if hasInputTracking && redactPw {
		buf.WriteString("function _pVal(el){var v=String(el.value||'');if(!v)return '';if(_isPw(el)){return '[REDACTED:len='+v.length+']';}return v.slice(0,512);}")
		valExpr = "_pVal(el)"
	}
	if behaviors[domaintracking.BehaviorFocus] {
		buf.WriteString("document.addEventListener('focusin',function(e){var el=e.target;if(el.name&&(el.tagName==='INPUT'||el.tagName==='TEXTAREA'||el.tagName==='SELECT')&&!_exf(el)){_bev('input_focused',JSON.stringify({field:el.name,type:el.type||el.tagName}));}});")
	}
	if behaviors[domaintracking.BehaviorBlur] {
		buf.WriteString("document.addEventListener('focusout',function(e){var el=e.target;if(el.name&&(el.tagName==='INPUT'||el.tagName==='TEXTAREA'||el.tagName==='SELECT')&&!_exf(el)){_bev('input_blurred',JSON.stringify({field:el.name,type:el.type||el.tagName,value:" + valExpr + "}));}});")
	}
	if behaviors[domaintracking.BehaviorInput] {
		buf.WriteString("var _typeTimers={};document.addEventListener('input',function(e){var el=e.target;if(el.name&&(el.tagName==='INPUT'||el.tagName==='TEXTAREA')&&!_exf(el)){var k=el.name;if(_typeTimers[k])clearTimeout(_typeTimers[k]);_typeTimers[k]=setTimeout(function(){delete _typeTimers[k];_bev('input_typed',JSON.stringify({field:k,type:el.type||el.tagName,value:" + valExpr + "}));},2000);}});")
	}
	buf.WriteString("var _st=Date.now(),_visMs=0,_visAt=document.visibilityState==='hidden'?0:Date.now();document.addEventListener('visibilitychange',function(){if(document.visibilityState==='hidden'){if(_visAt){_visMs+=Date.now()-_visAt;_visAt=0;}}else{if(!_visAt)_visAt=Date.now();}});function _activeMs(){return _visMs+(_visAt?(Date.now()-_visAt):0);}")
	if behaviors[domaintracking.BehaviorHeartbeat] {
		buf.WriteString("setInterval(function(){_bev('page_heartbeat',JSON.stringify({elapsed_ms:Date.now()-_st,active_ms:_activeMs()}),_activeMs(),document.visibilityState||'visible');},10000);")
	}
	if behaviors[domaintracking.BehaviorPageLeave] {
		buf.WriteString("var _leftSent=false;function _sendLeave(){if(_leftSent)return;_leftSent=true;var am=_activeMs();_bev('page_left',JSON.stringify({elapsed_ms:Date.now()-_st,active_ms:am}),am,document.visibilityState||'hidden');}window.addEventListener('pagehide',_sendLeave);window.addEventListener('beforeunload',_sendLeave);")
	}
	if hasLinkClick || hasDownload || hasBtnClick {
		buf.WriteString(jsTrackEvalSnippet)
	}
	if hasLinkClick || hasDownload {
		hasLkJS, hasDlJS := strconv.FormatBool(hasLinkClick), strconv.FormatBool(hasDownload)
		buf.WriteString("function _handleAnchor(e){if(e.type==='auxclick'&&e.button!==1)return;var a=e.target&&e.target.closest?e.target.closest('a[href]'):null;if(!a||a.closest('[data-flow-action],[data-flow-navigate]'))return;var raw=(a.getAttribute('href')||'').trim();if(!raw||raw.charAt(0)==='#'||/^javascript:/i.test(raw))return;var kind='external',abs=raw,same=false,isAsset=false;if(/^mailto:/i.test(raw)){kind='mailto';}else if(/^tel:/i.test(raw)){kind='tel';}else{try{var u=new URL(raw,location.href);abs=u.href;same=u.origin===location.origin;isAsset=same&&u.pathname.indexOf(" + assetsBaseJS + ")===0;if(a.hasAttribute('download')||isAsset||_dlRe.test(u.pathname)){kind='download';}else if(same){kind='internal';}}catch(_e){}}var res=_evalEl(a,raw,abs),isDl=kind==='download',catOn=isDl?" + hasDlJS + ":" + hasLkJS + ";if(kind==='internal'&&_tk&&(res.ok||_tcfg.pt!==false)){a.href=_nav(raw);}if(isAsset&&_tk&&catOn&&res.ok){if(_ck)return;try{var au=new URL(raw,location.href);au.searchParams.set(_tp,_tk);au.searchParams.set('dl','1');if(res.label)au.searchParams.set('lbl',res.label.slice(0,120));if(res.goal)au.searchParams.set('goal','1');a.href=au.pathname+au.search+au.hash;}catch(_e){}return;}if(!_tk||!catOn||!res.ok)return;var txt=String(a.textContent||'').replace(/\\s+/g,' ').trim().slice(0,120);_bev(isDl?'file_downloaded':'page_link_clicked',{href:abs.slice(0,1024),label:String(res.label||'').slice(0,128),text:txt,link_kind:kind,from_path:location.pathname,target_attr:a.getAttribute('target')||'',goal:!!res.goal});}document.addEventListener('click',_handleAnchor);document.addEventListener('auxclick',_handleAnchor);")
	}
	if hasBtnClick {
		buf.WriteString("document.addEventListener('click',function(e){var btn=e.target&&e.target.closest?e.target.closest('button,input[type=button]'):null;if(!btn||btn.closest('[data-flow-action],[data-flow-navigate]'))return;if(btn.tagName==='BUTTON'&&(!btn.type||btn.type==='submit')&&btn.closest('form'))return;var res=_evalEl(btn,btn.id||'',btn.id||'');if(!_tk||!res.ok)return;_bev('button_clicked',{button:String(res.label||'').slice(0,128),id:btn.id||'',from_path:location.pathname,goal:!!res.goal});});")
	}
	if delaySeconds > 0 {
		msg, secStr := defaultStr(delayMessage, "请稍候..."), strconv.Itoa(delaySeconds)
		buf.WriteString("document.body.dataset.flowDelay='" + secStr + "';var _el=document.querySelector('[data-flow-countdown],#flow-countdown');")
		if page.PageType == "delay" && !opts.AutoTimerSilent {
			buf.WriteString("if(!_el){_el=document.createElement('div');_el.id='flow-countdown';_el.style.cssText='position:fixed;top:50%;left:50%;transform:translate(-50%,-50%);font-size:48px;z-index:9999';_el.textContent=" + jsStr(msg) + ";document.body.appendChild(_el);}")
		}
		buf.WriteString("var _sec=" + secStr + ";var _t=setInterval(function(){if(_el)_el.textContent=_sec;if(--_sec<0){clearInterval(_t);if(!_tk)return;fetch(" + flowBaseJS + "+_tk+'/trigger?type=auto_timer').then(function(r){return r.json()}).then(function(res){if(res.redirect){window.location.href=_nav(res.redirect);return;}_fb(res,null);}).catch(function(){});}},1000);")
	}
	anonNav := "b.dataset.flowNavigate"
	if norm.MountPrefix != "" {
		anonNav = "_mp(b.dataset.flowNavigate)"
	}
	buf.WriteString("document.addEventListener('click',function(e){var b=e.target&&e.target.closest?e.target.closest('[data-flow-action],[data-flow-navigate]'):null;if(b){e.preventDefault();var _act=b.dataset.flowAction||'',_np=b.dataset.flowNavigate||'';if(!_tk&&!b.dataset.flowNavigate)return;if(!_tk){var _an=" + anonNav + ";if(location.search){_an+=(_an.indexOf('?')>=0?'&'+location.search.slice(1):location.search);}location.href=_an;return;}navigator.sendBeacon(" + eventBaseJS + "+_tk,JSON.stringify({event_type:'button_clicked',page_id:_pid,metadata_json:JSON.stringify({button:b.textContent.trim(),action:_act,navigate_to:_np})}));fetch(" + flowBaseJS + "+_tk+'/trigger?type=button_click&path='+encodeURIComponent(_np)+(_act?'&action='+encodeURIComponent(_act):'')).then(function(r){return r.json()}).then(function(res){if(res.redirect){window.location.href=_nav(res.redirect);return;}_fb(res,null);}).catch(function(){});}});})();</script>")
	return buf.String()
}
