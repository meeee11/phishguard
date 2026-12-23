import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Copy, ExternalLink, History, ShieldBan } from 'lucide-react';
import { toast } from 'sonner';
import { listBuildAudits, listCodeTemplates, type BuildAudit, type BuildAuditResultFilter } from '@/api/exetools';
import { revokeBeaconPayload } from '@/api/beacon';
import { getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Badge, Button, DataSurface, DataTable, EmptyState, Modal, Pagination, SearchInput, Segmented, Select, useConfirm,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { formatDateTime } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { stepLabel, useStepMetas } from './exetoolsUtils';

type EnrichedBuildAudit = BuildAudit & { code_template_name?: string; campaign_name?: string };
const DASH = <span className="text-xs text-ink-muted">—</span>;
const shortId = (id: string) => `${id.slice(0, 8)}…`;
const KIND_META: Record<string, readonly ['brand' | 'neutral' | 'info', TranslationKey]> = {
  base: ['brand', 'exetools.history.kindBase'],
  patch: ['neutral', 'exetools.history.kindPatch'],
};

export function BuildHistoryTab() {
  const { t, dynamicT } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePageSize('exetools.audits', 20);
  const [codeTemplateId, setCodeTemplateId] = useState('');
  const [result, setResult] = useState<BuildAuditResultFilter | ''>('');
  const [search, setSearch] = useState('');
  const [errorDetail, setErrorDetail] = useState<{ title: string; message: string } | null>(null);
  const debouncedSearch = useDebouncedValue(search, 300);

  useEffect(() => { setPage(1); }, [codeTemplateId, result, debouncedSearch]);
  useLiveInvalidation({ topics: ['exetools'], refresh: () => void qc.invalidateQueries({ queryKey: queryKeys.exetools.buildAuditsAll }) });

  const auditsQuery = useQuery({
    queryKey: queryKeys.exetools.buildAudits(page, pageSize, codeTemplateId, result, debouncedSearch),
    queryFn: () => listBuildAudits(page, pageSize, codeTemplateId, result, debouncedSearch),
    placeholderData: prev => prev,
  });
  const { metas: stepMetas } = useStepMetas();
  const templateOptionsQuery = useQuery({
    queryKey: queryKeys.exetools.codeTemplateOptions(),
    queryFn: () => listCodeTemplates(1, 100).then(r => r.data),
    staleTime: 2 * 60_000,
  });

  const revokeMutation = useMutation({
    mutationFn: (payloadId: string) => revokeBeaconPayload(payloadId),
    onSuccess: () => { toast.success(t('beacon.revoke.done')); void qc.invalidateQueries({ queryKey: queryKeys.exetools.buildAuditsAll }); },
    onError: err => toast.error(getErrorMessage(err, t('beacon.revoke.failed'))),
  });
  const { mutate: revokePayloadMutate } = revokeMutation;
  const handleRevoke = useCallback(async (payloadId: string) => {
    if (await confirm({ title: t('beacon.revoke.confirmTitle'), description: t('beacon.revoke.confirmDesc', { payloadId }), confirmLabel: t('beacon.revoke.confirmBtn'), danger: true })) {
      revokePayloadMutate(payloadId);
    }
  }, [confirm, revokePayloadMutate, t]);

  const templateNameById = useMemo(
    () => Object.fromEntries((templateOptionsQuery.data ?? []).map(item => [item.id, item.name])),
    [templateOptionsQuery.data],
  );

  const columns = useMemo<ColumnDef<EnrichedBuildAudit, unknown>[]>(() => [
    { accessorKey: 'created_at', header: t('exetools.history.colTime'), cell: ({ row }) => <span className="font-mono text-xs text-ink-secondary tnum">{formatDateTime(row.original.created_at, true)}</span> },
    {
      accessorKey: 'code_template_id', header: t('exetools.history.colTemplate'),
      cell: ({ row }) => {
        const id = row.original.code_template_id;
        if (!id) return DASH;
        const name = row.original.code_template_name || templateNameById[id];
        return <Link to={`/exetools?tab=templates&template=${encodeURIComponent(id)}`} className="text-xs text-brand-ink hover:underline" title={name ?? id}>{name ?? shortId(id)}</Link>;
      },
    },
    {
      accessorKey: 'step_names', header: t('exetools.history.colSteps'),
      cell: ({ row }) => {
        const joined = (row.original.step_names ?? []).map(s => stepLabel(s, stepMetas, dynamicT)).join(' → ');
        return <span className="block max-w-[220px] truncate text-xs text-ink-secondary" title={joined}>{joined || '—'}</span>;
      },
    },
    {
      accessorKey: 'build_kind', header: t('exetools.history.colKind'),
      cell: ({ row }) => {
        const kind = row.original.build_kind;
        if (!kind) return DASH;
        const [tone, labelKey] = KIND_META[kind] ?? (['info', 'exetools.history.kindFull'] as const);
        return <Badge size="sm" tone={tone}>{t(labelKey)}</Badge>;
      },
    },
    {
      accessorKey: 'duration_ms', header: t('exetools.history.colDuration'),
      cell: ({ row }) => <span className="text-xs text-ink-secondary tnum">{row.original.duration_ms < 1000 ? `${row.original.duration_ms}ms` : `${(row.original.duration_ms / 1000).toFixed(1)}s`}</span>,
    },
    {
      accessorKey: 'result', header: t('exetools.history.colResult'),
      cell: ({ row }) => row.original.result === 'success' ? (
        <Badge size="sm" tone="success">{t('exetools.history.success')}</Badge>
      ) : (
        <button type="button" className="cursor-help" onClick={() => setErrorDetail({ title: t('exetools.history.errorTitle'), message: row.original.error_message || t('exetools.history.logEmpty') })}>
          <Badge size="sm" tone="danger">{t('exetools.history.failure')}</Badge>
        </button>
      ),
    },
    {
      accessorKey: 'payload_id', header: t('beacon.hostsPayloadId'),
      cell: ({ row }) => {
        const { payload_id: pid, revoked, result: res } = row.original;
        if (!pid) return DASH;
        if (revoked) return <Badge size="sm" tone="neutral">{t('exetools.history.revoked')}</Badge>;
        if (res !== 'success') return <span className="font-mono text-xs text-ink-muted">{shortId(pid)}</span>;
        return (
          <div className="flex items-center gap-1">
            <button type="button" title={pid} className="font-mono text-xs text-ink-secondary transition-colors hover:text-brand-ink" onClick={() => void copyWithToast(pid, t('common.copied'))}>{shortId(pid)}</button>
            <Button variant="ghost" size="xs" aria-label={t('beacon.revoke.action')} title={t('beacon.revoke.hint')} loading={revokeMutation.isPending && revokeMutation.variables === pid} onClick={() => void handleRevoke(pid)}>
              <ShieldBan className="h-3.5 w-3.5" />
            </Button>
          </div>
        );
      },
    },
    {
      id: 'campaign', header: t('nav.campaigns'), enableSorting: false,
      cell: ({ row }) => row.original.campaign_id ? (
        <Link to={`/campaigns/${row.original.campaign_id}`} className="flex items-center gap-1 text-xs text-brand-ink hover:underline" title={row.original.campaign_name || row.original.campaign_id}>
          <ExternalLink className="h-3 w-3 shrink-0" />
          <span className="max-w-[140px] truncate">{row.original.campaign_name || shortId(row.original.campaign_id)}</span>
        </Link>
      ) : DASH,
    },
  ], [dynamicT, handleRevoke, revokeMutation.isPending, revokeMutation.variables, stepMetas, t, templateNameById]);

  const rows = auditsQuery.data?.data ?? [];
  const hasFilter = Boolean(search.trim() || codeTemplateId || result);
  const resetFilters = () => { setSearch(''); setCodeTemplateId(''); setResult(''); setPage(1); };
  return (
    <DataSurface
      toolbar={
        <div className="flex flex-wrap items-center gap-2">
          <SearchInput value={search} onChange={setSearch} placeholder={t('exetools.history.searchPh')} className="w-64" />
          <Select
            size="sm" value={codeTemplateId} onValueChange={setCodeTemplateId} className="w-56" ariaLabel={t('exetools.history.colTemplate')}
            options={[{ value: '', label: t('exetools.history.allTemplates') }, ...(templateOptionsQuery.data ?? []).map(tp => ({ value: tp.id, label: tp.name }))]}
          />
          <Segmented<BuildAuditResultFilter | ''>
            size="sm" value={result} onChange={setResult}
            options={[{ value: '', label: t('common.all') }, { value: 'success', label: t('exetools.history.success') }, { value: 'failure', label: t('exetools.history.failure') }]}
          />
        </div>
      }
      footer={rows.length > 0 ? <Pagination page={page} pageSize={pageSize} total={auditsQuery.data?.total ?? 0} onPageChange={setPage} onPageSizeChange={setPageSize} /> : undefined}
    >
      <DataTable
        data={rows} rowKey={a => a.id} loading={auditsQuery.isLoading} fetching={auditsQuery.isFetching} error={auditsQuery.error} onRetry={() => void auditsQuery.refetch()} columns={columns}
        emptyState={
          auditsQuery.isError ? (
            <Alert tone="danger" action={<Button variant="secondary" size="xs" onClick={() => void auditsQuery.refetch()}>{t('common.retry')}</Button>}>{t('exetools.history.loadFailed')}</Alert>
          ) : hasFilter ? (
            <EmptyState icon={<History className="h-5 w-5" />} title={t('common.noResults')} action={<Button variant="secondary" size="sm" onClick={resetFilters}>{t('common.resetFilters')}</Button>} />
          ) : (
            <EmptyState icon={<History className="h-5 w-5" />} title={t('exetools.history.emptyTitle')} description={t('exetools.history.emptyDesc')} />
          )
        }
      />
      <Modal
        open={errorDetail !== null} onOpenChange={next => (next ? undefined : setErrorDetail(null))} title={errorDetail?.title ?? ''} size="lg"
        footer={
          <>
            <Button variant="secondary" size="sm" onClick={() => { if (errorDetail) void copyWithToast(errorDetail.message, t('common.copied')); }}><Copy className="h-3.5 w-3.5" />{t('exetools.tpl.copyLog')}</Button>
            <Button variant="secondary" size="sm" onClick={() => setErrorDetail(null)}>{t('common.close')}</Button>
          </>
        }
      >
        <pre className="max-h-[50vh] overflow-auto overscroll-contain whitespace-pre-wrap rounded-md bg-surface-muted p-3 font-mono text-[11px] text-ink-secondary">{errorDetail?.message}</pre>
      </Modal>
    </DataSurface>
  );
}
