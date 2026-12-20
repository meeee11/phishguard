import { Fragment, useEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery } from '@tanstack/react-query';
import { CheckCircle2, Clock, Globe2, Play, Plus, RotateCcw, Save, ShieldAlert, ShieldCheck, X } from 'lucide-react';
import type { SiteAccessPolicy, SiteConfig, SiteService, SiteSimulateResponse } from '@/api/generated';
import { simulateSiteRequest } from '@/api/infra';
import { getGeoipStatus } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, DateTimePicker, Field, Input, Segmented, Select, Switch } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { toDatetimeLocalValue, toRFC3339 } from '@/lib/format';
import { httpStatusTone, toastErr, useSiteConfigMutation, useUnsavedSiteGuard } from './siteShared';
import { DashedNotice, SectionCard } from './siteUi';

type DeniedAction = 'fallback' | 'not_found' | 'redirect';
type ListKey = 'allow_cidrs' | 'deny_cidrs' | 'allow_regions' | 'deny_regions';

const parseWallClockMs = (val: string) => {
  const s = val.trim();
  const ms = s ? Date.parse(toRFC3339(s)) : 0;
  return Number.isNaN(ms) || ms <= 0 ? 0 : ms;
};

function extractPolicyDraft(cfg?: SiteConfig): {
  allow_cidrs: string[]; deny_cidrs: string[]; allow_regions: string[]; deny_regions: string[];
  active_from_str: string; active_until_str: string; on_denied: DeniedAction; denied_redirect_url: string;
} {
  const a = cfg?.access_policy;
  return {
    allow_cidrs: [...(a?.allow_cidrs ?? [])],
    deny_cidrs: [...(a?.deny_cidrs ?? [])],
    allow_regions: [...(a?.allow_regions ?? [])],
    deny_regions: [...(a?.deny_regions ?? [])],
    active_from_str: a?.active_from ? toDatetimeLocalValue(a.active_from) : '',
    active_until_str: a?.active_until ? toDatetimeLocalValue(a.active_until) : '',
    on_denied: a?.on_denied === 'not_found' || a?.on_denied === 'redirect' ? a.on_denied : 'fallback',
    denied_redirect_url: a?.denied_redirect_url ?? '',
  };
}

function buildAccessPolicy(d: ReturnType<typeof extractPolicyDraft>): SiteAccessPolicy {
  const out: SiteAccessPolicy = {};
  if (d.allow_cidrs.length) out.allow_cidrs = d.allow_cidrs;
  if (d.deny_cidrs.length) out.deny_cidrs = d.deny_cidrs;
  if (d.allow_regions.length) out.allow_regions = d.allow_regions;
  if (d.deny_regions.length) out.deny_regions = d.deny_regions;
  const fromMs = parseWallClockMs(d.active_from_str);
  const untilMs = parseWallClockMs(d.active_until_str);
  if (fromMs > 0) out.active_from = fromMs;
  if (untilMs > 0) out.active_until = untilMs;
  if (d.on_denied !== 'fallback') out.on_denied = d.on_denied;
  if (d.on_denied === 'redirect' && d.denied_redirect_url.trim()) out.denied_redirect_url = d.denied_redirect_url.trim();
  return out;
}

function TagListEditor({ label, hint, placeholder, addLabel, values, mono = false, tone = 'neutral', onChange }: {
  label: string; hint: string; placeholder: string; addLabel: string; values: string[];
  mono?: boolean; tone?: 'brand' | 'danger' | 'neutral'; onChange: (next: string[]) => void;
}) {
  const [draft, setDraft] = useState('');
  const commit = (raw: string) => {
    const incoming = raw.split(/[\n,;，；]+/).map(s => s.trim()).filter(Boolean);
    if (!incoming.length) return;
    onChange(Array.from(new Set([...values, ...incoming])));
    setDraft('');
  };
  return (
    <Field label={label} hint={hint}>
      <div className="space-y-2">
        <div className="flex items-center gap-2">
          <Input
            value={draft} placeholder={placeholder} onChange={e => setDraft(e.target.value)}
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); commit(draft); } }}
            onPaste={e => { const p = e.clipboardData.getData('text'); if (/[\n,;，；]/.test(p)) { e.preventDefault(); commit(`${draft}\n${p}`); } }}
            className={mono ? 'h-8 font-mono text-xs' : 'h-8 text-xs'}
          />
          <Button type="button" size="sm" variant="secondary" disabled={!draft.trim()} onClick={() => commit(draft)}><Plus className="h-3.5 w-3.5" />{addLabel}</Button>
        </div>
        {values.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {values.map(item => (
              <Badge key={item} size="sm" tone={tone} className="gap-1 pr-1">
                <span className={mono ? 'font-mono' : undefined}>{item}</span>
                <button type="button" aria-label={`Remove ${item}`} onClick={() => onChange(values.filter(v => v !== item))} className="hit-target rounded p-0.5 transition-colors hover:bg-surface-hover">
                  <X className="h-2.5 w-2.5" />
                </button>
              </Badge>
            ))}
          </div>
        )}
      </div>
    </Field>
  );
}

const CIDR_EDITORS: ReadonlyArray<{ key: ListKey; label: TranslationKey; hint: TranslationKey; tone: 'brand' | 'danger' }> = [
  { key: 'allow_cidrs', label: 'sites.policy.allowCidrs', hint: 'sites.policy.allowCidrsHint', tone: 'brand' },
  { key: 'deny_cidrs', label: 'sites.policy.denyCidrs', hint: 'sites.policy.denyCidrsHint', tone: 'danger' },
];
const REGION_EDITORS: ReadonlyArray<{ key: ListKey; label: TranslationKey; hint: TranslationKey; tone: 'brand' | 'danger' }> = [
  { key: 'allow_regions', label: 'sites.policy.allowRegions', hint: 'sites.policy.allowRegionsHint', tone: 'brand' },
  { key: 'deny_regions', label: 'sites.policy.denyRegions', hint: 'sites.policy.denyRegionsHint', tone: 'danger' },
];

export function SitePolicyTab({ site }: { site: SiteService }) {
  const siteId = site.id;
  const { t } = useT();
  const [draft, setDraft] = useState(() => extractPolicyDraft(site.config));
  const initialJson = useMemo(() => JSON.stringify(buildAccessPolicy(extractPolicyDraft(site.config))), [site.config]);
  const currentPolicy = useMemo(() => buildAccessPolicy(draft), [draft]);
  const isDirty = useMemo(() => JSON.stringify(currentPolicy) !== initialJson, [currentPolicy, initialJson]);
  const isDirtyRef = useRef(isDirty);
  const syncedSiteIdRef = useRef(siteId);

  const [sim, setSim] = useState({ ip: '203.0.113.10', path: '/', method: 'GET', ua: '', hasToken: true });
  const [simResult, setSimResult] = useState<SiteSimulateResponse | null>(null);

  useEffect(() => {
    if (syncedSiteIdRef.current !== siteId) {
      syncedSiteIdRef.current = siteId;
      setDraft(extractPolicyDraft(site.config));
      setSimResult(null);
      return;
    }
    if (!isDirtyRef.current) setDraft(extractPolicyDraft(site.config));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [siteId, initialJson]);
  useEffect(() => { isDirtyRef.current = isDirty; }, [isDirty]);

  const geoipQuery = useQuery({ queryKey: queryKeys.settings.geoip, queryFn: getGeoipStatus, staleTime: 60_000 });

  const fromMs = parseWallClockMs(draft.active_from_str);
  const untilMs = parseWallClockMs(draft.active_until_str);
  const timeWindowInvalid = fromMs > 0 && untilMs > 0 && untilMs <= fromMs;

  const saveMutation = useSiteConfigMutation(
    site,
    'sites.policy.savedToast',
    undefined,
    updated => setDraft(extractPolicyDraft(updated.config)),
  );
  useUnsavedSiteGuard(isDirty && !saveMutation.isPending);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelector('[role="dialog"]')) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (isDirty && !timeWindowInvalid && !saveMutation.isPending) saveMutation.mutate({ access_policy: currentPolicy });
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [isDirty, timeWindowInvalid, saveMutation, currentPolicy]);

  const simulateMutation = useMutation({
    mutationFn: () => simulateSiteRequest(siteId, { ip: sim.ip.trim(), path: sim.path.trim() || '/', method: sim.method, user_agent: sim.ua.trim() || undefined, has_token: sim.hasToken }),
    onSuccess: setSimResult,
    onError: toastErr,
  });

  const verdict = simResult
    ? !simResult.allowed ? { tone: 'danger' as const, label: t('sites.sim.verdictDenied'), Icon: ShieldAlert }
      : simResult.action === 'fallback' ? { tone: 'warning' as const, label: t('sites.sim.verdictFallback'), Icon: ShieldAlert }
        : { tone: 'success' as const, label: t('sites.sim.verdictAllowed'), Icon: CheckCircle2 }
    : null;

  const simRows = simResult ? [
    { k: 'sites.sim.action' as const, v: simResult.action, cls: 'font-mono text-ink' },
    { k: 'sites.sim.matchedRule' as const, v: simResult.matched_rule || '—', cls: 'font-mono text-ink' },
    ...(simResult.reason ? [{ k: 'sites.sim.reason' as const, v: simResult.reason, cls: 'text-ink-secondary' }] : []),
    ...(simResult.target_path ? [{ k: 'sites.sim.targetPath' as const, v: simResult.target_path, cls: 'break-all font-mono text-ink' }] : []),
    ...(simResult.redirect_url ? [{ k: 'sites.sim.redirectUrl' as const, v: simResult.redirect_url, cls: 'break-all font-mono text-brand-ink' }] : []),
    ...(simResult.geo_location ? [{ k: 'sites.sim.geoLocation' as const, v: simResult.geo_location, cls: 'text-ink' }] : []),
  ] : [];

  const onSimEnter = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && sim.ip.trim() && !simulateMutation.isPending) {
      e.preventDefault();
      simulateMutation.mutate();
    }
  };

  return (
    <div className="grid gap-6 @5xl/page:grid-cols-12">
      <div className="space-y-5 @5xl/page:col-span-7">
        <SectionCard
          icon={<ShieldCheck className="h-4 w-4 text-brand" />} title={t('sites.policy.title')}
          badge={isDirty ? <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge> : undefined}
          description={t('sites.policy.desc')} contentClassName="space-y-5"
          actions={
            <div className="flex shrink-0 items-center gap-2">
              {isDirty && <Button size="sm" variant="secondary" onClick={() => setDraft(extractPolicyDraft(site.config))}><RotateCcw className="h-3.5 w-3.5" />{t('common.discard')}</Button>}
              <Button size="sm" variant="primary" disabled={!isDirty || timeWindowInvalid} loading={saveMutation.isPending} onClick={() => saveMutation.mutate({ access_policy: currentPolicy })}>
                <Save className="h-3.5 w-3.5" />{t('sites.config.saveBtn')}
              </Button>
            </div>
          }
        >
          <div className="space-y-4">
            {CIDR_EDITORS.map(c => <TagListEditor key={c.key} label={t(c.label)} hint={t(c.hint)} placeholder={t('sites.policy.cidrPlaceholder')} addLabel={t('sites.policy.addTag')} values={draft[c.key]} mono tone={c.tone} onChange={v => setDraft(p => ({ ...p, [c.key]: v }))} />)}
          </div>
          <div className="space-y-4 border-t border-border pt-4">
            {geoipQuery.data && !geoipQuery.data.installed && (
              <Alert tone="warning" title={t('sites.policy.geoipMissingTitle')} action={<Button size="xs" variant="secondary" asChild><Link to="/settings?tab=network">{t('sites.policy.geoipInstallLink')}</Link></Button>}>
                {t('sites.policy.geoipMissingDesc')}
              </Alert>
            )}
            {REGION_EDITORS.map(c => <TagListEditor key={c.key} label={t(c.label)} hint={t(c.hint)} placeholder={t('sites.policy.regionPlaceholder')} addLabel={t('sites.policy.addTag')} values={draft[c.key]} tone={c.tone} onChange={v => setDraft(p => ({ ...p, [c.key]: v }))} />)}
          </div>
          <div className="space-y-3 border-t border-border pt-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-ink"><Clock className="h-3.5 w-3.5 text-brand" /><span>{t('sites.policy.timeWindowTitle')}</span></div>
              {(draft.active_from_str || draft.active_until_str) && <Button size="xs" variant="ghost" onClick={() => setDraft(p => ({ ...p, active_from_str: '', active_until_str: '' }))}>{t('sites.policy.clearWindow')}</Button>}
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t('sites.policy.activeFrom')}><DateTimePicker size="sm" value={draft.active_from_str} onChange={active_from_str => setDraft(p => ({ ...p, active_from_str }))} /></Field>
              <Field label={t('sites.policy.activeUntil')} error={timeWindowInvalid ? t('sites.policy.timeWindowInvalid') : undefined}>
                <DateTimePicker size="sm" hasError={timeWindowInvalid} value={draft.active_until_str} onChange={active_until_str => setDraft(p => ({ ...p, active_until_str }))} />
              </Field>
            </div>
          </div>
          <div className="space-y-3 border-t border-border pt-4">
            <Field label={t('sites.policy.onDenied')}>
              <Segmented<DeniedAction> size="sm" value={draft.on_denied} onChange={on_denied => setDraft(p => ({ ...p, on_denied }))} options={[{ value: 'fallback', label: t('sites.policy.onDeniedFallback') }, { value: 'not_found', label: t('sites.policy.onDeniedNotFound') }, { value: 'redirect', label: t('sites.policy.onDeniedRedirect') }]} />
            </Field>
            {draft.on_denied === 'redirect' && (
              <Field label={t('sites.policy.deniedRedirectUrl')} required>
                <Input value={draft.denied_redirect_url} onChange={e => setDraft(p => ({ ...p, denied_redirect_url: e.target.value }))} placeholder="https://www.company.com" className="font-mono text-xs" />
              </Field>
            )}
          </div>
        </SectionCard>
      </div>

      <div className="@5xl/page:col-span-5">
        <SectionCard icon={<Globe2 className="h-4 w-4 text-brand" />} title={t('sites.sim.title')} description={t('sites.sim.desc')} className="@5xl/page:sticky @5xl/page:top-4" contentClassName="space-y-4">
          {isDirty && <Alert tone="warning">{t('sites.sim.unsavedNotice')}</Alert>}
          <div className="grid gap-3 sm:grid-cols-12">
            <Field label={t('sites.sim.ip')} className="sm:col-span-7"><Input value={sim.ip} onChange={e => setSim(s => ({ ...s, ip: e.target.value }))} onKeyDown={onSimEnter} placeholder="203.0.113.10" className="h-8 font-mono text-xs" /></Field>
            <Field label={t('sites.sim.method')} className="sm:col-span-5"><Select size="sm" value={sim.method} onValueChange={method => setSim(s => ({ ...s, method }))} options={['GET', 'POST', 'HEAD'].map(v => ({ value: v, label: v }))} /></Field>
          </div>
          <Field label={t('sites.sim.path')}><Input value={sim.path} onChange={e => setSim(s => ({ ...s, path: e.target.value }))} onKeyDown={onSimEnter} placeholder="/r/demo-token" className="h-8 font-mono text-xs" /></Field>
          <Field label={t('sites.sim.userAgent')}><Input value={sim.ua} onChange={e => setSim(s => ({ ...s, ua: e.target.value }))} onKeyDown={onSimEnter} placeholder="Mozilla/5.0 (Windows NT 10.0; Win64; x64)..." className="h-8 text-xs" /></Field>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <Switch checked={sim.hasToken} onCheckedChange={hasToken => setSim(s => ({ ...s, hasToken }))} label={t('sites.sim.hasToken')} className="text-xs text-ink-secondary" />
            <Button size="sm" variant="primary" disabled={!sim.ip.trim()} loading={simulateMutation.isPending} onClick={() => simulateMutation.mutate()}><Play className="h-3.5 w-3.5" />{t('sites.sim.runBtn')}</Button>
          </div>
          <div className="border-t border-border pt-4">
            {!simResult || !verdict ? <DashedNotice className="px-3.5">{t('sites.sim.emptyHint')}</DashedNotice> : (
              <div className="space-y-3 rounded-lg border border-border bg-surface-muted/25 p-3.5 text-xs">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Badge size="md" tone={verdict.tone} dot><verdict.Icon className="h-3.5 w-3.5" />{verdict.label}</Badge>
                  <Badge size="sm" tone={httpStatusTone(simResult.status_code, true)}>HTTP {simResult.status_code}</Badge>
                </div>
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-xs">
                  {simRows.map(r => <Fragment key={r.k}><dt className="text-ink-muted">{t(r.k)}</dt><dd className={r.cls}>{r.v}</dd></Fragment>)}
                </dl>
                <div className="border-t border-border/70 pt-2.5">
                  <div className="mb-1.5 text-[11px] font-medium text-ink-muted">{t('sites.sim.effectiveHeaders')}</div>
                  {(simResult.response_headers ?? []).length > 0 ? (
                    <div className="space-y-1">
                      {(simResult.response_headers ?? []).map(h => (
                        <div key={`${h.name}:${h.value}`} className="flex items-baseline gap-1.5 break-all font-mono text-[11px]">
                          <span className="font-semibold text-ink">{h.name}:</span><span className="text-ink-secondary">{h.value}</span>
                        </div>
                      ))}
                    </div>
                  ) : <div className="text-[11px] text-ink-muted">{t('sites.sim.noHeaders')}</div>}
                </div>
              </div>
            )}
          </div>
        </SectionCard>
      </div>
    </div>
  );
}
