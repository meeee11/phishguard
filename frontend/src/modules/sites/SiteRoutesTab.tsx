import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { AlertTriangle, FileCode2, Globe, Info, Link2, Plus, RefreshCw, RotateCcw, Route, Save, Shield, Sparkles } from 'lucide-react';
import type { SiteConfig, SiteFallbackConfig, SiteHeaderKV, SiteRouteMount, SiteRoutePrefixes, SiteService } from '@/api/generated';
import { getSiteRoutes } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Combobox, DataSurface, DataTable, EmptyState, Field, Input, NumberInput, Segmented, Select, Switch, Textarea } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { useScenarioOptions, useSiteConfigMutation, useUnsavedSiteGuard } from './siteShared';
import { DashedNotice, DeleteIconBtn, SectionCard } from './siteUi';

const MAX_HEADERS = 32;
const MAX_MOUNTS = 32;
const MAX_FALLBACK_HTML_BYTES = 64 * 1024;
const FORBIDDEN_HEADERS = new Set([
  'connection', 'keep-alive', 'proxy-authenticate', 'proxy-authorization', 'te', 'trailer',
  'transfer-encoding', 'upgrade', 'content-length', 'content-encoding', 'host', 'set-cookie', 'location',
]);
const ROUTE_TYPE_KEY: Record<string, TranslationKey> = {
  scenario_page: 'sites.detail.routeType.scenarioPage', tracking: 'sites.detail.routeType.tracking',
  flow: 'sites.detail.routeType.flow', asset: 'sites.detail.routeType.asset',
  system: 'sites.detail.routeType.system', mount: 'sites.detail.routeType.mount', fallback: 'sites.detail.routeType.fallback',
};
const PREFIX_FIELDS = [
  { field: 'click', labelKey: 'sites.config.prefixClick', placeholder: 'r' },
  { field: 'open', labelKey: 'sites.config.prefixOpen', placeholder: 'o' },
  { field: 'qr', labelKey: 'sites.config.prefixQr', placeholder: 'qr' },
  { field: 'flow', labelKey: 'sites.config.prefixFlow', placeholder: 'flow' },
  { field: 'event', labelKey: 'sites.config.prefixEvent', placeholder: 'event' },
  { field: 'assets', labelKey: 'sites.config.prefixAssets', placeholder: 'assets' },
] as const;

type PrefixKey = (typeof PREFIX_FIELDS)[number]['field'];
type PrefixDraft = Record<PrefixKey, string> & { hide_healthz: boolean };
type FallbackMode = 'not_found' | 'redirect' | 'html';
interface MountRow extends SiteRouteMount { _key: number }
interface HeaderRow extends SiteHeaderKV { _key: number }
interface FallbackDraft { mode: FallbackMode; redirect_url: string; status_code: string; html: string; after_campaign_end: boolean }
type EntryLinkSessionMode = 'url' | 'cookie';
interface EntryLinkFormatRow { _key: number; name: string; template: string }
interface EntryLinkDraft { enabled: boolean; session_mode: EntryLinkSessionMode; url_param: string; formats: EntryLinkFormatRow[] }
interface RoutesDraft { prefixes: PrefixDraft; mounts: MountRow[]; headers: HeaderRow[]; fallback: FallbackDraft; entryLink: EntryLinkDraft }

const PREFIX_PRESETS: ReadonlyArray<{ id: string; labelKey: TranslationKey; values: Record<PrefixKey, string> }> = [
  { id: 'classic', labelKey: 'sites.config.presetClassic', values: { click: '', open: '', qr: '', flow: '', event: '', assets: '' } },
  { id: 'sso', labelKey: 'sites.config.presetSso', values: { click: 'sso/auth', open: 'sso/img', qr: 'sso/qr', flow: 'sso/step', event: 'sso/telemetry', assets: 'sso/static' } },
  { id: 'docs', labelKey: 'sites.config.presetDocs', values: { click: 'docs/s', open: 'docs/p', qr: 'docs/q', flow: 'docs/view', event: 'docs/stat', assets: 'docs/res' } },
];
const SECURITY_HEADERS: readonly SiteHeaderKV[] = [
  { name: 'X-Content-Type-Options', value: 'nosniff' }, { name: 'X-Frame-Options', value: 'DENY' },
  { name: 'Referrer-Policy', value: 'no-referrer' }, { name: 'Permissions-Policy', value: 'geolocation=(), microphone=(), camera=()' },
];
const NO_CACHE_HEADERS: readonly SiteHeaderKV[] = [
  { name: 'Cache-Control', value: 'no-store, no-cache, must-revalidate' }, { name: 'Pragma', value: 'no-cache' },
];
const REDIRECT_STATUS_OPTS = [
  { value: '302', label: '302 Found' }, { value: '301', label: '301 Moved' }, { value: '307', label: '307 Temp' }, { value: '308', label: '308 Perm' },
];

let rowSeq = 1;
const nextKey = () => (rowSeq += 1);

function extractDraft(cfg?: SiteConfig): RoutesDraft {
  const p = cfg?.route_prefixes;
  const f = cfg?.fallback;
  return {
    prefixes: {
      click: p?.click ?? '', open: p?.open ?? '', qr: p?.qr ?? '', flow: p?.flow ?? '',
      event: p?.event ?? '', assets: p?.assets ?? '', hide_healthz: Boolean(p?.hide_healthz),
    },
    mounts: (cfg?.mounts ?? []).map(m => ({ ...m, _key: nextKey() })),
    headers: (cfg?.response_headers ?? []).map(h => ({ ...h, _key: nextKey() })),
    fallback: {
      mode: f?.mode === 'redirect' || f?.mode === 'html' ? f.mode : 'not_found',
      redirect_url: f?.redirect_url ?? '', status_code: f?.status_code ? String(f.status_code) : '',
      html: f?.html ?? '', after_campaign_end: Boolean(f?.after_campaign_end),
    },
    entryLink: {
      enabled: Boolean(cfg?.entry_link?.enabled),
      session_mode: cfg?.entry_link?.session_mode === 'cookie' ? 'cookie' : 'url',
      url_param: cfg?.entry_link?.url_param || 't',
      formats: Object.entries(cfg?.entry_link?.formats ?? {}).map(([name, template]) => ({ _key: nextKey(), name, template })),
    },
  };
}

function buildConfigPatch(d: RoutesDraft): Pick<SiteConfig, 'route_prefixes' | 'mounts' | 'response_headers' | 'fallback' | 'entry_link'> {
  const route_prefixes: SiteRoutePrefixes = {};
  for (const { field } of PREFIX_FIELDS) {
    const val = d.prefixes[field].trim().replace(/^\/+|\/+$/g, '');
    if (val) route_prefixes[field] = val;
  }
  if (d.prefixes.hide_healthz) route_prefixes.hide_healthz = true;

  const mounts: SiteRouteMount[] = d.mounts
    .map(m => {
      const raw = m.path_prefix.trim();
      const base: SiteRouteMount = { path_prefix: raw ? (raw.startsWith('/') ? raw : `/${raw}`) : '', kind: m.kind || 'static_text' };
      if (base.kind === 'scenario') {
        if (m.scenario_id?.trim()) base.scenario_id = m.scenario_id.trim();
      } else if (base.kind === 'redirect') {
        if (m.redirect_url?.trim()) base.redirect_url = m.redirect_url.trim();
        if (m.status_code && m.status_code >= 300 && m.status_code <= 399) base.status_code = m.status_code;
      } else {
        if (m.content_type?.trim()) base.content_type = m.content_type.trim();
        if (m.body) base.body = m.body;
        if (m.status_code && m.status_code >= 200 && m.status_code <= 599) base.status_code = m.status_code;
      }
      return base;
    })
    .filter(m => m.path_prefix.length > 0);

  const response_headers = d.headers.map(h => ({ name: h.name.trim(), value: h.value.trim() })).filter(h => h.name || h.value);
  const fallback: SiteFallbackConfig = { mode: d.fallback.mode };
  const code = Number.parseInt(d.fallback.status_code, 10);
  if (d.fallback.mode === 'redirect') {
    if (d.fallback.redirect_url.trim()) fallback.redirect_url = d.fallback.redirect_url.trim();
    if (!Number.isNaN(code) && code >= 300 && code <= 399) fallback.status_code = code;
  } else if (d.fallback.mode === 'html') {
    if (d.fallback.html) fallback.html = d.fallback.html;
    if (!Number.isNaN(code) && code >= 200 && code <= 599) fallback.status_code = code;
  }
  if (d.fallback.after_campaign_end) fallback.after_campaign_end = true;

  let entry_link: SiteConfig['entry_link'];
  if (d.entryLink.enabled) {
    const formats: Record<string, string> = {};
    for (const row of d.entryLink.formats) {
      const name = row.name.trim();
      const template = row.template.trim();
      if (name && template) formats[name] = template;
    }
    entry_link = {
      enabled: true,
      session_mode: d.entryLink.session_mode,
      url_param: d.entryLink.url_param.trim() || 't',
      formats,
    };
  }
  // `undefined` is intentional: spreading it over the previous config clears a
  // formerly enabled entry_link, and JSON.stringify omits the key entirely.
  return { route_prefixes, mounts, response_headers, fallback, entry_link };
}

export function SiteRoutesTab({ site }: { site: SiteService }) {
  const siteId = site.id;
  const { t } = useT();
  const [draft, setDraft] = useState<RoutesDraft>(() => extractDraft(site.config));
  const initialSnapshot = useMemo(() => JSON.stringify(buildConfigPatch(extractDraft(site.config))), [site.config]);
  const currentPatch = useMemo(() => buildConfigPatch(draft), [draft]);
  const isDirty = useMemo(() => JSON.stringify(currentPatch) !== initialSnapshot, [currentPatch, initialSnapshot]);
  const isDirtyRef = useRef(isDirty);
  const syncedSiteIdRef = useRef(siteId);

  useEffect(() => {
    if (syncedSiteIdRef.current !== siteId) {
      syncedSiteIdRef.current = siteId;
      setDraft(extractDraft(site.config));
      return;
    }
    if (!isDirtyRef.current) setDraft(extractDraft(site.config));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [siteId, initialSnapshot]);
  useEffect(() => { isDirtyRef.current = isDirty; }, [isDirty]);

  const routesQuery = useQuery({ queryKey: queryKeys.sites.routes(siteId), queryFn: () => getSiteRoutes(siteId), enabled: Boolean(siteId) });
  const scenarioOptions = useScenarioOptions(true, true);

  const saveMutation = useSiteConfigMutation(
    site,
    'sites.config.savedToast',
    queryKeys.sites.routes(siteId),
    updated => setDraft(extractDraft(updated.config)),
  );
  useUnsavedSiteGuard(isDirty && !saveMutation.isPending);

  const { prefixes, mounts, headers, fallback } = draft;
  const forbiddenHeaderHit = useMemo(() => headers.find(h => FORBIDDEN_HEADERS.has(h.name.trim().toLowerCase()))?.name.trim() ?? '', [headers]);
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelector('[role="dialog"]')) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (isDirty && !forbiddenHeaderHit && !saveMutation.isPending) saveMutation.mutate(currentPatch);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [isDirty, forbiddenHeaderHit, saveMutation, currentPatch]);
  const setPrefixes = (fn: (p: PrefixDraft) => PrefixDraft) => setDraft(d => ({ ...d, prefixes: fn(d.prefixes) }));
  const setFallback = (fn: (f: FallbackDraft) => FallbackDraft) => setDraft(d => ({ ...d, fallback: fn(d.fallback) }));
  const setEntryLink = (fn: (el: EntryLinkDraft) => EntryLinkDraft) => setDraft(d => ({ ...d, entryLink: fn(d.entryLink) }));
  const addEntryFormat = (name = '', template = '') => setEntryLink(el => ({ ...el, formats: [...el.formats, { _key: nextKey(), name, template }] }));
  const updateEntryFormat = (key: number, patch: Partial<Omit<EntryLinkFormatRow, '_key'>>) =>
    setEntryLink(el => ({ ...el, formats: el.formats.map(f => (f._key === key ? { ...f, ...patch } : f)) }));
  const removeEntryFormat = (key: number) => setEntryLink(el => ({ ...el, formats: el.formats.filter(f => f._key !== key) }));
  const updateMount = (key: number, p: Partial<MountRow>) => setDraft(d => ({ ...d, mounts: d.mounts.map(m => (m._key === key ? { ...m, ...p } : m)) }));
  const removeMount = (key: number) => setDraft(d => ({ ...d, mounts: d.mounts.filter(m => m._key !== key) }));
  const updateHeader = (key: number, p: Partial<SiteHeaderKV>) => setDraft(d => ({ ...d, headers: d.headers.map(h => (h._key === key ? { ...h, ...p } : h)) }));
  const removeHeader = (key: number) => setDraft(d => ({ ...d, headers: d.headers.filter(h => h._key !== key) }));

  const fallbackHtmlBytes = useMemo(() => new TextEncoder().encode(fallback.html).length, [fallback.html]);
  const hasRobotsMount = mounts.some(m => m.path_prefix.trim().toLowerCase() === '/robots.txt');

  const addMount = (preset?: Partial<SiteRouteMount>) => {
    if (mounts.length >= MAX_MOUNTS) return;
    setDraft(d => ({ ...d, mounts: [...d.mounts, { _key: nextKey(), path_prefix: '', kind: 'static_text', content_type: 'text/plain; charset=utf-8', status_code: 200, body: '', ...preset }] }));
  };

  const mergeHeaders = (preset: readonly SiteHeaderKV[]) => {
    setDraft(d => {
      const seen = new Set(d.headers.map(h => h.name.trim().toLowerCase()));
      const extra: HeaderRow[] = [];
      for (const item of preset) {
        if (!seen.has(item.name.toLowerCase()) && d.headers.length + extra.length < MAX_HEADERS) extra.push({ ...item, _key: nextKey() });
      }
      return { ...d, headers: [...d.headers, ...extra] };
    });
  };

  const onFallbackModeChange = (mode: FallbackMode) =>
    setFallback(prev => {
      const code = Number.parseInt(prev.status_code, 10);
      const status_code =
        mode === 'redirect' ? (['301', '302', '307'].includes(prev.status_code) ? prev.status_code : '302')
          : mode === 'html' ? (!Number.isNaN(code) && code >= 200 && code <= 599 && (code < 300 || code > 399) ? prev.status_code : '200') : '';
      return { ...prev, mode, status_code };
    });

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border bg-surface px-4 py-3 shadow-xs">
        <div className="flex flex-wrap items-center gap-2">
          <Route className="h-4 w-4 text-brand" />
          <span className="text-sm font-semibold text-ink">{t('sites.detail.tab.routes')}</span>
          {isDirty && <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge>}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="ghost" onClick={() => setDraft(extractDraft(undefined))}>{t('sites.config.resetDefaults')}</Button>
          {isDirty && <Button size="sm" variant="secondary" onClick={() => setDraft(extractDraft(site.config))}><RotateCcw className="h-3.5 w-3.5" />{t('common.discard')}</Button>}
          <Button size="sm" variant="primary" disabled={!isDirty || Boolean(forbiddenHeaderHit)} loading={saveMutation.isPending} onClick={() => saveMutation.mutate(currentPatch)}>
            <Save className="h-3.5 w-3.5" />{t('sites.config.saveBtn')}
          </Button>
        </div>
      </div>

      <DataSurface
        toolbar={
          <>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <span className="text-xs font-semibold text-ink">{t('sites.config.liveRoutesTitle')}</span>
                <Badge size="sm" tone="neutral">{(routesQuery.data ?? []).length}</Badge>
              </div>
              <p className="text-[11px] text-ink-muted">{t('sites.config.liveRoutesDesc')}</p>
            </div>
            <Button size="iconSm" variant="secondary" title={t('common.refresh')} aria-label={t('common.refresh')} loading={routesQuery.isFetching} onClick={() => void routesQuery.refetch()}>
              {!routesQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
            </Button>
          </>
        }
      >
        <DataTable
          data={routesQuery.data ?? []} rowKey={r => `${r.method}-${r.path}`}
          loading={routesQuery.isLoading} fetching={routesQuery.isFetching} error={routesQuery.error} onRetry={() => void routesQuery.refetch()}
          emptyState={<EmptyState title={t('sites.detail.emptyRoutes')} className="py-10" />}
          columns={[
            { accessorKey: 'method', header: t('sites.detail.col.method'), cell: ({ row }) => <Badge size="sm" tone="brand">{row.original.method}</Badge> },
            { accessorKey: 'path', header: t('sites.detail.col.path'), cell: ({ row }) => <code className="font-mono text-xs text-ink">{row.original.path}</code> },
            { accessorKey: 'type', header: t('sites.detail.col.type'), cell: ({ row }) => <Badge size="sm" tone="neutral">{ROUTE_TYPE_KEY[row.original.type] ? t(ROUTE_TYPE_KEY[row.original.type]!) : row.original.type}</Badge> },
            { accessorKey: 'desc', header: t('sites.detail.col.desc'), cell: ({ row }) => <span className="text-xs text-ink-secondary">{row.original.desc}</span> },
          ]}
        />
      </DataSurface>

      <SectionCard
        icon={<Sparkles className="h-4 w-4 text-brand" />} title={t('sites.config.prefixesTitle')} description={t('sites.config.prefixesDesc')} contentClassName="space-y-4"
        actions={
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] text-ink-muted">{t('sites.config.presetLabel')}:</span>
            {PREFIX_PRESETS.map(p => <Button key={p.id} size="xs" variant="secondary" onClick={() => setPrefixes(prev => ({ ...prev, ...p.values }))}>{t(p.labelKey)}</Button>)}
          </div>
        }
      >
        <div className="grid gap-3 @lg/page:grid-cols-2 @3xl/page:grid-cols-3">
          {PREFIX_FIELDS.map(({ field, labelKey, placeholder }) => (
            <Field key={field} label={t(labelKey)}>
              <div className="flex items-center">
                <span className="inline-flex h-9 items-center rounded-l-lg border border-r-0 border-border-strong bg-surface-muted px-2.5 font-mono text-xs text-ink-muted">/</span>
                <Input value={prefixes[field]} onChange={e => setPrefixes(p => ({ ...p, [field]: e.target.value }))} placeholder={placeholder} className="rounded-l-none font-mono text-xs" />
              </div>
            </Field>
          ))}
        </div>
        <Switch checked={prefixes.hide_healthz} onCheckedChange={hide_healthz => setPrefixes(p => ({ ...p, hide_healthz }))} label={t('sites.config.hideHealthz')} className="text-xs text-ink-secondary" />
        <div className="flex items-start gap-2 rounded-lg border border-brand-border/60 bg-brand-soft/30 px-3 py-2 text-xs text-ink-secondary">
          <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-brand" /><span>{t('sites.config.clickUrlTip')}</span>
        </div>
      </SectionCard>

      <SectionCard
        icon={<Link2 className="h-4 w-4 text-brand" />} title={t('sites.config.entryLinkTitle')} description={t('sites.config.entryLinkDesc')}
        contentClassName="space-y-4"
      >
        <Switch
          checked={draft.entryLink.enabled}
          onCheckedChange={enabled => setEntryLink(el => ({ ...el, enabled }))}
          label={t('sites.config.entryLinkEnable')}
          className="text-xs text-ink-secondary"
        />
        {draft.entryLink.enabled && (
          <>
            <div className="flex flex-wrap items-end gap-4">
              <Field label={t('sites.config.entryLinkSessionMode')}>
                <Segmented<EntryLinkSessionMode>
                  size="sm"
                  value={draft.entryLink.session_mode}
                  onChange={session_mode => setEntryLink(el => ({ ...el, session_mode }))}
                  options={[
                    { value: 'url', label: t('sites.config.entryLinkModeUrl') },
                    { value: 'cookie', label: t('sites.config.entryLinkModeCookie') },
                  ]}
                />
              </Field>
              {draft.entryLink.session_mode === 'url' && (
                <Field label={t('sites.config.entryLinkUrlParam')}>
                  <Input
                    value={draft.entryLink.url_param}
                    onChange={e => setEntryLink(el => ({ ...el, url_param: e.target.value }))}
                    placeholder="t"
                    className="h-8 w-40 font-mono text-xs"
                  />
                </Field>
              )}
            </div>
            <div className="space-y-2">
              {draft.entryLink.formats.length === 0 && <DashedNotice className="py-3">{t('sites.config.entryLinkNoFormats')}</DashedNotice>}
              {draft.entryLink.formats.map(row => (
                <div key={row._key} className="grid grid-cols-[minmax(0,1fr)_minmax(0,3fr)_auto] items-center gap-2">
                  <Input value={row.name} onChange={e => updateEntryFormat(row._key, { name: e.target.value })} placeholder={t('sites.config.entryLinkNamePlaceholder')} className="h-8 font-mono text-xs" />
                  <Input value={row.template} onChange={e => updateEntryFormat(row._key, { template: e.target.value })} placeholder={t('sites.config.entryLinkTemplatePlaceholder')} className="h-8 font-mono text-xs" />
                  <DeleteIconBtn onClick={() => removeEntryFormat(row._key)} />
                </div>
              ))}
              <div className="flex flex-wrap items-center gap-1.5">
                <Button size="xs" variant="secondary" onClick={() => addEntryFormat()}><Plus className="h-3 w-3" />{t('sites.config.entryLinkAddFormat')}</Button>
                <Button size="xs" variant="soft" onClick={() => addEntryFormat('default', '{entry}?state={token}')}>{t('sites.config.entryLinkPresetState')}</Button>
                <Button size="xs" variant="soft" onClick={() => addEntryFormat('path', '/sso/{token}')}>{t('sites.config.entryLinkPresetPath')}</Button>
              </div>
            </div>
            <div className="flex items-start gap-2 rounded-lg border border-brand-border/60 bg-brand-soft/30 px-3 py-2 text-xs text-ink-secondary">
              <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-brand" /><span>{t('sites.config.entryLinkHint')}</span>
            </div>
          </>
        )}
      </SectionCard>

      <SectionCard
        icon={<Globe className="h-4 w-4 text-brand" />} title={t('sites.config.mountsTitle')}
        badge={<Badge size="sm" tone="neutral">{mounts.length} / {MAX_MOUNTS}</Badge>} description={t('sites.config.mountsDesc')}
        actions={
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            {!hasRobotsMount && <Button size="xs" variant="soft" disabled={mounts.length >= MAX_MOUNTS} onClick={() => addMount({ path_prefix: '/robots.txt', body: 'User-agent: *\nDisallow: /\n' })}>{t('sites.config.mountAddRobots')}</Button>}
            <Button size="xs" variant="secondary" disabled={mounts.length >= MAX_MOUNTS} onClick={() => addMount()}><Plus className="h-3 w-3" />{t('sites.config.mountAdd')}</Button>
          </div>
        }
      >
        {mounts.length === 0 ? <DashedNotice>{t('sites.config.mountEmpty')}</DashedNotice> : (
          <div className="space-y-3">
            {mounts.map(m => (
              <div key={m._key} className="space-y-3 rounded-lg border border-border bg-surface-muted/25 p-3.5">
                <div className="grid items-end gap-3 sm:grid-cols-12">
                  <Field label={t('sites.config.mountPath')} className="sm:col-span-5">
                    <Input value={m.path_prefix} onChange={e => updateMount(m._key, { path_prefix: e.target.value })} placeholder="/robots.txt" className="h-8 font-mono text-xs" />
                  </Field>
                  <Field label={t('sites.config.mountKind')} className="sm:col-span-6">
                    <Select size="sm" value={m.kind || 'static_text'} onValueChange={kind => updateMount(m._key, { kind, status_code: kind === 'redirect' ? 302 : kind === 'static_text' ? 200 : undefined })} options={[{ value: 'scenario', label: t('sites.config.mountKindScenario') }, { value: 'static_text', label: t('sites.config.mountKindStatic') }, { value: 'redirect', label: t('sites.config.mountKindRedirect') }]} />
                  </Field>
                  <div className="flex justify-end sm:col-span-1"><DeleteIconBtn onClick={() => removeMount(m._key)} /></div>
                </div>
                {m.kind === 'scenario' && (
                  <Field label={t('sites.config.mountScenario')}>
                    <Combobox size="sm" value={m.scenario_id ?? ''} onValueChange={scenario_id => updateMount(m._key, { scenario_id })} allowEmpty emptyLabel={t('sites.modal.noScenario')} searchPlaceholder={t('sites.modal.searchScenario')} options={scenarioOptions} />
                  </Field>
                )}
                {m.kind === 'redirect' && (
                  <div className="grid gap-3 sm:grid-cols-12">
                    <Field label={t('sites.config.mountRedirectUrl')} className="sm:col-span-9"><Input value={m.redirect_url ?? ''} onChange={e => updateMount(m._key, { redirect_url: e.target.value })} placeholder="https://www.example.com" className="h-8 font-mono text-xs" /></Field>
                    <Field label={t('sites.config.mountStatusCode')} className="sm:col-span-3"><Select size="sm" value={String(m.status_code || 302)} onValueChange={v => updateMount(m._key, { status_code: Number.parseInt(v, 10) || 302 })} options={REDIRECT_STATUS_OPTS} /></Field>
                  </div>
                )}
                {m.kind === 'static_text' && (
                  <div className="space-y-3">
                    <div className="grid gap-3 sm:grid-cols-12">
                      <Field label={t('sites.config.mountContentType')} className="sm:col-span-9"><Input value={m.content_type ?? ''} onChange={e => updateMount(m._key, { content_type: e.target.value })} placeholder="text/plain; charset=utf-8" className="h-8 font-mono text-xs" /></Field>
                      <Field label={t('sites.config.mountStatusCode')} className="sm:col-span-3"><NumberInput min={200} max={599} fallback={200} value={m.status_code ?? 200} onValueChange={status_code => updateMount(m._key, { status_code })} className="h-8 font-mono text-xs" /></Field>
                    </div>
                    <Field label={t('sites.config.mountBody')}><Textarea rows={3} value={m.body ?? ''} onChange={e => updateMount(m._key, { body: e.target.value })} placeholder={'User-agent: *\nDisallow: /\n'} className="font-mono text-xs" /></Field>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </SectionCard>

      <SectionCard
        icon={<Shield className="h-4 w-4 text-brand" />} title={t('sites.config.headersTitle')}
        badge={<Badge size="sm" tone="neutral">{headers.length} / {MAX_HEADERS}</Badge>} description={t('sites.config.headersDesc', { max: MAX_HEADERS })} contentClassName="space-y-3"
        actions={
          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
            <Button size="xs" variant="soft" disabled={headers.length >= MAX_HEADERS} onClick={() => mergeHeaders(SECURITY_HEADERS)}>{t('sites.config.headersPresetSecurity')}</Button>
            <Button size="xs" variant="soft" disabled={headers.length >= MAX_HEADERS} onClick={() => mergeHeaders(NO_CACHE_HEADERS)}>{t('sites.config.headersPresetNoCache')}</Button>
            <Button size="xs" variant="secondary" disabled={headers.length >= MAX_HEADERS} onClick={() => setDraft(d => (d.headers.length >= MAX_HEADERS ? d : { ...d, headers: [...d.headers, { _key: nextKey(), name: '', value: '' }] }))}>
              <Plus className="h-3 w-3" />{t('sites.config.headersAdd')}
            </Button>
          </div>
        }
      >
        {headers.length === 0 ? <DashedNotice className="py-4">{t('sites.config.headersEmpty')}</DashedNotice> : (
          <div className="space-y-2">
            {headers.map(row => (
              <div key={row._key} className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto] items-center gap-2">
                <Input value={row.name} hasError={FORBIDDEN_HEADERS.has(row.name.trim().toLowerCase())} aria-label={t('sites.config.headersNamePlaceholder')} placeholder={t('sites.config.headersNamePlaceholder')} onChange={e => updateHeader(row._key, { name: e.target.value })} className="h-8 font-mono text-xs" />
                <Input value={row.value} aria-label={t('sites.config.headersValuePlaceholder')} placeholder={t('sites.config.headersValuePlaceholder')} onChange={e => updateHeader(row._key, { value: e.target.value })} className="h-8 font-mono text-xs" />
                <DeleteIconBtn onClick={() => removeHeader(row._key)} />
              </div>
            ))}
          </div>
        )}
        {forbiddenHeaderHit && <Alert tone="danger"><span className="inline-flex items-center gap-1.5"><AlertTriangle className="h-3.5 w-3.5 shrink-0" />{t('sites.config.headersForbiddenWarn', { name: forbiddenHeaderHit })}</span></Alert>}
      </SectionCard>

      <SectionCard icon={<FileCode2 className="h-4 w-4 text-brand" />} title={t('sites.config.fallbackTitle')} description={t('sites.config.fallbackDesc')} contentClassName="space-y-4">
        <Field label={t('sites.config.fallbackMode')}>
          <Segmented<FallbackMode> size="sm" value={fallback.mode} onChange={onFallbackModeChange} options={[{ value: 'not_found', label: t('sites.config.fallbackNotFound') }, { value: 'redirect', label: t('sites.config.fallbackRedirect') }, { value: 'html', label: t('sites.config.fallbackHtml') }]} />
        </Field>
        {fallback.mode === 'redirect' && (
          <div className="grid gap-3 sm:grid-cols-12">
            <Field label={t('sites.config.fallbackRedirectUrl')} className="sm:col-span-9"><Input value={fallback.redirect_url} onChange={e => setFallback(f => ({ ...f, redirect_url: e.target.value }))} placeholder="https://www.company.com" className="font-mono text-xs" /></Field>
            <Field label={t('sites.config.fallbackStatusCode')} className="sm:col-span-3"><Select value={fallback.status_code || '302'} onValueChange={status_code => setFallback(f => ({ ...f, status_code }))} options={REDIRECT_STATUS_OPTS.slice(0, 3)} /></Field>
          </div>
        )}
        {fallback.mode === 'html' && (
          <div className="space-y-3">
            <Field label={t('sites.config.fallbackStatusCode')} className="max-w-[180px]"><Input type="number" min={200} max={599} value={fallback.status_code} onChange={e => setFallback(f => ({ ...f, status_code: e.target.value }))} onBlur={() => { if (!fallback.status_code.trim()) setFallback(f => ({ ...f, status_code: '200' })); }} className="font-mono text-xs" /></Field>
            <Field label={t('sites.config.fallbackHtmlLabel')} hint={`${fallbackHtmlBytes} / ${MAX_FALLBACK_HTML_BYTES} B`}>
              <Textarea rows={5} value={fallback.html} onChange={e => setFallback(f => ({ ...f, html: e.target.value }))} placeholder={t('sites.config.fallbackHtmlPlaceholder')} className="font-mono text-xs" />
            </Field>
          </div>
        )}
        <Switch checked={fallback.after_campaign_end} onCheckedChange={after_campaign_end => setFallback(f => ({ ...f, after_campaign_end }))} label={t('sites.config.fallbackAfterEnd')} className="text-xs text-ink-secondary" />
      </SectionCard>
    </div>
  );
}
