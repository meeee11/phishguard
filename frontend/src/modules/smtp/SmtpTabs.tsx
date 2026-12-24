import { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@tanstack/react-table';
import { Activity, Copy, Download, Globe, Layers, Mail, Pencil, Plus, Send, Star, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { PaginatedResponse, SMTPAccountResponse, SmtpPool } from '@/api/generated';
import { batchDeleteSmtpAccounts, clearSmtpDefault, deleteSmtpAccount, deleteSmtpPool, listSmtpAccounts, setSmtpDefault } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, IconButton, Pagination, SearchInput, Segmented, SelectionBar, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { exportSelectedCsv } from '@/lib/csv';
import { formatDateTime } from '@/lib/format';
import { useBatchAction } from '@/lib/useBatchAction';
import { useConfirmDelete } from '@/lib/useConfirmAction';
import { useDebouncedValue } from '@/lib/useDebouncedValue';
import { usePageSize } from '@/lib/usePageSize';
import { OverflowBadges } from './smtpUi';
import { POOL_STRATEGY_KEY } from './smtpUtils';

export function SmtpAccountsTab(p: {
  initialQuery: string | null; onCreate: () => void; onEdit: (a: SMTPAccountResponse) => void;
  onClone: (a: SMTPAccountResponse) => void; onTest: (a: SMTPAccountResponse) => void; onCheckDns: (a: SMTPAccountResponse) => void;
}) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const confirmDelete = useConfirmDelete();

  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = usePageSize('smtp-accounts', 20);
  const [search, setSearch] = useState(() => p.initialQuery ?? '');
  const debouncedSearch = useDebouncedValue(search, 250);
  const [health, setHealth] = useState('');
  const [selectedIds, setSelectedIds] = useState<string[]>([]);

  const batchDelete = useBatchAction({
    execute: batchDeleteSmtpAccounts,
    onDone: () => { setSelectedIds([]); void qc.invalidateQueries({ queryKey: queryKeys.smtp.all }); },
  });

  useEffect(() => { setSelectedIds([]); }, [page, pageSize, debouncedSearch, health]);
  useEffect(() => { if (p.initialQuery !== null) { setSearch(p.initialQuery); setPage(1); } }, [p.initialQuery]);

  const accountsQuery = useQuery({
    queryKey: queryKeys.smtp.accounts(page, pageSize, debouncedSearch, health),
    queryFn: () => listSmtpAccounts(page, pageSize, debouncedSearch, health),
    placeholderData: prev => prev,
  });

  const defaultMutation = useMutation({
    mutationFn: (a: SMTPAccountResponse) => (a.is_default ? clearSmtpDefault(a.id) : setSmtpDefault(a.id)),
    onMutate: async acct => {
      await qc.cancelQueries({ queryKey: queryKeys.smtp.accountsAll });
      const prevLists = qc.getQueriesData<PaginatedResponse<SMTPAccountResponse>>({ queryKey: queryKeys.smtp.accountsAll });
      const next = !acct.is_default;
      qc.setQueriesData<PaginatedResponse<SMTPAccountResponse>>({ queryKey: queryKeys.smtp.accountsAll }, old =>
        old && Array.isArray(old.data)
          ? { ...old, data: old.data.map(it => ({ ...it, is_default: it.id === acct.id ? next : next ? false : it.is_default })) }
          : old,
      );
      return { prevLists };
    },
    onSuccess: () => { toast.success(t('common.saved')); },
    onError: (err, _acct, ctx) => {
      for (const [key, data] of ctx?.prevLists ?? []) qc.setQueryData(key, data);
      toast.error(getErrorMessage(err));
    },
    onSettled: () => { void qc.invalidateQueries({ queryKey: queryKeys.smtp.all }); },
  });

  const { onTest, onCheckDns, onClone, onEdit } = p;
  const columns = useMemo<ColumnDef<SMTPAccountResponse, unknown>[]>(
    () => [
      {
        accessorKey: 'name', header: t('smtp.col.name'),
        cell: ({ row: { original: a } }) => {
          const headerCount = a.custom_headers ? Object.keys(a.custom_headers).length : 0;
          return (
            <div className="group/addr min-w-0">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="font-medium text-ink">{a.name}</span>
                {a.status === 'disabled' && <Badge size="sm" tone="warning">{t('smtp.status.disabled')}</Badge>}
                {a.is_default && <Badge size="sm" tone="brand">{t('smtp.col.defaultBadge')}</Badge>}
                {a.dkim_enabled && <Badge size="sm" tone="success">{t('smtp.col.dkimBadge')}</Badge>}
                {a.warmup_enabled && a.effective_daily_cap > 0 && <Badge size="sm" tone="warning">{t('smtp.warmup.badge', { cap: a.effective_daily_cap })}</Badge>}
                {!a.warmup_enabled && a.daily_cap > 0 && <Badge size="sm" tone="info">{t('smtp.rateLimit.badgeDaily', { cap: a.daily_cap })}</Badge>}
                {a.hourly_cap > 0 && <Badge size="sm" tone="info">{t('smtp.rateLimit.badgeHourly', { cap: a.hourly_cap })}</Badge>}
                {a.min_interval_sec > 0 && <Badge size="sm" tone="neutral">{t('smtp.rateLimit.badgeInterval', { sec: a.min_interval_sec })}</Badge>}
                {headerCount > 0 && <Badge size="sm" tone="neutral">{t('smtp.col.headersBadge', { count: headerCount })}</Badge>}
              </div>
              <div className="flex items-center gap-1 font-mono text-xs text-ink-muted">
                <span className="truncate">{a.from_name ? `${a.from_name} <${a.from_address}>` : a.from_address}</span>
                {a.from_address && (
                  <CopyButton
                    text={a.from_address}
                    tooltip={t('common.copyAddress')}
                    stopPropagation
                    className="h-5 w-5 shrink-0 opacity-0 transition-opacity group-hover/addr:opacity-100 focus-visible:opacity-100"
                  />
                )}
              </div>
            </div>
          );
        },
      },
      {
        accessorKey: 'mode', header: t('smtp.col.channel'),
        cell: ({ row: { original: a } }) => (
          <div>
            <div className="flex flex-wrap items-center gap-1.5">
              <Badge size="sm" tone="neutral">{t(a.mode === 'direct_mx' ? 'smtp.mode.directMx' : 'smtp.mode.relay')}</Badge>
              {a.mode !== 'direct_mx' && a.tls_mode && <Badge size="sm" tone="info">{a.tls_mode.toUpperCase()}</Badge>}
            </div>
            {a.host && <div className="mt-0.5 font-mono text-[11px] text-ink-muted">{a.host}:{a.port}{a.username ? ` · ${a.username}` : ''}</div>}
          </div>
        ),
      },
      {
        accessorKey: 'last_test_ok', header: t('smtp.col.health'),
        cell: ({ row: { original: a } }) =>
          a.last_test_at ? (
            <div>
              <Badge size="sm" tone={a.last_test_ok ? 'success' : 'danger'} dot>{t(a.last_test_ok ? 'smtp.health.passed' : 'smtp.health.failShort')}</Badge>
              <div className="mt-0.5 font-mono text-[11px] text-ink-muted tnum">{formatDateTime(a.last_test_at)}</div>
            </div>
          ) : (
            <Badge size="sm" tone="neutral">{t('smtp.health.untested')}</Badge>
          ),
      },
      {
        accessorKey: 'sent_count', header: t('smtp.col.sentFailed'), meta: { align: 'right' },
        cell: ({ row: { original: a } }) => (
          <span className="font-mono text-xs tnum">
            <span className="text-ink">{a.sent_count}</span><span className="text-ink-muted"> / </span>
            <span className={a.failed_count > 0 ? 'font-medium text-danger-ink' : 'text-ink-muted'}>{a.failed_count}</span>
          </span>
        ),
      },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row: { original: a } }) => (
          <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
            <Button size="xs" variant="secondary" onClick={() => onTest(a)}><Send className="h-3 w-3" />{t('smtp.action.test')}</Button>
            <IconButton label={t('smtp.dns.action')} onClick={() => onCheckDns(a)}><Globe className="h-3.5 w-3.5 text-ink-muted" /></IconButton>
            <IconButton label={t('smtp.clone')} onClick={() => onClone(a)}><Copy className="h-3.5 w-3.5 text-ink-muted" /></IconButton>
            <IconButton label={t(a.is_default ? 'smtp.action.unsetDefault' : 'smtp.setDefault')} onClick={() => defaultMutation.mutate(a)}><Star className={a.is_default ? 'h-3.5 w-3.5 fill-brand text-brand' : 'h-3.5 w-3.5 text-ink-muted'} /></IconButton>
            <IconButton label={t('common.edit')} onClick={() => onEdit(a)}><Pencil className="h-3.5 w-3.5" /></IconButton>
            <IconButton label={t('common.delete')} onClick={() => void confirmDelete({ description: t('smtp.deleteAccountConfirm', { name: a.name }), run: () => deleteSmtpAccount(a.id), invalidate: [queryKeys.smtp.all] })}><Trash2 className="h-3.5 w-3.5 text-danger" /></IconButton>
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, onTest, onCheckDns, onClone, onEdit],
  );

  const exportSelected = () => exportSelectedCsv(
    selectedIds, accountsQuery.data?.data ?? [], a => a.id, 'smtp_accounts_selected.csv',
    [t('common.name'), t('smtp.csv.mode'), t('smtp.csv.host'), t('smtp.csv.port'), t('smtp.csv.fromAddress'), t('smtp.csv.lastTestStatus')],
    a => [a.name, a.mode === 'direct_mx' ? t('smtp.mode.directMx') : t('smtp.mode.relay'), a.host || '', a.port || '', a.from_address, a.last_test_at ? t(a.last_test_ok ? 'smtp.health.passed' : 'smtp.health.failShort') : ''],
  );

  const runBatchDelete = () => {
    void (async () => {
      const ok = await confirm({
        title: t('common.batchDeleteConfirmTitle', { count: selectedIds.length }),
        description: t('smtp.batchDeleteConfirm', { count: selectedIds.length }),
        confirmLabel: t('common.delete'), danger: true,
      });
      if (ok) await batchDelete.run(selectedIds);
    })();
  };

  return (
    <DataSurface
      toolbar={
        <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
          <SearchInput value={search} onChange={v => { setSearch(v); setPage(1); }} placeholder={t('smtp.searchPlaceholder')} className="w-full sm:w-60" />
          <Segmented<string>
            size="sm" value={health} onChange={v => { setHealth(v); setPage(1); }}
            options={[
              { value: '', label: t('common.all') }, { value: 'healthy', label: t('smtp.health.healthy') },
              { value: 'untested', label: t('smtp.health.untested') }, { value: 'failed', label: t('smtp.health.failed') },
            ]}
          />
        </div>
      }
      footer={<Pagination page={page} pageSize={pageSize} total={accountsQuery.data?.total ?? 0} onPageChange={setPage} onPageSizeChange={setPageSize} />}
    >
      <SelectionBar count={selectedIds.length} onClear={() => setSelectedIds([])}>
        <Button size="xs" variant="secondary" onClick={exportSelected}><Download className="h-3 w-3" />{t('common.exportSelectedCsv')}</Button>
        <Button size="xs" variant="dangerOutline" loading={batchDelete.pending} onClick={runBatchDelete}><Trash2 className="h-3 w-3" />{t('common.batchDelete')}</Button>
      </SelectionBar>
      <DataTable
        selectable selectedIds={selectedIds} onSelectionChange={setSelectedIds}
        data={accountsQuery.data?.data ?? []} rowKey={a => a.id}
        loading={accountsQuery.isLoading} fetching={accountsQuery.isFetching}
        error={accountsQuery.error} onRetry={() => void accountsQuery.refetch()} onRowClick={onEdit} columns={columns}
        emptyState={
          search.trim() || health ? (
            <EmptyState icon={<Mail className="h-5 w-5" />} title={t('common.noResults')} action={<Button variant="secondary" size="sm" onClick={() => { setSearch(''); setHealth(''); setPage(1); }}>{t('common.resetFilters')}</Button>} />
          ) : (
            <EmptyState icon={<Mail className="h-5 w-5" />} title={t('smtp.emptyAccountsTitle')} description={t('smtp.emptyAccountsDesc')} action={<Button variant="primary" size="sm" onClick={p.onCreate}><Plus className="h-3.5 w-3.5" />{t('smtp.newAccount')}</Button>} />
          )
        }
      />
    </DataSurface>
  );
}

export function SmtpPoolsTab(p: {
  initialQuery?: string | null; pools: SmtpPool[]; loading: boolean; fetching?: boolean; error?: unknown;
  onRetry?: () => void; onCreate: () => void; onEdit: (pool: SmtpPool) => void; onProbePool: (pool: SmtpPool) => void;
}) {
  const { t } = useT();
  const confirmDelete = useConfirmDelete();
  const [search, setSearch] = useState(() => p.initialQuery ?? '');
  useEffect(() => { if (p.initialQuery !== null && p.initialQuery !== undefined) setSearch(p.initialQuery); }, [p.initialQuery]);

  const visiblePools = useMemo(() => {
    const q = search.trim().toLowerCase();
    return q ? p.pools.filter(x => x.name.toLowerCase().includes(q) || (x.notes ?? '').toLowerCase().includes(q) || x.strategy.toLowerCase().includes(q)) : p.pools;
  }, [p.pools, search]);

  const { onEdit, onProbePool } = p;
  const columns = useMemo<ColumnDef<SmtpPool, unknown>[]>(
    () => [
      {
        accessorKey: 'name', header: t('smtp.col.poolName'),
        cell: ({ row: { original: x } }) => (
          <div className="max-w-xs min-w-0">
            <div className="truncate font-medium text-ink">{x.name}</div>
            {x.notes && <div className="truncate text-xs text-ink-muted">{x.notes}</div>}
          </div>
        ),
      },
      {
        accessorKey: 'strategy', header: t('smtp.col.strategy'),
        cell: ({ row: { original: x } }) => { const k = POOL_STRATEGY_KEY[x.strategy]; return <Badge size="sm" tone="brand">{k ? t(k) : x.strategy}</Badge>; },
      },
      {
        accessorKey: 'members', header: t('smtp.col.members'), enableSorting: false,
        cell: ({ row: { original: x } }) => (
          <OverflowBadges max={3} items={(x.members ?? []).map(m => {
            const parts: string[] = [];
            if (m.daily_cap > 0) parts.push(t('smtp.dailyCapSuffix', { cap: m.daily_cap }));
            if (m.hourly_cap > 0) parts.push(t('smtp.hourlyCapSuffix', { cap: m.hourly_cap }));
            if (m.min_interval_sec > 0) parts.push(t('smtp.intervalSuffix', { sec: m.min_interval_sec }));
            return { key: m.smtp_account_id, label: `${m.account_name || m.smtp_account_id}${parts.length > 0 ? ` (${parts.join(' · ')})` : ''}` };
          })} />
        ),
      },
      {
        accessorKey: 'routes', header: t('smtp.poolModal.routesHeader'), enableSorting: false,
        cell: ({ row: { original: x } }) => (
          <OverflowBadges max={2} items={(x.routes ?? []).map(r => ({ key: `${r.org_unit_id}-${r.smtp_account_id}`, label: `${r.unit_name || r.org_unit_id} → ${r.account_name || r.smtp_account_id}` }))} />
        ),
      },
      {
        accessorKey: 'updated_at', header: t('common.updatedAt'),
        cell: ({ row: { original: x } }) => <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">{formatDateTime(x.updated_at)}</span>,
      },
      {
        id: 'actions', header: t('common.actions'), enableSorting: false,
        cell: ({ row: { original: x } }) => (
          <div className="flex items-center justify-end gap-1" onClick={e => e.stopPropagation()}>
            <Button size="xs" variant="secondary" disabled={(x.members?.length ?? 0) === 0} onClick={() => onProbePool(x)}><Activity className="h-3 w-3" />{t('smtp.poolTest.action')}</Button>
            <IconButton label={t('common.edit')} onClick={() => onEdit(x)}><Pencil className="h-3.5 w-3.5" /></IconButton>
            <IconButton label={t('common.delete')} onClick={() => void confirmDelete({ description: t('smtp.deletePoolConfirm', { name: x.name }), run: () => deleteSmtpPool(x.id), invalidate: [queryKeys.smtp.pools] })}><Trash2 className="h-3.5 w-3.5 text-danger" /></IconButton>
          </div>
        ),
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [t, onEdit, onProbePool],
  );

  return (
    <DataSurface
      toolbar={
        p.pools.length > 0 ? (
          <div className="flex w-full min-w-0 flex-wrap items-center gap-2 sm:w-auto">
            <SearchInput value={search} onChange={setSearch} placeholder={t('smtp.pools.searchPlaceholder')} className="w-full sm:w-64" />
            {search.trim() && visiblePools.length > 0 && <Button size="sm" variant="ghost" onClick={() => setSearch('')}>{t('common.resetFilters')}</Button>}
          </div>
        ) : undefined
      }
    >
      <DataTable
        data={visiblePools} rowKey={x => x.id} loading={p.loading} fetching={p.fetching} error={p.error} onRetry={p.onRetry} onRowClick={onEdit} columns={columns}
        emptyState={
          search.trim() && p.pools.length > 0 ? (
            <EmptyState icon={<Layers className="h-5 w-5" />} title={t('common.noResults')} action={<Button variant="secondary" size="sm" onClick={() => setSearch('')}>{t('common.resetFilters')}</Button>} />
          ) : (
            <EmptyState icon={<Layers className="h-5 w-5" />} title={t('smtp.emptyPoolsTitle')} description={t('smtp.emptyPoolsDesc')} action={<Button variant="primary" size="sm" onClick={p.onCreate}><Plus className="h-3.5 w-3.5" />{t('smtp.newPool')}</Button>} />
          )
        }
      />
    </DataSurface>
  );
}
