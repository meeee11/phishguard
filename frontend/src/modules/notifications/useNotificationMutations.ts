import { useMutation, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { Notification, NotificationStats, PaginatedResponse } from '@/api/generated';
import { queryKeys } from '@/api/queryKeys';
import {
  clearReadNotifications, deleteNotification, markAllNotificationsRead, markNotificationRead,
} from '@/api/system';
import { useT } from '@/i18n';

interface NotificationCacheSnapshot {
  prevLists: ReadonlyArray<readonly [readonly unknown[], PaginatedResponse<Notification> | undefined]>;
  prevRecent?: PaginatedResponse<Notification>;
  prevStats?: NotificationStats;
  prevCount?: { count: number };
}

interface UseNotificationMutationsOptions {
  /** When true, optimistic mark-read removes the item from unread-only paginated lists. */
  unreadOnly?: boolean;
  /** Optional current page rows so optimistic delete knows whether the deleted item was unread. */
  rows?: readonly Notification[];
  /** Show a success toast after mark-all-read succeeds (default: false). */
  toastOnMarkAll?: boolean;
}

/**
 * Shared optimistic mutation suite for notification read/delete/clear actions across
 * NotificationsPage, NotificationsPopover, and CommandMenu.
 */
export function useNotificationMutations(options: UseNotificationMutationsOptions = {}) {
  const { unreadOnly = false, rows, toastOnMarkAll = false } = options;
  const { t } = useT();
  const qc = useQueryClient();

  const invalidate = () => { void qc.invalidateQueries({ queryKey: queryKeys.notifications.all }); };

  const snapshot = async (): Promise<NotificationCacheSnapshot> => {
    await qc.cancelQueries({ queryKey: queryKeys.notifications.all });
    return {
      prevLists: qc.getQueriesData<PaginatedResponse<Notification>>({ queryKey: queryKeys.notifications.listAll }),
      prevRecent: qc.getQueryData<PaginatedResponse<Notification>>(queryKeys.notifications.recent),
      prevStats: qc.getQueryData<NotificationStats>(queryKeys.notifications.stats),
      prevCount: qc.getQueryData<{ count: number }>(queryKeys.notifications.unreadCount),
    };
  };

  const rollback = (err: unknown, ctx?: NotificationCacheSnapshot) => {
    for (const [k, d] of ctx?.prevLists ?? []) qc.setQueryData(k, d);
    if (ctx?.prevRecent !== undefined) qc.setQueryData(queryKeys.notifications.recent, ctx.prevRecent);
    if (ctx?.prevStats !== undefined) qc.setQueryData(queryKeys.notifications.stats, ctx.prevStats);
    if (ctx?.prevCount !== undefined) qc.setQueryData(queryKeys.notifications.unreadCount, ctx.prevCount);
    toast.error(getErrorMessage(err));
  };

  const patchLists = (fn: (o: PaginatedResponse<Notification>) => PaginatedResponse<Notification>) => {
    qc.setQueriesData<PaginatedResponse<Notification>>(
      { queryKey: queryKeys.notifications.listAll },
      o => (o && Array.isArray(o.data) ? fn(o) : o),
    );
  };

  const markReadMutation = useMutation({
    mutationFn: (id: string) => markNotificationRead(id),
    onMutate: async (id: string) => {
      const ctx = await snapshot();
      patchLists(o => ({
        ...o,
        data: unreadOnly ? o.data.filter(i => i.id !== id) : o.data.map(i => (i.id === id ? { ...i, read: true } : i)),
      }));
      if (ctx.prevRecent) {
        qc.setQueryData<PaginatedResponse<Notification>>(queryKeys.notifications.recent, {
          ...ctx.prevRecent,
          data: ctx.prevRecent.data.map(n => (n.id === id ? { ...n, read: true } : n)),
        });
      }
      const isUnreadInRecent = ctx.prevRecent?.data.some(n => n.id === id && !n.read) ?? true;
      if (ctx.prevStats && ctx.prevStats.unread > 0) {
        qc.setQueryData(queryKeys.notifications.stats, { ...ctx.prevStats, unread: ctx.prevStats.unread - 1 });
      }
      if (isUnreadInRecent && ctx.prevCount && ctx.prevCount.count > 0) {
        qc.setQueryData(queryKeys.notifications.unreadCount, { count: ctx.prevCount.count - 1 });
      }
      return ctx;
    },
    onError: (err, _id, ctx) => rollback(err, ctx),
    onSettled: invalidate,
  });

  const markAllMutation = useMutation({
    mutationFn: () => markAllNotificationsRead(),
    onMutate: async () => {
      const ctx = await snapshot();
      patchLists(o => ({ ...o, data: unreadOnly ? [] : o.data.map(i => ({ ...i, read: true })) }));
      if (ctx.prevRecent) {
        qc.setQueryData<PaginatedResponse<Notification>>(queryKeys.notifications.recent, {
          ...ctx.prevRecent,
          data: ctx.prevRecent.data.map(n => ({ ...n, read: true })),
        });
      }
      if (ctx.prevStats) qc.setQueryData(queryKeys.notifications.stats, { ...ctx.prevStats, unread: 0 });
      qc.setQueryData(queryKeys.notifications.unreadCount, { count: 0 });
      return ctx;
    },
    onSuccess: () => { if (toastOnMarkAll) toast.success(t('notifications.markedAllToast')); },
    onError: (err, _v, ctx) => rollback(err, ctx),
    onSettled: invalidate,
  });

  const deleteMutation = useMutation({
    mutationFn: (id: string) => deleteNotification(id),
    onMutate: async (id: string) => {
      const ctx = await snapshot();
      const target = rows?.find(r => r.id === id);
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
    mutationFn: () => clearReadNotifications(),
    onSuccess: res => {
      toast.success(t('notifications.clearedReadToast', { count: res.deleted }));
      invalidate();
    },
    onError: err => toast.error(getErrorMessage(err)),
  });

  return { markReadMutation, markAllMutation, deleteMutation, clearReadMutation, invalidate };
}
