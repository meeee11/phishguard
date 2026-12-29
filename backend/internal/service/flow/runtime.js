(function (cfg) {
  'use strict';

  var pageId = cfg.pid || '';
  var flowBase = cfg.fb || '/flow/';
  var eventBase = cfg.eb || '/event/';
  var assetsBase = cfg.ab || '/assets/';
  var mountPrefix = cfg.mp || '';
  var tokenParam = cfg.tp || 't';
  var cookieMode = Boolean(cfg.ck);
  var sessionActive = Boolean(cfg.st);
  var redactPw = Boolean(cfg.rpw);
  var anonNotice = cfg.an || '';
  var bm = typeof cfg.bm === 'number' ? cfg.bm : 0xff;
  var tcfg = cfg.tc || { pt: true };

  var hasFocus = (bm & 1) !== 0;
  var hasBlur = (bm & 2) !== 0;
  var hasInput = (bm & 4) !== 0;
  var hasHeartbeat = (bm & 8) !== 0;
  var hasPageLeave = (bm & 16) !== 0;
  var hasLinkClick = (bm & 32) !== 0;
  var hasDownload = (bm & 64) !== 0;
  var hasBtnClick = (bm & 128) !== 0;

  var urlToken = '';
  if (!cookieMode) {
    try {
      var sp = new URLSearchParams(location.search);
      urlToken = sp.get(tokenParam) || '';
    } catch (_e) {
      urlToken = '';
    }
  }

  function hasSession() {
    return sessionActive && (cookieMode || Boolean(urlToken));
  }

  function submitURL() {
    return cookieMode ? flowBase + 'submit' : flowBase + urlToken + '/submit';
  }

  function triggerURL(query) {
    var base = cookieMode ? flowBase + 'trigger' : flowBase + urlToken + '/trigger';
    return query ? base + '?' + query : base;
  }

  function eventURL() {
    if (cookieMode) {
      return eventBase.length > 1 && eventBase.charAt(eventBase.length - 1) === '/'
        ? eventBase.slice(0, -1)
        : eventBase;
    }
    return eventBase + urlToken;
  }

  var pwRe = /password|passwd|pwd|passphrase|passcode|passkey|user[_-]?pass|login[_-]?pass|new[_-]?pass|old[_-]?pass|confirm[_-]?pass|repass|upass|pass[12]|login[_-]?pw|user[_-]?pw|upw|pin_?code|mima|密码|口令|(?:^|\.)(pass|pw|pin)(?:$|\.)/i;

  function tagPasswordInputs() {
    try {
      var ins = document.querySelectorAll('input[type=password]');
      for (var i = 0; i < ins.length; i++) {
        ins[i].dataset.pgPw = '1';
      }
    } catch (_e) {}
  }

  tagPasswordInputs();
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', tagPasswordInputs);
  }

  function isPasswordInput(el) {
    if (!el) return false;
    if (String(el.type || '').toLowerCase() === 'password' || (el.dataset && el.dataset.pgPw === '1')) {
      return true;
    }
    return pwRe.test(String(el.name || ''));
  }

  function applyMount(path) {
    if (!mountPrefix || !path) {
      return path;
    }
    // Only rewrite root-relative scenario paths (matching server-side applyMountPrefix)
    // so full http(s):// ActionRedirect and cross-mount URLs are preserved verbatim.
    if (path.charAt(0) !== '/' || path.indexOf('//') === 0) {
      return path;
    }
    if (path.indexOf(mountPrefix) === 0) {
      var next = path.charAt(mountPrefix.length);
      if (next === '' || next === '/' || next === '?' || next === '#') {
        return path;
      }
    }
    return mountPrefix + path;
  }

  function buildNavURL(url) {
    url = applyMount(url);
    if (cookieMode || !urlToken) return url;
    try {
      var u = new URL(url, location.href);
      if (u.origin !== location.origin) return url;
      u.searchParams.set(tokenParam, urlToken);
      return u.pathname + u.search + u.hash;
    } catch (_e) {
      return url;
    }
  }

  function setBusy(form, on) {
    var btns = form.querySelectorAll('button,input[type=submit],input[type=image]');
    for (var i = 0; i < btns.length; i++) {
      var b = btns[i];
      if (on) {
        if (b.disabled && !b.dataset.pgBusyDisabled) {
          b.dataset.pgInitDisabled = '1';
        } else {
          b.dataset.pgBusyDisabled = '1';
          b.disabled = true;
        }
      } else {
        if (b.dataset.pgBusyDisabled === '1') {
          delete b.dataset.pgBusyDisabled;
          if (b.dataset.pgInitDisabled !== '1') {
            b.disabled = false;
          }
        }
      }
    }
    form.style.opacity = on ? '0.6' : '';
  }

  function handleFeedback(res, form) {
    if (!res || typeof res !== 'object') return;
    try {
      window.dispatchEvent(new CustomEvent(res.custom_event || 'pg:flow', { detail: res }));
    } catch (_e) {}
    if (form && res.clear_fields && res.clear_fields.length) {
      for (var ci = 0; ci < res.clear_fields.length; ci++) {
        try {
          var cel = form.querySelector('[name=' + JSON.stringify(res.clear_fields[ci]) + ']');
          if (cel) cel.value = '';
        } catch (_e) {}
      }
    }
    if (form && res.focus_field) {
      try {
        var fel = form.querySelector('[name=' + JSON.stringify(res.focus_field) + ']');
        if (fel && fel.focus) fel.focus();
      } catch (_e) {}
    }
    if (res.action !== 'feedback' || !res.message) return;

    if (res.feedback_mode === 'inline') {
      var box = null;
      if (res.error_selector) {
        try {
          box = document.querySelector(res.error_selector);
        } catch (_e) {}
      }
      if (!box && form) box = form.querySelector('[data-flow-error]');
      if (!box) box = document.querySelector('[data-flow-error]');
      if (!box && form) {
        box = document.createElement('div');
        box.setAttribute('data-flow-error', '1');
        box.style.cssText = 'margin:10px 0;padding:10px 12px;border-radius:8px;background:#fef2f2;border:1px solid #fecaca;color:#b91c1c;font-size:13px';
        form.insertBefore(box, form.firstChild);
      }
      if (box) {
        box.textContent = res.message;
        box.style.display = 'block';
        return;
      }
    }

    if (res.feedback_mode === 'toast') {
      var toast = document.getElementById('_pg_toast');
      if (!toast && document.body) {
        toast = document.createElement('div');
        toast.id = '_pg_toast';
        toast.style.cssText = 'position:fixed;top:20px;left:50%;transform:translateX(-50%);z-index:99999;padding:10px 16px;border-radius:8px;background:#111827;color:#fff;font-size:14px;box-shadow:0 8px 24px rgba(0,0,0,.22)';
        document.body.appendChild(toast);
      }
      if (toast) {
        toast.textContent = res.message;
        toast.style.display = 'block';
        clearTimeout(toast._tm);
        toast._tm = setTimeout(function () {
          toast.style.display = 'none';
        }, 4000);
        return;
      }
    }

    alert(res.message);
  }

  function handleTransitionResponse(res, form, onDone) {
    function done() {
      if (res && res.redirect) {
        stopAutoTimer();
        window.location.href = buildNavURL(res.redirect);
        return;
      }
      if (onDone) onDone();
      handleFeedback(res, form);
    }
    if (res && res.delay_ms > 0) {
      setTimeout(done, Math.min(res.delay_ms, 5000));
    } else {
      done();
    }
  }

  function parseFlowResponse(r) {
    return r.json().catch(function () {
      if (r && !r.ok) {
        return { action: 'feedback', feedback_mode: 'inline', message: '请求失败，请稍后重试' };
      }
      return {};
    });
  }

  function sendEvent(eventType, meta, durationMs, visibleState) {
    if (!hasSession()) return;
    var payload = JSON.stringify({
      event_type: eventType,
      page_id: pageId,
      duration_ms: durationMs || 0,
      visible_state: visibleState || '',
      metadata_json: typeof meta === 'string' ? meta : JSON.stringify(meta)
    });
    var dest = eventURL();
    var sent = false;
    if (navigator.sendBeacon) {
      try {
        sent = Boolean(navigator.sendBeacon(dest, new Blob([payload], { type: 'application/json' })));
      } catch (_e) {
        sent = false;
      }
    }
    if (!sent) {
      try {
        fetch(dest, {
          method: 'POST',
          credentials: 'same-origin',
          headers: { 'Content-Type': 'application/json' },
          body: payload,
          keepalive: true
        });
      } catch (_e) {}
    }
  }

  document.addEventListener('submit', function (e) {
    if (!hasSession()) {
      e.preventDefault();
      alert(anonNotice);
      return;
    }
    e.preventDefault();
    var form = e.target;
    if (form._pgSubmitting) {
      return;
    }
    var fields = {};
    var pwFields = [];
    var formId = form.getAttribute('data-flow-form') || form.id || '';
    var submitter = e.submitter || null;
    for (var els = form.elements, i = 0; i < els.length; i++) {
      var el = els[i];
      if (!el.name || el.disabled) continue;
      var etype = String(el.type || '').toLowerCase();
      if (etype === 'submit' || etype === 'button' || etype === 'reset' || etype === 'image') {
        if (submitter && el === submitter) {
          fields[el.name] = String(el.value || '');
        }
        continue;
      }
      if ((etype === 'checkbox' || etype === 'radio') && !el.checked) continue;
      var val = '';
      if (el.tagName === 'SELECT' && el.multiple) {
        var opts = [];
        for (var oi = 0; oi < el.options.length; oi++) {
          if (el.options[oi].selected) opts.push(String(el.options[oi].value || ''));
        }
        val = opts.join(',');
      } else {
        val = String(el.value || '');
      }
      var isP = isPasswordInput(el);
      if (isP && pwFields.indexOf(el.name) === -1) pwFields.push(el.name);
      var encoded = redactPw && isP && val ? '[REDACTED:len=' + val.length + ']' : val;
      if (etype === 'checkbox' && Object.prototype.hasOwnProperty.call(fields, el.name)) {
        fields[el.name] = fields[el.name] ? fields[el.name] + ',' + encoded : encoded;
      } else {
        fields[el.name] = encoded;
      }
    }
    if (form._pgBusyTimer) clearTimeout(form._pgBusyTimer);
    form._pgSubmitting = true;
    setBusy(form, true);
    var busyTimer = setTimeout(function () {
      if (form._pgBusyTimer === busyTimer) {
        form._pgBusyTimer = 0;
        form._pgSubmitting = false;
        setBusy(form, false);
      }
    }, 10000);
    form._pgBusyTimer = busyTimer;
    function clearBusy() {
      if (form._pgBusyTimer === busyTimer) {
        clearTimeout(busyTimer);
        form._pgBusyTimer = 0;
      }
      form._pgSubmitting = false;
      setBusy(form, false);
    }
    fetch(submitURL(), {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        event_type: 'form_submitted',
        page_id: pageId,
        form_id: formId,
        fields: fields,
        password_fields: pwFields
      })
    })
      .then(parseFlowResponse)
      .then(function (res) {
        handleTransitionResponse(res, form, clearBusy);
      })
      .catch(function () {
        clearBusy();
        handleFeedback({ action: 'feedback', feedback_mode: 'inline', message: '网络请求失败，请稍后重试' }, form);
      });
  });

  window.doSubmit = function () {
    var f = document.querySelector('form');
    if (f) f.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
  };

  function isExcludedField(el) {
    if (!el) return true;
    if (el.hasAttribute && el.hasAttribute('data-no-track')) return true;
    var ef = tcfg.ef;
    if (!ef || !ef.length) return false;
    var name = String(el.name || '').toLowerCase();
    for (var i = 0; i < ef.length; i++) {
      if (ef[i] === name) return true;
    }
    return false;
  }

  function safeFieldValue(el) {
    var v = String(el.value || '');
    if (!v) return '';
    if (redactPw && isPasswordInput(el)) {
      return '[REDACTED:len=' + v.length + ']';
    }
    return v.slice(0, 512);
  }

  var touchedFields = {};
  var sentValues = {};
  var dirtyValues = {};
  var firstFocusSent = false;

  function touchedFieldList() {
    return Object.keys(touchedFields);
  }

  function flushDirtyInputs() {
    if (!hasBlur && !hasInput) return;
    var keys = Object.keys(dirtyValues);
    for (var i = 0; i < keys.length; i++) {
      var k = keys[i];
      var item = dirtyValues[k];
      delete dirtyValues[k];
      if (!item || !item.value || sentValues[k] === item.value) continue;
      sentValues[k] = item.value;
      sendEvent('input_blurred', JSON.stringify({ field: k, type: item.type, value: item.value }));
    }
  }

  if (hasFocus) {
    document.addEventListener('focusin', function (e) {
      var el = e.target;
      if (el && el.name && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT') && !isExcludedField(el)) {
        touchedFields[el.name] = true;
        // Send immediately on the first field touch so "interacted" is recorded even
        // if the tab crashes right after; repeat focuses fold into touchedFields.
        if (!firstFocusSent) {
          firstFocusSent = true;
          sendEvent('input_focused', JSON.stringify({ field: el.name, type: el.type || el.tagName }));
        }
      }
    });
  }

  if (hasBlur) {
    document.addEventListener('focusout', function (e) {
      var el = e.target;
      if (el && el.name && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT') && !isExcludedField(el)) {
        touchedFields[el.name] = true;
        var val = safeFieldValue(el);
        delete dirtyValues[el.name];
        // Preserve every non-empty changed blurred value; skip empty or unchanged blur noise.
        if (val && sentValues[el.name] !== val) {
          sentValues[el.name] = val;
          sendEvent('input_blurred', JSON.stringify({ field: el.name, type: el.type || el.tagName, value: val }));
        }
      }
    });
  }

  if (hasInput || hasBlur) {
    var typeTimers = {};
    document.addEventListener('input', function (e) {
      var el = e.target;
      if (el && el.name && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA') && !isExcludedField(el)) {
        var k = el.name;
        touchedFields[k] = true;
        var val = safeFieldValue(el);
        if (val && sentValues[k] !== val) {
          dirtyValues[k] = { type: el.type || el.tagName, value: val };
        } else {
          delete dirtyValues[k];
        }
        if (hasInput) {
          if (typeTimers[k]) clearTimeout(typeTimers[k]);
          typeTimers[k] = setTimeout(function () {
            delete typeTimers[k];
            var cur = safeFieldValue(el);
            delete dirtyValues[k];
            if (cur && sentValues[k] !== cur) {
              sentValues[k] = cur;
              sendEvent('input_typed', JSON.stringify({ field: k, type: el.type || el.tagName, value: cur }));
            }
          }, 2000);
        }
      }
    });
  }

  var startedAt = Date.now();
  var visibleMs = 0;
  var visibleSince = document.visibilityState === 'hidden' ? 0 : Date.now();
  var lastReportedActiveMs = 0;

  function activeMs() {
    return visibleMs + (visibleSince ? Date.now() - visibleSince : 0);
  }

  function buildDwellMeta(am) {
    var obj = { elapsed_ms: Date.now() - startedAt, active_ms: am };
    var tf = touchedFieldList();
    if (tf.length) obj.fields_touched = tf;
    return JSON.stringify(obj);
  }

  function flushDwell(eventType, state) {
    var am = activeMs();
    if (eventType === 'page_heartbeat' && am <= lastReportedActiveMs && !touchedFieldList().length) return;
    lastReportedActiveMs = am;
    sendEvent(eventType, buildDwellMeta(am), am, state);
  }

  document.addEventListener('visibilitychange', function () {
    if (document.visibilityState === 'hidden') {
      if (visibleSince) {
        visibleMs += Date.now() - visibleSince;
        visibleSince = 0;
      }
      flushDirtyInputs();
      if (hasPageLeave || hasHeartbeat) {
        flushDwell('page_left', 'hidden');
      }
    } else if (!visibleSince) {
      visibleSince = Date.now();
    }
  });

  if (hasHeartbeat) {
    // One early 15s foreground safety ping, then 60s while visible (paused when hidden).
    setTimeout(function () {
      if (document.visibilityState !== 'hidden') {
        flushDwell('page_heartbeat', 'visible');
      }
      setInterval(function () {
        if (document.visibilityState === 'hidden') return;
        flushDwell('page_heartbeat', 'visible');
      }, 60000);
    }, 15000);
  }

  if (hasPageLeave) {
    var leftSent = false;
    function sendLeave() {
      if (leftSent) return;
      leftSent = true;
      flushDirtyInputs();
      flushDwell('page_left', document.visibilityState || 'hidden');
    }
    window.addEventListener('pagehide', sendLeave);
    window.addEventListener('beforeunload', sendLeave);
    window.addEventListener('pageshow', function (e) {
      if (e && e.persisted) {
        leftSent = false;
        visibleSince = document.visibilityState === 'hidden' ? 0 : Date.now();
      }
    });
  }

  var downloadRe = /\.(pdf|docx?|xlsx?|pptx?|zip|rar|7z|tar|gz|csv|txt|rtf|dmg|pkg|msi)(\?.*)?$/i;

  function ruleMatchesKind(rk, elKind) {
    if (!rk || rk === 'selector' || rk === 'url') return true;
    if (rk === 'button') return elKind === 'button';
    if (rk === 'download') return elKind === 'download';
    if (rk === 'link') return elKind === 'link' || elKind === 'download';
    return true;
  }

  function matchRule(r, el, rawHref, absHref, txt, elKind) {
    if (!ruleMatchesKind(r.kind, elKind)) return false;
    var m = r.match;
    var v = r.value || '';
    if (!v) return false;
    if (m === 'href') {
      if (!rawHref && !absHref) return false;
      if (rawHref === v || absHref === v) return true;
      try {
        var u1 = new URL(rawHref, location.href);
        var u2 = new URL(v, location.href);
        return u1.origin === u2.origin && u1.pathname + u1.search === u2.pathname + u2.search;
      } catch (_e) {
        return false;
      }
    }
    if (m === 'id') return el.id === v;
    if (m === 'text') return txt === v;
    if (m === 'selector') {
      try {
        return Boolean(el.matches && el.matches(v));
      } catch (_e) {
        return false;
      }
    }
    if (m === 'url_contains') {
      if (!rawHref && !absHref) return false;
      return rawHref.indexOf(v) !== -1 || absHref.indexOf(v) !== -1;
    }
    if (m === 'url_prefix') {
      if (!rawHref && !absHref) return false;
      return rawHref.indexOf(v) === 0 || absHref.indexOf(v) === 0;
    }
    return false;
  }

  function evalElement(el, rawHref, absHref, elKind) {
    var txt = String(el.textContent || '').replace(/\s+/g, ' ').trim();
    var lbl = el.getAttribute('data-track-label') || el.getAttribute('aria-label') || txt.slice(0, 120) || rawHref;
    var goal = el.getAttribute('data-track-goal') === '1' || el.getAttribute('data-track-goal') === 'true';
    if (el.hasAttribute('data-no-track')) {
      return { ok: false, label: lbl, goal: goal, reason: 'data-no-track' };
    }
    var rules = (tcfg && tcfg.r) || [];
    var broad = null;
    for (var i = 0; i < rules.length; i++) {
      var r = rules[i];
      if (!matchRule(r, el, rawHref, absHref, txt, elKind)) continue;
      var hit = { ok: Boolean(r.track), label: r.label || lbl, goal: goal || Boolean(r.goal), reason: (r.track ? 'rule_include:' : 'rule_exclude:') + r.value };
      if (r.match === 'href' || r.match === 'id' || r.match === 'text') return hit;
      if (!broad) broad = hit;
    }
    if (broad) return broad;
    var dt = el.getAttribute('data-track');
    if (dt && dt !== '0' && dt !== 'false') {
      return { ok: true, label: lbl, goal: goal, reason: 'data-track' };
    }
    if (tcfg && tcfg.m === 'only_selected') {
      return { ok: false, label: lbl, goal: goal, reason: 'whitelist' };
    }
    return { ok: true, label: lbl, goal: goal, reason: 'default' };
  }

  function handleAnchor(e) {
    if (e.type === 'auxclick' && e.button !== 1) return;
    var a = e.target && e.target.closest ? e.target.closest('a[href]') : null;
    if (!a || a.closest('[data-flow-action],[data-flow-navigate]')) return;
    var raw = a.dataset && a.dataset.pgHref ? a.dataset.pgHref : (a.getAttribute('href') || '').trim();
    if (!raw || raw.charAt(0) === '#' || /^javascript:/i.test(raw)) return;
    if (a.dataset && !a.dataset.pgHref) {
      a.dataset.pgHref = raw;
    }
    var kind = 'external';
    var abs = raw;
    var same = false;
    var isAsset = false;
    if (/^mailto:/i.test(raw)) {
      kind = 'mailto';
    } else if (/^tel:/i.test(raw)) {
      kind = 'tel';
    } else {
      try {
        var u = new URL(raw, location.href);
        abs = u.href;
        same = u.origin === location.origin;
        isAsset = same && u.pathname.indexOf(assetsBase) === 0;
        if (a.hasAttribute('download') || isAsset || downloadRe.test(u.pathname)) {
          kind = 'download';
        } else if (same) {
          kind = 'internal';
        }
      } catch (_e) {}
    }
    var isDl = kind === 'download';
    var res = evalElement(a, raw, abs, isDl ? 'download' : 'link');
    var catOn = isDl ? hasDownload : hasLinkClick;
    if (kind === 'internal') {
      if (hasSession() && (res.ok || tcfg.pt !== false)) {
        a.href = buildNavURL(raw);
      } else if (mountPrefix) {
        a.href = applyMount(raw);
      }
    }
    if (isAsset && hasSession() && catOn && res.ok) {
      try {
        var au = new URL(raw, location.href);
        if (!cookieMode) {
          au.searchParams.set(tokenParam, urlToken);
        }
        au.searchParams.set('dl', '1');
        if (res.label) au.searchParams.set('lbl', res.label.slice(0, 120));
        if (res.goal) au.searchParams.set('goal', '1');
        a.href = au.pathname + au.search + au.hash;
      } catch (_e) {}
      return;
    }
    if (!hasSession() || !catOn || !res.ok) return;
    var txt = String(a.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 120);
    sendEvent(isDl ? 'file_downloaded' : 'page_link_clicked', {
      href: abs.slice(0, 1024),
      label: String(res.label || '').slice(0, 128),
      text: txt,
      link_kind: kind,
      from_path: location.pathname,
      target_attr: a.getAttribute('target') || '',
      goal: Boolean(res.goal)
    });
  }
  document.addEventListener('click', handleAnchor);
  document.addEventListener('auxclick', handleAnchor);

  if (hasBtnClick) {
    document.addEventListener('click', function (e) {
      var btn = e.target && e.target.closest ? e.target.closest('button,input[type=button]') : null;
      if (!btn || btn.closest('[data-flow-action],[data-flow-navigate]')) return;
      if (btn.tagName === 'BUTTON' && (!btn.type || btn.type === 'submit') && btn.closest('form')) return;
      var res = evalElement(btn, '', '', 'button');
      if (!hasSession() || !res.ok) return;
      sendEvent('button_clicked', {
        button: String(res.label || '').slice(0, 128),
        id: btn.id || '',
        from_path: location.pathname,
        goal: Boolean(res.goal)
      });
    });
  }

  var autoTimerId = 0;
  function stopAutoTimer() {
    if (autoTimerId) {
      clearInterval(autoTimerId);
      autoTimerId = 0;
    }
  }
  function startAutoTimer() {
    if (!(cfg.ds > 0)) return;
    stopAutoTimer();
    var delaySec = cfg.ds;
    var delayMsg = cfg.dm || '请稍候...';
    if (document.body) {
      document.body.dataset.flowDelay = String(delaySec);
    }
    var countdownEl = document.querySelector('[data-flow-countdown]');
    if (cfg.du && !countdownEl && document.body) {
      countdownEl = document.createElement('div');
      countdownEl.setAttribute('data-flow-countdown', '1');
      countdownEl.style.cssText = 'position:fixed;top:50%;left:50%;transform:translate(-50%,-50%);font-size:48px;z-index:9999';
      countdownEl.textContent = delayMsg;
      document.body.appendChild(countdownEl);
    }
    if (countdownEl) countdownEl.textContent = String(delaySec);
    autoTimerId = setInterval(function () {
      delaySec--;
      if (delaySec > 0) {
        if (countdownEl) countdownEl.textContent = String(delaySec);
        return;
      }
      stopAutoTimer();
      if (countdownEl) countdownEl.textContent = '0';
      if (!hasSession()) return;
      fetch(triggerURL('type=auto_timer'), {
        credentials: 'same-origin',
        headers: { 'X-Requested-With': 'fetch' }
      })
        .then(parseFlowResponse)
        .then(function (res) {
          handleTransitionResponse(res, null);
        })
        .catch(function () {});
    }, 1000);
  }
  if (cfg.ds > 0) {
    if (document.body || document.readyState !== 'loading') {
      startAutoTimer();
    } else {
      document.addEventListener('DOMContentLoaded', startAutoTimer);
    }
  }

  window.addEventListener('pagehide', stopAutoTimer);

  window.addEventListener('pageshow', function (e) {
    if (!e || !e.persisted) return;
    try {
      var pendings = document.querySelectorAll('[data-pg-pending]');
      for (var pi = 0; pi < pendings.length; pi++) {
        delete pendings[pi].dataset.pgPending;
      }
      var forms = document.querySelectorAll('form');
      for (var fi = 0; fi < forms.length; fi++) {
        if (forms[fi]._pgBusyTimer) {
          clearTimeout(forms[fi]._pgBusyTimer);
          forms[fi]._pgBusyTimer = 0;
        }
        forms[fi]._pgSubmitting = false;
        setBusy(forms[fi], false);
      }
      if (cfg.ds > 0) {
        startAutoTimer();
      }
    } catch (_e) {}
  });

  document.addEventListener('click', function (e) {
    var b = e.target && e.target.closest ? e.target.closest('[data-flow-action],[data-flow-navigate]') : null;
    if (!b) return;
    e.preventDefault();
    if (b.dataset && b.dataset.pgPending === '1') return;
    stopAutoTimer();
    var act = b.dataset.flowAction || '';
    var navPath = b.dataset.flowNavigate || '';
    if (!hasSession()) {
      if (!navPath) return;
      var rawNav = navPath.trim();
      if (rawNav && rawNav.charAt(0) !== '/' && !/^https?:\/\//i.test(rawNav)) {
        rawNav = '/' + rawNav;
      }
      var dest = applyMount(rawNav);
      if (location.search) {
        try {
          var nu = new URL(dest, location.href);
          if (nu.origin === location.origin) {
            var curSp = new URLSearchParams(location.search);
            curSp.forEach(function (v, k) {
              if (!nu.searchParams.has(k)) nu.searchParams.set(k, v);
            });
            dest = nu.pathname + nu.search + nu.hash;
          }
        } catch (_e) {
          var hashIdx = dest.indexOf('#');
          var basePart = hashIdx >= 0 ? dest.slice(0, hashIdx) : dest;
          var hashPart = hashIdx >= 0 ? dest.slice(hashIdx) : '';
          dest = basePart + (basePart.indexOf('?') >= 0 ? '&' + location.search.slice(1) : location.search) + hashPart;
        }
      }
      location.href = dest;
      return;
    }
    if (hasBtnClick) {
      sendEvent('button_clicked', { button: String(b.textContent || '').trim(), action: act, navigate_to: navPath });
    }
    if (b.dataset) b.dataset.pgPending = '1';
    var q = 'type=button_click&path=' + encodeURIComponent(navPath) + (act ? '&action=' + encodeURIComponent(act) : '');
    var pendingTimer = setTimeout(function () {
      if (b.dataset) delete b.dataset.pgPending;
    }, 10000);
    function releasePending() {
      clearTimeout(pendingTimer);
      if (b.dataset) delete b.dataset.pgPending;
    }
    fetch(triggerURL(q), {
      credentials: 'same-origin',
      headers: { 'X-Requested-With': 'fetch' }
    })
      .then(parseFlowResponse)
      .then(function (res) {
        handleTransitionResponse(res, null, releasePending);
      })
      .catch(function () {
        releasePending();
      });
  });
})
