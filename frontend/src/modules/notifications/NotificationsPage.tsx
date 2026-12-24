import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient, type QueryKey } from '@tanstack/react-query';
import { AlertTriangle, ArrowUpRight, Bell, BellRing, Check, CheckCheck, Clock, Play, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { Notification, NotificationStats, PaginatedResponse } from '@/api/generated';
import {
  batchNotificationAction, clearReadNotifications, deleteNotification, getNotificationStats,
  getNotificationWebhooks, listNotifications, markAllNotificationsRead, markNotificationRead, simulateNotification,
} from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import {
  Alert, Badge, Button, Checkbox, DataSurface, EmptyState, PageContainer, PageHeader,
  Pagination, Segmented, SelectionBar, Skeleton, StatCard, Switch, useConfirm,
} from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatNumber, formatRelativeTime } from '@/lib/format';
import { useBatchAction } from '@/lib/useBatchAction';
import { usePageSize } from '@/lib/usePageSize';
import { useUrlPageParam, useUrlSearchParam } from '@/lib/useUrlSearchState';

const LEVEL_KEY: Record<string, TranslationKey> = {
  info: 'notifications.level.info', warning: 'notifications.level.warning',
  error: 'notifications.level.error', critical: 'notifications.level.critical',
};
const TYPE_KEY: Record<string, TranslationKey> = {
  credential_submitted: 'notifications.filter.credential', file_downloaded: 'notifications.filter.fileDownloaded',
  campaign_completed: 'notifications.filter.completed', campaign_auto_paused: 'notifications.filter.autoPaused',
  form_submit_abuse: 'notifications.filter.formAbuse', test: 'notifications.filter.test',
};
const levelTone = (l: string): 'danger' | 'warning' | 'info' | 'neutral' =>
  l === 'error' || l === 'critical' ? 'danger' : l === 'warning' ? 'warning' : l === 'info' ? 'info' : 'neutral';

type SnapCtx = {
  prevLists: Array<[QueryKey, PaginatedResponse<Notification> | undefined]>;
  prevStats: NotificationStats | undefined;
  prevCount: { count: number } | undefined;
};

export function NotificationsPage() {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [page, setPage] = useUrlPageParam();
  const [pageSize, setPageSize] = usePageSize('notifications', 20);
  const [unreadParam, setUnreadParam] = useUrlSearchParam('unread', '');
  const unreadOnly = unreadParam === '1';
  const [typeFilter, setTypeFilter] = useUrlSearchParam('type', '');
  const [selectedIds, setSelectedIds] = useState<string[]>([]);

  const invalidate = () => { void qc.invalidateQueries({ queryKey: queryKeys.notifications.all }); };
  const onBatchDone = () => { setSelectedIds([]); invalidate(); };
  const batchRead = useBatchAction({ execute: ids => batchNotificationAction('read', ids), onDone: onBatchDone });
  const batchDelete = useBatchAction({ execute: ids => batchNotificationAction('delete', ids), onDone: onBatchDone });
  const batchPending = batchRead.pending || batchDelete.pending;

  useEffect(() => { setSelectedIds(prev => (prev.length === 0 ? prev : [])); }, [page, pageSize, unreadOnly, typeFilter]);

  const statsQuery = useQuery({ queryKey: queryKeys.notifications.stats, queryFn: getNotificationStats });
  const webhooksQuery = useQuery({ queryKey: queryKeys.settings.webhooks, queryFn: getNotificationWebhooks, staleTime: 60_000 });
  const listQuery = useQuery({
    queryKey: queryKeys.notifications.list(page, pageSize, unreadOnly, typeFilter),
    queryFn: () => listNotifications(page, pageSize, unreadOnly, typeFilter ? [typeFilter] : []),
    placeholderData: prev => prev,
  });

  const stats = statsQuery.data;
  const rows = listQuery.data?.data ?? [];
  const listUnavailable = !listQuery.isSuccess || listQuery.isPlaceholderData;
  const totalsUnavailable = !statsQuery.isSuccess || listUnavailable;
  const activeWebhooks = webhooksQuery.data
    ? (['feishu', 'wecom', 'dingtalk', 'webhook'] as const).filter(k => webhooksQuery.data[k]?.enabled && Boolean(webhooksQuery.data[k]?.url)).length
    : 0;

  const snapshot = async (): Promise<SnapCtx> => {
    await qc.cancelQueries({ queryKey: queryKeys.notifications.all });
    return {
      prevLists: qc.getQueriesData<PaginatedResponse<Notification>>({ queryKey: queryKeys.notifications.listAll }),
      prevStats: qc.getQueryData<NotificationStats>(queryKeys.notifications.stats),
      prevCount: qc.getQueryData<{ count: number }>(queryKeys.notifications.unreadCount),
    };
  };
  const rollback = (err: unknown, ctx?: SnapCtx) => {
    for (const [k, d] of ctx?.prevLists ?? []) qc.setQueryData(k, d);
    if (ctx?.prevStats !== undefined) qc.setQueryData(queryKeys.notifications.stats, ctx.prevStats);
    if (ctx?.prevCount !== undefined) qc.setQueryData(queryKeys.notifications.unreadCount, ctx.prevCount);
    toast.error(getErrorMessage(err));
  };
  const patchLists = (fn: (o: PaginatedResponse<Notification>) => PaginatedResponse<Notification>) =>
    qc.setQueriesData<PaginatedResponse<Notification>>({ queryKey: queryKeys.notifications.listAll }, o => (o && Array.isArray(o.data) ? fn(o) : o));

  const markReadMutation = useMutation({
    mutationFn: markNotificationRead,
    onMutate: async id => {
      const ctx = await snapshot();
      patchLists(o => ({ ...o, data: unreadOnly ? o.data.filter(i => i.id !== id) : o.data.map(i => (i.id === id ? { ...i, read: true } : i)) }));
      if (ctx.prevStats && ctx.prevStats.unread > 0) qc.setQueryData(queryKeys.notifications.stats, { ...ctx.prevStats, unread: ctx.prevStats.unread - 1 });
      if (ctx.prevCount && ctx.prevCount.count > 0) qc.setQueryData(queryKeys.notifications.unreadCount, { count: ctx.prevCount.count - 1 });
      return ctx;
    },
    onError: (err, _id, ctx) => rollback(err, ctx),
    onSettled: invalidate,
  });

  const markAllMutation = useMutation({
    mutationFn: markAllNotificationsRead,
    onMutate: async () => {
      const ctx = await snapshot();
      patchLists(o => ({ ...o, data: unreadOnly ? [] : o.data.map(i => ({ ...i, read: true })) }));
      if (ctx.prevStats) qc.setQueryData(queryKeys.notifications.stats, { ...ctx.prevStats, unread: 0 });
      qc.setQueryData(queryKeys.notifications.unreadCount, { count: 0 });
      return ctx;
    },
    onSuccess: () => toast.success(t('notifications.markedAllToast')),
    onError: (err, _v, ctx) => rollback(err, ctx),
    onSettled: invalidate,
  });

  const deleteMutation = useMutation({
    mutationFn: deleteNotification,
    onMutate: async id => {
      const ctx = await snapshot();
      const target = rows.find(r => r.id === id);
      patchLists(o => ({ ...o, total: Math.max(0, o.total - 1), data: o.data.filter(i => i.id !== id) }));
      if (ctx.prevStats) {
        qc.setQueryData(queryKeys.notifications.stats, {
          ...ctx.prevStats,
          total: Math.max(0, ctx.prevStats.total - 1),
          unread: target && !target.read ? Math.max(0, ctx.prevStats.unread - 1) : ctx.prevStats.unread,
        });
      }
      return ctx;
    },
    onError: (err, _id, ctx) => rollback(err, ctx),
    onSettled: invalidate,
  });

  const clearReadMutation = useMutation({
    mutationFn: clearReadNotifications,
    onSuccess: res => { toast.success(t('notifications.clearedReadToast', { count: res.deleted })); invalidate(); },
    onError: err => toast.error(getErrorMessage(err)),
  });
  const simulateMutation = useMutation({
    mutationFn: simulateNotification,
    onSuccess: () => { toast.success(t('notifications.simulatedToast')); invalidate(); },
    onError: err => toast.error(getErrorMessage(err)),
  });

  const selectedSet = new Set(selectedIds);
  const allSelected = rows.length > 0 && rows.every(n => selectedSet.has(n.id));
  const unreadSelectedIds = rows.filter(n => selectedSet.has(n.id) && !n.read).map(n => n.id);
  const toggleOne = (id: string, checked: boolean) =>
    setSelectedIds(prev => { const s = new Set(prev); if (checked) s.add(id); else s.delete(id); return Array.from(s); });
  const openNotification = (n: Notification) => {
    if (!n.link) return;
    if (!n.read) markReadMutation.mutate(n.id);
    void navigate(n.link);
  };

  return (
    <PageContainer>
      <PageHeader
        title={t('notifications.title')}
        description={t('notifications.subtitle')}
        actions={
          <>
            <Button size="sm" variant="ghost" loading={simulateMutation.isPending} onClick={() => simulateMutation.mutate()}>
              <Play className="h-3.5 w-3.5" />{t('notifications.simulate')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={totalsUnavailable || !stats || stats.total <= stats.unread}
              loading={clearReadMutation.isPending}
              onClick={() => {
                void confirm({
                  title: t('notifications.clearReadConfirmTitle'), description: t('notifications.clearReadConfirmDesc'),
                  confirmLabel: t('notifications.clearRead'), danger: true,
                }).then(ok => { if (ok) clearReadMutation.mutate(); });
              }}
            >
              <Trash2 className="h-3.5 w-3.5" />{t('notifications.clearRead')}
            </Button>
            <Button size="sm" variant="primary" disabled={totalsUnavailable || !stats || stats.unread === 0} loading={markAllMutation.isPending} onClick={() => markAllMutation.mutate()}>
              <CheckCheck className="h-3.5 w-3.5" />{t('notifications.markAllRead')}
            </Button>
          </>
        }
      />

      {statsQuery.isLoading ? (
        <div className="animate-delayed-reveal mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
          {Array.from({ length: 4 }).map((_, i) => <Skeleton key={i} className="h-[98px] rounded-xl" />)}
        </div>
      ) : stats && (
        <div className="mb-6 grid gap-4 @xl/page:grid-cols-2 @4xl/page:grid-cols-4">
          <StatCard
            label={t('notifications.stat.unread')}
            value={formatNumber(stats.unread)}
            sub={t('notifications.stat.totalSub', { count: stats.total })}
            icon={<BellRing className="h-4 w-4" />}
            tone="brand"
            onClick={() => setUnreadParam(unreadOnly ? '' : '1')}
            className={cn(unreadOnly && 'border-brand ring-1 ring-brand/30')}
          />
          <StatCard label={t('notifications.stat.today')} value={formatNumber(stats.today)} sub={t('notifications.stat.sseSub')} icon={<Clock className="h-4 w-4" />} tone="info" />
          <StatCard label={t('notifications.stat.abnormal')} value={formatNumber(stats.abnormal)} sub={t('notifications.stat.abnormalSub')} icon={<AlertTriangle className="h-4 w-4" />} tone="danger" />
          <div
            role="button"
            tabIndex={0}
            onClick={() => void navigate('/settings?tab=notifications')}
            onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); void navigate('/settings?tab=notifications'); } }}
            className="cursor-pointer rounded-xl transition-opacity hover:opacity-90 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand/40"
          >
            <StatCard
              label={t('notifications.stat.channels')}
              value={activeWebhooks > 0 ? t('notifications.stat.channelsCount', { count: activeWebhooks }) : t('notifications.stat.channelsInAppOnly')}
              valueClassName="text-lg leading-8"
              sub={t('notifications.stat.channelsManage')}
              icon={<Bell className="h-4 w-4" />}
              tone={activeWebhooks > 0 ? 'success' : 'neutral'}
            />
          </div>
        </div>
      )}

      <DataSurface
        toolbar={
          <>
            <div className="flex min-w-0 max-w-full flex-wrap items-center gap-3">
              {rows.length > 0 && <Checkbox checked={allSelected} onCheckedChange={c => setSelectedIds(c ? rows.map(n => n.id) : [])} label={t('common.selectAll')} />}
              <Segmented<string>
                size="sm"
                value={typeFilter}
                onChange={setTypeFilter}
                options={[{ value: '', label: t('notifications.filter.all') }, ...Object.entries(TYPE_KEY).map(([value, key]) => ({ value, label: t(key) }))]}
              />
            </div>
            <Switch checked={unreadOnly} onCheckedChange={v => setUnreadParam(v ? '1' : '')} label={t('notifications.unreadOnly')} />
          </>
        }
        footer={<Pagination page={page} pageSize={pageSize} total={listQuery.data?.total ?? 0} onPageChange={setPage} onPageSizeChange={setPageSize} />}
      >
        <SelectionBar count={selectedIds.length} onClear={() => setSelectedIds([])}>
          <Button size="xs" variant="secondary" disabled={listUnavailable || unreadSelectedIds.length === 0} loading={batchPending} onClick={() => { if (unreadSelectedIds.length) void batchRead.run(unreadSelectedIds); }}>
            <CheckCheck className="h-3 w-3" />{t('common.batchMarkRead')}
          </Button>
          <Button
            size="xs"
            variant="dangerOutline"
            disabled={listUnavailable}
            loading={batchPending}
            onClick={() => {
              if (!selectedIds.length) return;
              void confirm({
                title: t('common.batchDeleteConfirmTitle', { count: selectedIds.length }),
                description: t('common.batchDeleteConfirmDesc'), confirmLabel: t('common.delete'), danger: true,
              }).then(ok => { if (ok) void batchDelete.run(selectedIds); });
            }}
          >
            <Trash2 className="h-3 w-3" />{t('common.batchDelete')}
          </Button>
        </SelectionBar>
        {listQuery.isError && (
          <div className="p-4">
            <Alert
              tone="danger"
              action={<Button size="xs" variant="secondary" onClick={() => void listQuery.refetch()}>{t('common.retry')}</Button>}
            >
              {t('common.loadFailed')}
            </Alert>
          </div>
        )}
        {listQuery.isError && rows.length === 0 ? null : listQuery.isLoading && rows.length === 0 ? (
          <div className="animate-delayed-reveal divide-y divide-border">
            {Array.from({ length: 4 }).map((_, i) => (
              <div key={i} className="flex items-start gap-4 px-5 py-4">
                <Skeleton className="mt-1 h-4 w-4 shrink-0 rounded" />
                <div className="min-w-0 flex-1 space-y-2">
                  <div className="flex items-center gap-2"><Skeleton className="h-4 w-48" /><Skeleton className="h-4 w-12 rounded-full" /><Skeleton className="h-4 w-16 rounded-full" /></div>
                  <Skeleton className="h-3.5 w-3/4" /><Skeleton className="h-3 w-32" />
                </div>
              </div>
            ))}
          </div>
        ) : rows.length === 0 ? (
          <EmptyState
            icon={<Bell className="h-5 w-5" />}
            title={unreadOnly ? t('notifications.emptyUnread') : typeFilter ? t('common.noResults') : t('notifications.emptyAll')}
            action={
              (typeFilter || unreadOnly) ? (
                <Button size="sm" variant="secondary" onClick={() => { setTypeFilter(''); setUnreadParam(''); }}>{t('common.resetFilters')}</Button>
              ) : undefined
            }
            className="py-12"
          />
        ) : (
          <div className="divide-y divide-border">
            {rows.map((n, index) => (
              <div key={n.id} className={cn('flex items-start justify-between gap-4 px-5 py-4 transition-colors hover:bg-surface-hover/60', !n.read && 'bg-brand-soft/25')}>
                <div className="pt-0.5">
                  <Checkbox
                    checked={selectedSet.has(n.id)}
                    aria-label={t('notifications.selectRow', { row: index + 1 })}
                    onCheckedChange={c => toggleOne(n.id, c)}
                  />
                </div>
                {n.link ? (
                  <div
                    role="button"
                    tabIndex={0}
                    className="group/item min-w-0 flex-1 cursor-pointer rounded-md focus-visible:outline-2 focus-visible:outline-brand"
                    onClick={() => openNotification(n)}
                    onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); openNotification(n); } }}
                  >
                    <div className="flex flex-wrap items-center gap-2">
                      {!n.read && <span className="h-2 w-2 rounded-full bg-brand" />}
                      <span className="text-sm font-medium text-ink transition-colors group-hover/item:text-brand-ink">{n.title}</span>
                      <Badge size="sm" tone={levelTone(n.level)}>{LEVEL_KEY[n.level] ? t(LEVEL_KEY[n.level]!) : n.level}</Badge>
                      <Badge size="sm" tone="neutral">{TYPE_KEY[n.type] ? t(TYPE_KEY[n.type]!) : n.type}</Badge>
                    </div>
                    {n.body && <p className="mt-1 whitespace-pre-line text-xs text-ink-secondary">{n.body}</p>}
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-2.5 gap-y-1">
                      <span className="font-mono text-[11px] text-ink-muted tnum" title={formatDateTime(n.created_at, true)}>
                        {formatRelativeTime(n.created_at, locale)}
                      </span>
                      <span className="inline-flex items-center gap-0.5 text-[11px] font-medium text-brand-ink opacity-85 transition-opacity group-hover/item:opacity-100">
                        {t('notifications.viewLinked')}
                        <ArrowUpRight className="h-3 w-3 shrink-0" aria-hidden />
                      </span>
                    </div>
                  </div>
                ) : (
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      {!n.read && <span className="h-2 w-2 rounded-full bg-brand" />}
                      <span className="text-sm font-medium text-ink">{n.title}</span>
                      <Badge size="sm" tone={levelTone(n.level)}>{LEVEL_KEY[n.level] ? t(LEVEL_KEY[n.level]!) : n.level}</Badge>
                      <Badge size="sm" tone="neutral">{TYPE_KEY[n.type] ? t(TYPE_KEY[n.type]!) : n.type}</Badge>
                    </div>
                    {n.body && <p className="mt-1 whitespace-pre-line text-xs text-ink-secondary">{n.body}</p>}
                    <div className="mt-1.5 font-mono text-[11px] text-ink-muted tnum" title={formatDateTime(n.created_at, true)}>
                      {formatRelativeTime(n.created_at, locale)}
                    </div>
                  </div>
                )}
                <div className="flex shrink-0 items-center gap-1">
                  {!n.read && (
                    <Button size="iconSm" variant="ghost" title={t('notifications.markRead')} aria-label={t('notifications.markRead')} onClick={() => markReadMutation.mutate(n.id)}>
                      <Check className="h-3.5 w-3.5" />
                    </Button>
                  )}
                  <Button
                    size="iconSm"
                    variant="ghost"
                    title={t('common.delete')}
                    aria-label={t('notifications.deleteRow', { row: index + 1 })}
                    disabled={listUnavailable || deleteMutation.isPending || batchPending}
                    onClick={() => {
                      void confirm({
                        title: t('notifications.deleteOneTitle'),
                        description: t('notifications.deleteOneDesc'),
                        confirmLabel: t('common.delete'),
                        danger: true,
                      }).then(confirmed => { if (confirmed) deleteMutation.mutate(n.id); });
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-danger" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </DataSurface>
    </PageContainer>
  );
}
