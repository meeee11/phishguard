import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Notification } from '@/api/generated';
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { NotificationsPage } from './NotificationsPage';

const mockSysApi = vi.hoisted(() => ({
  listNotifications: vi.fn(),
  getNotificationStats: vi.fn(),
  getNotificationWebhooks: vi.fn(),
  markNotificationRead: vi.fn(),
  markAllNotificationsRead: vi.fn(),
  deleteNotification: vi.fn(),
  batchNotificationAction: vi.fn(),
  clearReadNotifications: vi.fn(),
  simulateNotification: vi.fn(),
}));

vi.mock('@/api/system', () => mockSysApi);

const unreadNotice: Notification = {
  id: 'n-1',
  type: 'credential_submitted',
  level: 'critical',
  title: '演练凭据提交告警',
  body: '目标 alice@example.com 提交了表单',
  link: '/campaigns/cmp-1',
  read: false,
  created_at: 1700000100000,
};

const readNotice: Notification = {
  id: 'n-2',
  type: 'campaign_completed',
  level: 'info',
  title: '演练已完成',
  body: 'Q4 演练全部投递完成',
  link: '',
  read: true,
  created_at: 1700000000000,
};

describe('NotificationsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockSysApi.getNotificationStats.mockResolvedValue({ total: 2, unread: 1, today: 2, abnormal: 1 });
    mockSysApi.getNotificationWebhooks.mockResolvedValue({
      feishu: { enabled: true, url: 'https://open.feishu.cn/hook/1' },
      wecom: { enabled: false, url: '' },
      dingtalk: { enabled: false, url: '' },
      webhook: { enabled: false, url: '' },
    });
    mockSysApi.listNotifications.mockResolvedValue({
      data: [unreadNotice, readNotice],
      total: 2,
      page: 1,
      page_size: 20,
    });
    mockSysApi.markNotificationRead.mockResolvedValue({ ok: true });
    mockSysApi.markAllNotificationsRead.mockResolvedValue({ ok: true });
    mockSysApi.batchNotificationAction.mockResolvedValue({ succeeded: 2, failed: 0, results: [] });
    mockSysApi.clearReadNotifications.mockResolvedValue({ deleted: 1 });
    mockSysApi.deleteNotification.mockResolvedValue({ deleted: true });
    mockSysApi.simulateNotification.mockResolvedValue({ ok: true });
  });

  it('lists notifications, filters unread only, marks read, batch deletes, and clears read', async () => {
    const user = userEvent.setup();
    renderWithProviders(<NotificationsPage />, { initialEntries: ['/notifications'], routePath: '/notifications' });

    expect(await screen.findByText('演练凭据提交告警')).toBeInTheDocument();
    expect(screen.getByText('演练已完成')).toBeInTheDocument();

    // Mark single unread notification as read
    await user.click(screen.getByRole('button', { name: zhCN['notifications.markRead'] }));
    await waitFor(() => {
      expect(mockSysApi.markNotificationRead).toHaveBeenCalledWith('n-1', expect.anything());
    });

    // Toggle unread-only filter
    await user.click(screen.getByRole('switch', { name: zhCN['notifications.unreadOnly'] }));
    await waitFor(() => {
      expect(mockSysApi.listNotifications).toHaveBeenLastCalledWith(1, 20, true, []);
    });
    // Toggle back to all
    await user.click(screen.getByRole('switch', { name: zhCN['notifications.unreadOnly'] }));
    await waitFor(() => {
      expect(mockSysApi.listNotifications).toHaveBeenLastCalledWith(1, 20, false, []);
    });

    // Select both rows and run batch delete
    await user.click(screen.getByRole('checkbox', { name: zhCN['common.selectAll'] }));
    await user.click(screen.getByRole('button', { name: zhCN['common.batchDelete'] }));
    await user.click(await screen.findByRole('button', { name: zhCN['common.delete'] }));
    await waitFor(() => {
      expect(mockSysApi.batchNotificationAction).toHaveBeenCalledWith('delete', ['n-1', 'n-2']);
    });

    // Clear read notifications with confirmation
    await user.click(screen.getByRole('button', { name: zhCN['notifications.clearRead'] }));
    expect(await screen.findByText(zhCN['notifications.clearReadConfirmTitle'])).toBeInTheDocument();
    const confirmBtns = screen.getAllByRole('button', { name: zhCN['notifications.clearRead'] });
    await user.click(confirmBtns[confirmBtns.length - 1]!);
    await waitFor(() => {
      expect(mockSysApi.clearReadNotifications).toHaveBeenCalledTimes(1);
    });
  });

  it('supports mark all read action', async () => {
    const user = userEvent.setup();
    renderWithProviders(<NotificationsPage />, { initialEntries: ['/notifications'], routePath: '/notifications' });

    expect(await screen.findByText('演练凭据提交告警')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: zhCN['notifications.markAllRead'] }));
    await waitFor(() => {
      expect(mockSysApi.markAllNotificationsRead).toHaveBeenCalledTimes(1);
    });
  });

  it('keeps linkless unread notifications non-clickable on body and toggles unread filter via StatCard', async () => {
    const user = userEvent.setup();
    const linklessUnread: Notification = {
      id: 'n-linkless', type: 'test', level: 'info', title: '无链接未读通知',
      body: '可自由选中复制的纯文本通知', link: '', read: false, created_at: Date.now() - 120_000,
    };
    mockSysApi.listNotifications.mockResolvedValue({
      data: [unreadNotice, linklessUnread], total: 2, page: 1, page_size: 20,
    });
    renderWithProviders(<NotificationsPage />, { initialEntries: ['/notifications'], routePath: '/notifications' });

    expect(await screen.findByText('无链接未读通知')).toBeInTheDocument();
    expect(screen.getByText(zhCN['notifications.viewLinked'])).toBeInTheDocument();

    // Clicking text of linkless unread notification should NOT mark it read
    await user.click(screen.getByText('可自由选中复制的纯文本通知'));
    expect(mockSysApi.markNotificationRead).not.toHaveBeenCalled();

    // Clicking Unread Alerts StatCard toggles unreadOnly
    await user.click(screen.getByRole('button', { name: new RegExp(zhCN['notifications.stat.unread']) }));
    await waitFor(() => {
      expect(mockSysApi.listNotifications).toHaveBeenLastCalledWith(1, 20, true, []);
    });
  });
});
