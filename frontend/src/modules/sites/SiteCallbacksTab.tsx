import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Eye, RefreshCw, ShieldCheck, Trash2, UserCheck, UserX, Webhook } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import {
  clearSiteCallbacks, deleteSiteCallback, listSiteCallbacks, updateSite,
  type SiteCallbackCapture, type SiteCallbackCaptureConfig,
} from '@/api/infra';
import type { SiteService } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  Badge, Button, DataSurface, DataTable, EmptyState, Pagination, SearchInput, Segmented,
  StatCard, useConfirm,
} from '@/design-system';
import { useT } from '@/i18n';
import { formatDateTime, formatNumber } from '@/lib/format';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { resolveSiteUrl, useUnsavedSiteGuard } from './siteShared';
import { SiteCallbackInspectSheet } from './SiteCallbackInspectSheet';
import { SiteCallbackRulesCard } from './SiteCallbackRulesCard';
import { draftToRule, ruleToDraft, type RuleDraft } from './siteCallbackUtils';

function buildPayload(
  en: boolean, maxPm: string, redactRaw: string, ruleDrafts: RuleDraft[],
): SiteCallbackCaptureConfig {
  const redactKeys = redactRaw.split(/[,;\n]+/).map(s => s.trim()).filter(Boolean);
  return {
    enabled: en,
    max_per_minute: Math.min(1200, Math.max(1, parseInt(maxPm, 10) || 120)),
    redact_keys: redactKeys.length ? redactKeys : undefined,
    rules: ruleDrafts.filter(r => r.path.trim()).map(draftToRule),
  };
}

export function SiteCallbacksTab({ site }: { site: SiteService }) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();

  const [enabled, setEnabled] = useState(false);
  const [maxPerMin, setMaxPerMin] = useState('120');
  const [redactKeysText, setRedactKeysText] = useState('');
  const [rules, setRules] = useState<RuleDraft[]>([]);

  const [attrFilter, setAttrFilter] = useState<'all' | 'true' | 'false'>('all');
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search, 250);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePageSize('site-callbacks', 20);
  const [inspectItem, setInspectItem] = useState<SiteCallbackCapture | null>(null);

  const serverCb = site.config?.callback_capture;
  const serverDraftSig = useMemo(() => {
    const seededRules = (serverCb?.rules ?? []).map(ruleToDraft);
    return JSON.stringify(buildPayload(
      Boolean(serverCb?.enabled),
      String(serverCb?.max_per_minute || 120),
      (serverCb?.redact_keys ?? []).join(', '),
      seededRules,
    ));
  }, [serverCb]);

  const localDraftSig = useMemo(
    () => JSON.stringify(buildPayload(enabled, maxPerMin, redactKeysText, rules)),
    [enabled, maxPerMin, redactKeysText, rules],
  );

  const [syncedSig, setSyncedSig] = useState('');
  const lastSiteIdRef = useRef<string | null>(null);
  const isDirty = Boolean(syncedSig && localDraftSig !== syncedSig);

  useEffect(() => {
    const switched = lastSiteIdRef.current !== site.id;
    if (!switched && (serverDraftSig === syncedSig || isDirty)) return;
    lastSiteIdRef.current = site.id;
    setEnabled(Boolean(serverCb?.enabled));
    setMaxPerMin(String(serverCb?.max_per_minute || 120));
    setRedactKeysText((serverCb?.redact_keys ?? []).join(', '));
    setRules((serverCb?.rules ?? []).map(ruleToDraft));
    setSyncedSig(serverDraftSig);
  }, [site.id, serverCb, serverDraftSig, syncedSig, isDirty]);

  const capturesQuery = useQuery({
    queryKey: queryKeys.sites.callbacks(site.id, page, pageSize, debouncedSearch, attrFilter),
    queryFn: () => listSiteCallbacks(site.id, { page, pageSize, q: debouncedSearch, attributed: attrFilter }),
    placeholderData: prev => prev,
  });

  const saveConfigMutation = useMutation({
    mutationFn: () => {
      const nextCb = buildPayload(enabled, maxPerMin, redactKeysText, rules);
      return updateSite(site.id, {
        config: {
          ...(site.config ?? {}),
          callback_capture: nextCb,
        },
      });
    },
    onSuccess: updated => {
      const cb = updated.config?.callback_capture;
      const nextEnabled = Boolean(cb?.enabled);
      const nextMax = String(cb?.max_per_minute || 120);
      const nextRedact = (cb?.redact_keys ?? []).join(', ');
      const nextRules = (cb?.rules ?? []).map(ruleToDraft);
      setEnabled(nextEnabled);
      setMaxPerMin(nextMax);
      setRedactKeysText(nextRedact);
      setRules(nextRules);
      setSyncedSig(JSON.stringify(buildPayload(nextEnabled, nextMax, nextRedact, nextRules)));
      toast.success(t('sites.callbacks.savedToast'));
      qc.setQueryData(queryKeys.sites.detail(site.id), updated);
      void qc.invalidateQueries({ queryKey: queryKeys.sites.routes(site.id) });
      void qc.invalidateQueries({ queryKey: queryKeys.sites.all });
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  useUnsavedSiteGuard(isDirty && !saveConfigMutation.isPending);

  useEffect(() => {
    if (!isDirty || saveConfigMutation.isPending) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelector('[role="dialog"]')) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        saveConfigMutation.mutate();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [isDirty, saveConfigMutation]);

  const deleteOneMutation = useMutation({
    mutationFn: (cid: string) => deleteSiteCallback(site.id, cid),
    onSuccess: (_res, cid) => {
      toast.success(t('common.deleted'));
      setInspectItem(prev => (prev?.id === cid ? null : prev));
      void qc.invalidateQueries({ queryKey: queryKeys.sites.callbacksAll(site.id) });
    },
    onError: err => toast.error(getErrorMessage(err)),
  });
  const { mutate: deleteOneMutate } = deleteOneMutation;

  const clearAllMutation = useMutation({
    mutationFn: () => clearSiteCallbacks(site.id),
    onSuccess: res => {
      toast.success(t('sites.callbacks.clearedToast', { count: res.deleted }));
      setInspectItem(null);
      void qc.invalidateQueries({ queryKey: queryKeys.sites.callbacksAll(site.id) });
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const addPreset = (preset: 'redirect' | 'cors' | 'csrf') => {
    setEnabled(true);
    const candidate: RuleDraft =
      preset === 'redirect'
        ? {
            path: '/cb/oauth', methods: ['GET'], capture_body: false, max_body_bytes: '4096',
            capture_headers: '', token_param: 't', cors_allow_origin: '', redirect_url: '', response_status: '',
            note: t('sites.callbacks.preset.redirect'),
          }
        : preset === 'cors'
          ? {
              path: '/cb/cors/*', methods: ['GET', 'POST'], capture_body: true, max_body_bytes: '4096',
              capture_headers: 'Authorization', token_param: 't', cors_allow_origin: 'reflect', redirect_url: '', response_status: '',
              note: t('sites.callbacks.preset.cors'),
            }
          : {
              path: '/cb/csrf', methods: ['POST', 'GET'], capture_body: true, max_body_bytes: '4096',
              capture_headers: 'Referer, Origin', token_param: 't', cors_allow_origin: '', redirect_url: '', response_status: '',
              note: t('sites.callbacks.preset.csrf'),
            };
    setRules(prev => {
      if (prev.some(r => r.path.toLowerCase() === candidate.path.toLowerCase())) {
        return [...prev, { ...candidate, path: `${candidate.path.replace(/\/\*$/, '')}-${prev.length + 1}` }];
      }
      return [...prev, candidate];
    });
  };

  const addEmptyRule = () => setRules(prev => [...prev, {
    path: `/cb/hook-${prev.length + 1}`, methods: ['GET', 'POST'], capture_body: false, max_body_bytes: '4096',
    capture_headers: '', token_param: 't', cors_allow_origin: '', redirect_url: '', response_status: '', note: '',
  }]);

  const patchRule = (idx: number, patch: Partial<RuleDraft>) =>
    setRules(prev => prev.map((r, i) => (i === idx ? { ...r, ...patch } : r)));

  const toggleMethod = (idx: number, m: string) =>
    setRules(prev => prev.map((r, i) => {
      if (i !== idx) return r;
      const has = r.methods.includes(m);
      const next = has ? r.methods.filter(x => x !== m) : [...r.methods, m];
      return { ...r, methods: next.length ? next : ['GET'] };
    }));

  const siteBaseUrl = (resolveSiteUrl(site) ?? '').replace(/\/$/, '');

  const columns = useMemo<ColumnDef<SiteCallbackCapture, unknown>[]>(() => [
    {
      accessorKey: 'created_at',
      header: t('common.createdAt'),
      cell: ({ row }) => (
        <span className="font-mono text-[11px] whitespace-nowrap text-ink-muted tnum">
          {formatDateTime(row.original.created_at, true)}
        </span>
      ),
    },
    {
      accessorKey: 'request_path',
      header: t('sites.callbacks.col.endpoint'),
      cell: ({ row: { original: c } }) => (
        <div className="max-w-[180px] min-w-0 2xl:max-w-[240px]">
          <div className="flex items-center gap-1.5">
            <Badge size="sm" tone={c.method === 'POST' ? 'brand' : 'info'} className="shrink-0">{c.method}</Badge>
            <span className="truncate font-mono text-xs font-medium text-ink" title={c.request_path}>{c.request_path}</span>
          </div>
          <div className="mt-0.5 truncate font-mono text-[11px] text-ink-muted">{c.rule_path}</div>
        </div>
      ),
    },
    {
      accessorKey: 'attributed',
      header: t('sites.callbacks.col.attribution'),
      cell: ({ row: { original: c } }) => c.attributed ? (
        <Badge size="sm" tone="success" title={c.target_email || c.target_id}>
          <UserCheck className="h-3 w-3 shrink-0" />
          <span className="max-w-[125px] truncate 2xl:max-w-[170px]">{c.target_email || c.target_id}</span>
        </Badge>
      ) : (
        <Badge size="sm" tone="neutral">
          <UserX className="h-3 w-3 shrink-0" />
          {t('sites.callbacks.unattributed')}
        </Badge>
      ),
    },
    {
      id: 'payload',
      header: t('sites.callbacks.col.payload'),
      enableSorting: false,
      cell: ({ row: { original: c } }) => {
        const preview = c.body_preview || (c.query_json && c.query_json !== '{}' ? c.query_json : '');
        return (
          <div className="max-w-[200px] min-w-0 space-y-1 2xl:max-w-xs">
            <div className="truncate font-mono text-[11px] text-ink-secondary" title={preview || undefined}>
              {preview || '—'}
            </div>
            <div className="flex flex-wrap items-center gap-1">
              {(c.redacted_keys?.length ?? 0) > 0 && (
                <Badge size="sm" tone="success">
                  <ShieldCheck className="h-2.5 w-2.5" />
                  {t('sites.callbacks.redactedBadge', { count: c.redacted_keys?.length ?? 0 })}
                </Badge>
              )}
              {c.body_truncated && (
                <Badge size="sm" tone="warning">{t('sites.callbacks.truncatedBadge')}</Badge>
              )}
            </div>
          </div>
        );
      },
    },
    {
      accessorKey: 'source_ip',
      header: t('sites.callbacks.col.source'),
      cell: ({ row: { original: c } }) => (
        <div className="max-w-[140px] min-w-0 text-xs 2xl:max-w-[180px]">
          <div className="truncate font-mono text-[11px] text-ink-secondary">{c.source_ip || '—'}</div>
          {(c.origin || c.referer) && (
            <div className="truncate font-mono text-[10px] text-ink-muted" title={c.origin || c.referer}>
              {c.origin || c.referer}
            </div>
          )}
        </div>
      ),
    },
    {
      id: 'actions',
      header: t('common.actions'),
      enableSorting: false,
      meta: { align: 'right' },
      cell: ({ row: { original: c } }) => (
        <div className="flex justify-end gap-0.5 whitespace-nowrap">
          <Button size="iconSm" variant="ghost" title={t('common.viewDetails')} aria-label={t('common.viewDetails')} onClick={() => setInspectItem(c)}>
            <Eye className="h-3.5 w-3.5" />
          </Button>
          <Button
            size="iconSm"
            variant="ghost"
            title={t('common.delete')}
            aria-label={t('common.delete')}
            onClick={e => {
              e.stopPropagation();
              void confirm({
                title: t('common.confirmDeleteTitle'),
                description: `${c.method} ${c.request_path}`,
                confirmLabel: t('common.delete'),
                danger: true,
              }).then(ok => { if (ok) deleteOneMutate(c.id); });
            }}
          >
            <Trash2 className="h-3.5 w-3.5 text-danger" />
          </Button>
        </div>
      ),
    },
  ], [t, confirm, deleteOneMutate]);

  const handleClearAll = async () => {
    const ok = await confirm({
      title: t('sites.callbacks.clearConfirmTitle'),
      description: t('sites.callbacks.clearConfirmDesc'),
      confirmLabel: t('common.delete'),
      danger: true,
    });
    if (ok) clearAllMutation.mutate();
  };

  const rows = capturesQuery.data?.data ?? [];
  const total = capturesQuery.data?.total ?? 0;
  const attrCount = capturesQuery.data?.attributed_count ?? 0;
  const unattrCount = capturesQuery.data?.unattributed_count ?? 0;

  return (
    <div className="space-y-5">
      <SiteCallbackRulesCard
        enabled={enabled}
        onEnabledChange={setEnabled}
        maxPerMin={maxPerMin}
        onMaxPerMinChange={setMaxPerMin}
        redactKeysText={redactKeysText}
        onRedactKeysTextChange={setRedactKeysText}
        rules={rules}
        onAddPreset={addPreset}
        onAddRule={addEmptyRule}
        onRemoveRule={idx => setRules(prev => prev.filter((_, i) => i !== idx))}
        onPatchRule={patchRule}
        onToggleMethod={toggleMethod}
        siteBaseUrl={siteBaseUrl}
        isDirty={isDirty}
        saving={saveConfigMutation.isPending}
        onSave={() => saveConfigMutation.mutate()}
      />

      <div className="grid gap-4 @xl/page:grid-cols-3">
        <StatCard label={t('sites.callbacks.stat.total')} value={formatNumber(attrCount + unattrCount)} sub={t('sites.callbacks.stat.totalSub')} icon={<Webhook className="h-4 w-4" />} tone="brand" />
        <StatCard label={t('sites.callbacks.stat.attributed')} value={formatNumber(attrCount)} sub={t('sites.callbacks.stat.attributedSub')} icon={<UserCheck className="h-4 w-4" />} tone="success" />
        <StatCard label={t('sites.callbacks.stat.unattributed')} value={formatNumber(unattrCount)} sub={t('sites.callbacks.stat.unattributedSub')} icon={<UserX className="h-4 w-4" />} tone="info" />
      </div>

      <DataSurface
        toolbar={
          <>
            <div className="flex flex-wrap items-center gap-2.5">
              <Segmented<'all' | 'true' | 'false'>
                size="sm"
                value={attrFilter}
                onChange={v => { setAttrFilter(v); setPage(1); }}
                options={[
                  { value: 'all', label: t('common.all'), count: attrCount + unattrCount },
                  { value: 'true', label: t('sites.callbacks.filterAttributed'), count: attrCount },
                  { value: 'false', label: t('sites.callbacks.filterUnattributed'), count: unattrCount },
                ]}
              />
              <SearchInput value={search} onChange={v => { setSearch(v); setPage(1); }} placeholder={t('sites.callbacks.searchPlaceholder')} className="w-full sm:w-56" />
            </div>
            <div className="flex items-center gap-2">
              <Button size="sm" variant="secondary" loading={capturesQuery.isFetching} onClick={() => void capturesQuery.refetch()}>
                <RefreshCw className="h-3.5 w-3.5" />
                {t('common.refresh')}
              </Button>
              {(attrCount + unattrCount) > 0 && (
                <Button size="sm" variant="dangerOutline" loading={clearAllMutation.isPending} onClick={() => void handleClearAll()}>
                  <Trash2 className="h-3.5 w-3.5" />
                  {t('sites.callbacks.clearAll')}
                </Button>
              )}
            </div>
          </>
        }
        footer={<Pagination page={page} pageSize={pageSize} total={total} onPageChange={setPage} onPageSizeChange={setPageSize} />}
      >
        <DataTable
          data={rows}
          rowKey={c => c.id}
          loading={capturesQuery.isLoading}
          fetching={capturesQuery.isFetching}
          error={capturesQuery.error}
          onRetry={() => void capturesQuery.refetch()}
          onRowClick={setInspectItem}
          emptyState={
            <EmptyState
              icon={<Webhook className="h-5 w-5" />}
              title={t('sites.callbacks.emptyTitle')}
              description={t('sites.callbacks.emptyDesc')}
            />
          }
          columns={columns}
        />
      </DataSurface>

      <SiteCallbackInspectSheet item={inspectItem} onClose={() => setInspectItem(null)} />
    </div>
  );
}
