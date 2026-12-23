/// <reference types="node" />
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import vm from 'node:vm';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const RUNTIME_JS_PATH = resolve(process.cwd(), '../backend/internal/service/flow/runtime.js');
const RUNTIME_SRC = readFileSync(RUNTIME_JS_PATH, 'utf8').trim();

interface RuntimeConfig {
  pid: string;
  fb?: string;
  eb?: string;
  ab?: string;
  mp?: string;
  tp?: string;
  ck?: boolean;
  st?: boolean;
  rpw?: boolean;
  an?: string;
  bm?: number;
  tc?: { m?: string; r?: Array<Record<string, unknown>>; ef?: string[]; pt?: boolean };
  ds?: number;
  dm?: string;
  du?: boolean;
}

interface BeaconCall {
  url: string;
  body: {
    event_type: string;
    page_id: string;
    duration_ms: number;
    visible_state: string;
    metadata_json: string;
  };
}

describe('flow/runtime.js behavioral execution', () => {
  const cleanups: Array<() => void> = [];
  let beacons: BeaconCall[] = [];
  let fetchMock: ReturnType<typeof vi.fn>;
  let alertMock: ReturnType<typeof vi.fn>;

  function bootRuntime(cfg: RuntimeConfig) {
    const init = vm.runInThisContext(`(${RUNTIME_SRC})`, { filename: 'runtime.js' }) as (
      config: RuntimeConfig,
    ) => void;
    init(cfg);
  }

  async function readBeaconBlob(blob: BodyInit | null | undefined): Promise<BeaconCall['body']> {
    if (blob instanceof Blob) {
      const text = await new Promise<string>((resolveText, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolveText(typeof reader.result === 'string' ? reader.result : '');
        reader.onerror = () => reject(new Error('FileReader failed'));
        reader.readAsText(blob);
      });
      return JSON.parse(text) as BeaconCall['body'];
    }
    return JSON.parse(typeof blob === 'string' ? blob : '{}') as BeaconCall['body'];
  }

  beforeEach(() => {
    cleanups.length = 0;
    beacons = [];
    document.body.innerHTML = '';
    window.history.replaceState({}, '', '/login');

    const origDocAdd = document.addEventListener.bind(document);
    const origWinAdd = window.addEventListener.bind(window);
    vi.spyOn(document, 'addEventListener').mockImplementation((type, listener, opts) => {
      origDocAdd(type, listener, opts);
      cleanups.push(() => document.removeEventListener(type, listener, opts));
    });
    vi.spyOn(window, 'addEventListener').mockImplementation((type, listener, opts) => {
      origWinAdd(type, listener, opts);
      cleanups.push(() => window.removeEventListener(type, listener, opts));
    });

    fetchMock = vi.fn().mockResolvedValue({
      json: () => Promise.resolve({ action: 'feedback', feedback_mode: 'inline', message: 'Verification required' }),
    });
    vi.stubGlobal('fetch', fetchMock);

    alertMock = vi.fn();
    vi.stubGlobal('alert', alertMock);

    Object.defineProperty(navigator, 'sendBeacon', {
      configurable: true,
      writable: true,
      value: vi.fn((url: string, data?: BodyInit | null) => {
        void readBeaconBlob(data).then(body => {
          beacons.push({ url, body });
        });
        return true;
      }),
    });
  });

  afterEach(() => {
    while (cleanups.length > 0) {
      cleanups.pop()?.();
    }
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.useRealTimers();
    document.body.innerHTML = '';
    window.history.replaceState({}, '', '/');
  });

  it('uses cookie-backed endpoints with same-origin credentials and keeps links clean in Cookie mode', async () => {
    document.body.innerHTML = `
      <form id="login-form">
        <input name="username" value="alice" />
        <input name="password" type="password" value="Secret123!" />
        <button type="submit">Sign In</button>
      </form>
      <a id="next-link" href="/step2">Next</a>
      <a id="asset-link" href="/assets/report.pdf" download data-track-label="Q4 Report" data-track-goal="1">Download</a>
      <button id="act-btn" data-flow-action="confirm" data-flow-navigate="/done">Continue</button>
    `;

    bootRuntime({
      pid: 'page-login',
      fb: '/flow/',
      eb: '/event/',
      ab: '/assets/',
      tp: 'state',
      ck: true,
      st: true,
      rpw: true,
      an: 'Please open from email',
      bm: 0xff,
    });

    // 1. Form submit posts to /flow/submit (no token in URL), sends same-origin credentials, and redacts password.
    const form = document.getElementById('login-form') as HTMLFormElement;
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));

    const [submitUrl, submitInit] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(submitUrl).toBe('/flow/submit');
    expect(submitInit.credentials).toBe('same-origin');
    const submitted = JSON.parse(typeof submitInit.body === 'string' ? submitInit.body : '{}') as {
      page_id: string;
      form_id: string;
      fields: Record<string, string>;
      password_fields: string[];
    };
    expect(submitted.page_id).toBe('page-login');
    expect(submitted.form_id).toBe('login-form');
    expect(submitted.fields).toEqual({ username: 'alice', password: '[REDACTED:len=10]' });
    expect(submitted.password_fields).toEqual(['password']);

    // Inline feedback rendered into the form
    await vi.waitFor(() => {
      expect(form.querySelector('[data-flow-error]')?.textContent).toBe('Verification required');
    });

    // 2. Internal link stays clean in Cookie mode (no ?state= appended).
    const nextLink = document.getElementById('next-link') as HTMLAnchorElement;
    nextLink.addEventListener('click', e => e.preventDefault());
    nextLink.click();
    expect(nextLink.getAttribute('href')).toBe('/step2');

    // 3. Asset download link in Cookie mode rewrites href with dl=1/lbl/goal (NO token) and skips duplicate beacon.
    const assetLink = document.getElementById('asset-link') as HTMLAnchorElement;
    assetLink.addEventListener('click', e => e.preventDefault());
    assetLink.click();
    const cookieAssetURL = new URL(assetLink.href);
    expect(cookieAssetURL.pathname).toBe('/assets/report.pdf');
    expect(cookieAssetURL.searchParams.get('dl')).toBe('1');
    expect(cookieAssetURL.searchParams.get('lbl')).toBe('Q4 Report');
    expect(cookieAssetURL.searchParams.get('goal')).toBe('1');
    expect(cookieAssetURL.searchParams.get('state')).toBeNull();
    expect(cookieAssetURL.searchParams.get('t')).toBeNull();

    // 4. [data-flow-action] calls /flow/trigger without token in path, sets X-Requested-With, and beacons button_clicked to /event.
    const actBtn = document.getElementById('act-btn') as HTMLButtonElement;
    actBtn.click();
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
    const [triggerUrl, triggerInit] = fetchMock.mock.calls[1] as [string, RequestInit];
    expect(triggerUrl).toBe('/flow/trigger?type=button_click&path=%2Fdone&action=confirm');
    expect(triggerInit.credentials).toBe('same-origin');
    expect((triggerInit.headers as Record<string, string>)['X-Requested-With']).toBe('fetch');

    await vi.waitFor(() => expect(beacons.length).toBeGreaterThanOrEqual(2));
    const dlBeacon = beacons.find(b => b.body.event_type === 'file_downloaded');
    expect(dlBeacon).toBeUndefined();
    const actBeacon = beacons.find(b => b.body.event_type === 'button_clicked');
    expect(actBeacon?.url).toBe('/event');
  });

  it('reads custom url_param from location.search and propagates it across links, assets, and flow routes in URL mode', async () => {
    window.history.replaceState({}, '', '/login?state=pageTokABC123');
    document.body.innerHTML = `
      <form id="f1"><input name="user" value="bob" /></form>
      <a id="int-link" href="/step2">Next</a>
      <a id="asset-link" href="/assets/guide.pdf" data-track-label="Guide" data-track-goal="1">Guide</a>
    `;

    bootRuntime({
      pid: 'page-url',
      fb: '/flow/',
      eb: '/event/',
      ab: '/assets/',
      tp: 'state',
      ck: false,
      st: true,
      an: 'Please open from email',
      bm: 0xff,
    });

    // 1. Internal link is rewritten with configured ?state=, and repeat click does NOT leak ?state= into telemetry href.
    const intLink = document.getElementById('int-link') as HTMLAnchorElement;
    intLink.addEventListener('click', e => e.preventDefault());
    intLink.click();
    expect(intLink.getAttribute('href')).toBe('/step2?state=pageTokABC123');
    intLink.click();

    // 2. Asset link in URL mode rewrites href with state, dl=1, lbl, goal=1 and skips duplicate beacon.
    const assetLink = document.getElementById('asset-link') as HTMLAnchorElement;
    assetLink.addEventListener('click', e => e.preventDefault());
    assetLink.click();
    const rewritten = new URL(assetLink.href);
    expect(rewritten.pathname).toBe('/assets/guide.pdf');
    expect(rewritten.searchParams.get('state')).toBe('pageTokABC123');
    expect(rewritten.searchParams.get('dl')).toBe('1');
    expect(rewritten.searchParams.get('lbl')).toBe('Guide');
    expect(rewritten.searchParams.get('goal')).toBe('1');

    // 3. Form submit uses /flow/<token>/submit.
    const form = document.getElementById('f1') as HTMLFormElement;
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    expect(fetchMock.mock.calls[0]?.[0]).toBe('/flow/pageTokABC123/submit');

    // Both clicks on intLink should beacon clean /step2 (zero ?state= token leak), and zero file_downloaded beacon.
    await vi.waitFor(() => expect(beacons.length).toBe(2));
    for (const b of beacons) {
      expect(b.url).toBe('/event/pageTokABC123');
      expect(b.body.event_type).toBe('page_link_clicked');
      const meta = JSON.parse(b.body.metadata_json) as { href: string };
      expect(meta.href).not.toContain('pageTokABC123');
    }
  });

  it('blocks anonymous submits with anonNotice and redacts password blur events when enabled', async () => {
    window.history.replaceState({}, '', '/login?state=step2&t=1');
    document.body.innerHTML = `
      <form id="anon-form">
        <input id="pw" name="password" type="password" value="TopSecret99" />
      </form>
    `;

    // Anonymous URL-mode page with non-token business query params (?state=step2&t=1)
    // must still stay anonymous (sessionActive=false) and never POST to /flow/step2/submit.
    bootRuntime({
      pid: 'page-anon',
      tp: 'state',
      ck: false,
      st: false,
      rpw: true,
      an: 'Open from email link first',
      bm: 0xff,
    });

    const form = document.getElementById('anon-form') as HTMLFormElement;
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    expect(alertMock).toHaveBeenCalledWith('Open from email link first');
    expect(fetchMock).not.toHaveBeenCalled();
    expect(beacons).toHaveLength(0);

    // Now test blur redaction with an active session
    while (cleanups.length > 0) cleanups.pop()?.();
    bootRuntime({
      pid: 'page-blur',
      ck: true,
      st: true,
      rpw: true,
      bm: 0xff,
    });
    const pw = document.getElementById('pw') as HTMLInputElement;
    pw.dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
    await vi.waitFor(() => expect(beacons.length).toBe(1));
    expect(beacons[0]?.url).toBe('/event');
    expect(beacons[0]?.body.event_type).toBe('input_blurred');
    expect(JSON.parse(beacons[0]!.body.metadata_json)).toMatchObject({
      field: 'password',
      value: '[REDACTED:len=11]',
    });
  });

  it('flushes unsent dirty input values and active dwell metrics via sendBeacon on pagehide without blurring', async () => {
    document.body.innerHTML = `
      <form id="f-leave">
        <input id="email" name="email" value="" />
        <input id="pass" name="password" type="password" value="" />
      </form>
    `;

    bootRuntime({
      pid: 'page-leave-test',
      ck: true,
      st: true,
      rpw: false,
      bm: 0xff,
    });

    const email = document.getElementById('email') as HTMLInputElement;
    const pass = document.getElementById('pass') as HTMLInputElement;
    email.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    email.value = 'alice@corp.local';
    email.dispatchEvent(new Event('input', { bubbles: true }));
    pass.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    pass.value = 'ClearPass#42';
    pass.dispatchEvent(new Event('input', { bubbles: true }));

    // User closes the tab directly without clicking outside (no focusout fired).
    window.dispatchEvent(new Event('pagehide'));

    await vi.waitFor(() => expect(beacons.some(b => b.body.event_type === 'page_left')).toBe(true));

    // Only the very first input_focused should be emitted (subsequent focuses folded locally).
    const focusEvents = beacons.filter(b => b.body.event_type === 'input_focused');
    expect(focusEvents).toHaveLength(1);

    // Both dirty fields must be flushed as input_blurred with their values preserved!
    const blurValues = beacons
      .filter(b => b.body.event_type === 'input_blurred')
      .map(b => JSON.parse(b.body.metadata_json) as { field: string; value: string });
    expect(blurValues).toEqual(expect.arrayContaining([
      expect.objectContaining({ field: 'email', value: 'alice@corp.local' }),
      expect.objectContaining({ field: 'password', value: 'ClearPass#42' }),
    ]));

    // page_left must carry folded active_ms and deduplicated fields_touched array.
    const leftEvent = beacons.find(b => b.body.event_type === 'page_left');
    const leftMeta = JSON.parse(leftEvent!.body.metadata_json) as { active_ms: number; fields_touched: string[] };
    expect(typeof leftMeta.active_ms).toBe('number');
    expect(leftMeta.fields_touched).toEqual(['email', 'password']);
  });
});
