import { memo, useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowUpRight, Bell, Check } from 'lucide-react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { Notification, PaginatedResponse } from '@/api/generated';
import { getUnreadNotificationCount, listNotifications, markAllNotificationsRead, markNotificationRead } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Button, Popover, PopoverContent, PopoverTrigger, Skeleton, Tooltip } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatDateTime, formatRelativeTime } from '@/lib/format';
import { useLiveInvalidation } from '@/lib/sse';
import { prefetchRoute } from './routeLoaders';

const COUNT_KEY = queryKeys.notifications.unreadCount;
const RECENT_KEY = queryKeys.notifications.recent;

const severityDotClass = (level: string) =>
  level === 'critical' || level === 'error' ? 'bg-danger' : level === 'warning' ? 'bg-warning' : 'bg-info';

export const NotificationsPopover = memo(function NotificationsPopover({
  onSseStatusChange,
}: { onSseStatusChange?: (connected: boolean) => void }) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [open, setOpen] = useState(false);

  const unreadQuery = useQuery({ queryKey: COUNT_KEY, queryFn: getUnreadNotificationCount, staleTime: 30_000 });
  const recentQuery = useQuery({ queryKey: RECENT_KEY, queryFn: () => listNotifications(1, 6, false), staleTime: 30_000, enabled: open });

  const sseConnected = useLiveInvalidation({
    topics: ['notifications'],
    refresh: () => { void qc.invalidateQueries({ queryKey: queryKeys.notifications.all }); },
    pollIntervalMs: 60_000,
  });
  useEffect(() => { onSseStatusChange?.(sseConnected); }, [sseConnected, onSseStatusChange]);

  const applyOptimistic = async (targetId?: string) => {
    await qc.cancelQueries({ queryKey: queryKeys.notifications.all });
    const prevCount = qc.getQueryData<{ count: number }>(COUNT_KEY);
    const prevRecent = qc.getQueryData<PaginatedResponse<Notification>>(RECENT_KEY);
    if (!targetId) qc.setQueryData(COUNT_KEY, { count: 0 });
    else if ((prevRecent?.data.some(n => n.id === targetId && !n.read) ?? true) && prevCount && prevCount.count > 0) {
      qc.setQueryData(COUNT_KEY, { count: prevCount.count - 1 });
    }
    if (prevRecent) {
      qc.setQueryData<PaginatedResponse<Notification>>(RECENT_KEY, {
        ...prevRecent,
        data: prevRecent.data.map(n => (!targetId || n.id === targetId ? { ...n, read: true } : n)),
      });
    }
    return { prevCount, prevRecent };
  };

  const rollback = (err: unknown, ctx?: { prevCount?: { count: number }; prevRecent?: PaginatedResponse<Notification> }) => {
    if (ctx?.prevCount !== undefined) qc.setQueryData(COUNT_KEY, ctx.prevCount);
    if (ctx?.prevRecent !== undefined) qc.setQueryData(RECENT_KEY, ctx.prevRecent);
    toast.error(getErrorMessage(err));
  };
  const invalidate = () => { void qc.invalidateQueries({ queryKey: queryKeys.notifications.all }); };

  const markOneMutation = useMutation({
    mutationFn: (id: string) => markNotificationRead(id),
    onMutate: id => applyOptimistic(id),
    onError: (err, _id, ctx) => rollback(err, ctx),
    onSettled: invalidate,
  });
  const markAllMutation = useMutation({
    mutationFn: markAllNotificationsRead,
    onMutate: () => applyOptimistic(),
    onError: (err, _vars, ctx) => rollback(err, ctx),
    onSettled: invalidate,
  });

  const prefetchRecent = () => {
    void qc.prefetchQuery({ queryKey: RECENT_KEY, queryFn: () => listNotifications(1, 6, false), staleTime: 30_000 });
    prefetchRoute('/notifications');
  };

  const unreadCount = unreadQuery.data?.count ?? 0;
  const items = recentQuery.data?.data ?? [];

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <Tooltip content={t('notifications.title')} side="bottom">
        <PopoverTrigger asChild>
          <Button
            variant="ghost" size="icon"
            aria-label={unreadCount > 0 ? `${t('nav.notifications')} (${unreadCount})` : t('nav.notifications')}
            onMouseEnter={prefetchRecent} onFocus={prefetchRecent} className="relative text-ink-secondary hover:text-ink"
          >
            <Bell className="h-4 w-4" />
            {unreadCount > 0 && (
              <span className="absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-danger px-1 text-[10px] font-semibold text-on-danger ring-2 ring-surface tnum">
                {unreadCount > 99 ? '99+' : unreadCount}
              </span>
            )}
          </Button>
        </PopoverTrigger>
      </Tooltip>
      <PopoverContent className="w-80 max-w-[calc(100vw-1rem)] p-0">
        <div className="flex items-center justify-between border-b border-border px-3.5 py-2.5">
          <span className="text-xs font-semibold text-ink">{t('notifications.title')}</span>
          {unreadCount > 0 && (
            <button type="button" disabled={markAllMutation.isPending} onClick={() => markAllMutation.mutate()} className="text-[11px] font-medium text-brand-ink hover:underline disabled:opacity-50">
              {t('notifications.markAllRead')}
            </button>
          )}
        </div>
        <div className="max-h-72 divide-y divide-border overflow-y-auto overscroll-contain">
          {recentQuery.isLoading ? (
            <div className="space-y-2.5 p-3.5"><Skeleton className="h-10 w-full" /><Skeleton className="h-10 w-full" /><Skeleton className="h-10 w-full" /></div>
          ) : recentQuery.isError ? (
            <div className="flex flex-col items-center justify-center gap-2 px-4 py-6 text-center text-xs text-danger-ink">
              <span>{getErrorMessage(recentQuery.error, t('common.loadFailed'))}</span>
              <button type="button" onClick={() => void recentQuery.refetch()} className="rounded-md border border-border bg-surface px-2.5 py-1 text-[11px] font-medium text-ink transition-colors hover:bg-surface-hover">
                {t('common.retry')}
              </button>
            </div>
          ) : items.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 px-4 py-8 text-center text-xs text-ink-muted">
              <Bell className="h-5 w-5 opacity-45" aria-hidden /><span>{t('common.empty')}</span>
            </div>
          ) : items.map(n => (
            <div key={n.id} className={cn('group relative flex items-stretch transition-colors hover:bg-surface-hover', !n.read && 'bg-brand-soft/35')}>
              <button
                type="button" onMouseEnter={() => prefetchRoute(n.link || '/notifications')}
                onClick={() => { setOpen(false); if (!n.read) markOneMutation.mutate(n.id); void navigate(n.link || '/notifications'); }}
                className="flex min-w-0 flex-1 flex-col gap-0.5 px-3.5 py-2.5 text-left"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="flex min-w-0 items-center gap-1.5">
                    <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', severityDotClass(n.level))} />
                    <span className="truncate text-xs font-medium text-ink" title={n.title}>{n.title}</span>
                  </span>
                  <span className="flex shrink-0 items-center gap-1">
                    {n.link && <ArrowUpRight className="h-3 w-3 text-ink-muted transition-colors group-hover:text-brand-ink" aria-hidden />}
                    {!n.read && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-brand group-hover:opacity-0" />}
                  </span>
                </div>
                {n.body && <p className="line-clamp-2 whitespace-pre-line text-[11px] text-ink-secondary">{n.body}</p>}
                <span className="text-[10px] text-ink-muted tnum" title={formatDateTime(n.created_at, true)}>{formatRelativeTime(n.created_at, locale)}</span>
              </button>
              {!n.read && (
                <button
                  type="button" title={t('notifications.markRead')} aria-label={t('notifications.markRead')}
                  onClick={e => { e.stopPropagation(); markOneMutation.mutate(n.id); }}
                  className="flex shrink-0 items-center px-2.5 text-ink-muted opacity-0 transition-opacity hover:text-brand-ink focus-visible:opacity-100 group-hover:opacity-100 [@media(hover:none)]:opacity-100"
                >
                  <Check className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
          ))}
        </div>
        <div className="border-t border-border bg-surface-muted/35 px-3.5 py-2 text-center">
          <button type="button" onClick={() => { setOpen(false); void navigate('/notifications'); }} className="text-xs font-medium text-brand-ink hover:underline">
            {t('common.viewAll')}
          </button>
        </div>
      </PopoverContent>
    </Popover>
  );
});
