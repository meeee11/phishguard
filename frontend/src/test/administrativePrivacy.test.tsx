import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AppErrorBoundary } from '@/app/ErrorBoundary';
import { NotificationsPage } from '@/modules/notifications/NotificationsPage';
import { OpsMaintenanceCard } from '@/modules/settings/OpsMaintenanceCard';
import { renderWithProviders } from './renderWithProviders';

const fixtures = vi.hoisted(() => ({
  list: vi.fn(),
  stats: vi.fn(),
  policy: vi.fn(),
  write: vi.fn(() => { throw new Error('Unexpected write'); }),
  network: vi.fn(() => { throw new Error('Unexpected network request'); }),
}));

vi.mock('@/api/system', () => ({
  getRetentionPolicy: fixtures.policy,
  listNotifications: fixtures.list,
  getNotificationStats: fixtures.stats,
  getNotificationWebhooks: () => Promise.resolve({}),
  downloadDbBackup: fixtures.write,
  runRetentionNow: fixtures.write,
  updateRetentionPolicy: fixtures.write,
  vacuumDatabase: fixtures.write,
  markAllNotificationsRead: fixtures.write,
  markNotificationRead: fixtures.write,
  simulateNotification: fixtures.write,
  clearReadNotifications: fixtures.write,
  batchNotificationAction: fixtures.write,
  deleteNotification: fixtures.write,
}));

const notices = [1, 2, 3].map(i => ({
  id: String(i),
  title: `办公室开放时间调整 ${i}`,
  body: '阅览室将在午休时段临时关闭。'.repeat(12),
  read: i !== 2,
  type: 'test',
  level: 'info',
  created_at: 1700000000000 + i,
}));
const saved = { auto_cleanup: false, audit_log_days: 120, visit_log_days: 90, event_archive_days: 40, notification_days: 15 };
const empty = { data: [], total: 0, page: 1, page_size: 20 };
const button = (name: string) => screen.getByRole('button', { name });
const auditField = () => screen.findByRole('spinbutton', { name: '审计日志保留（天）' });

beforeEach(() => {
  vi.resetAllMocks();
  vi.stubGlobal('fetch', fixtures.network);
  fixtures.stats.mockResolvedValue({ total: 0, unread: 0, today: 0, abnormal: 0 });
  fixtures.list.mockResolvedValue(empty);
  fixtures.policy.mockResolvedValue(saved);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  expect(fixtures.write).not.toHaveBeenCalled();
  expect(fixtures.network).not.toHaveBeenCalled();
});

describe('Notification deletion safeguards', () => {
  it('does not offer bulk changes while totals are unknown', async () => {
    fixtures.stats.mockReturnValue(new Promise(() => {}));
    renderWithProviders(<NotificationsPage />);
    await screen.findByText('暂无通知记录');
    expect(button('清空已读')).toBeDisabled();
    expect(button('全部标为已读')).toBeDisabled();
  });

  it('keeps failure distinct from an empty inbox and hides private exception text', async () => {
    fixtures.list.mockRejectedValueOnce(new Error('room@example.invalid'));
    renderWithProviders(<NotificationsPage />);
    expect(await screen.findByRole('alert')).toHaveTextContent('数据加载失败');
    expect(screen.queryByText(/room@example/)).toBeNull();
    expect(screen.queryByText('暂无通知记录')).toBeNull();
    fireEvent.click(button('重试'));
    expect(await screen.findByText('暂无通知记录')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('distinguishes the selected rows and defaults to cancel before deleting a notice', async () => {
    fixtures.list.mockResolvedValue({ ...empty, data: notices, total: notices.length });
    fixtures.stats.mockResolvedValue({ total: 3, unread: 1, today: 1, abnormal: 0 });
    renderWithProviders(<NotificationsPage />);
    await screen.findByText('办公室开放时间调整 2');
    expect(screen.getAllByText(notices[0]!.body)).toHaveLength(3);
    for (const i of [1, 2, 3]) {
      expect(screen.getByRole('checkbox', { name: `选择第 ${i} 条通知` })).toBeInTheDocument();
    }
    fireEvent.click(button('删除第 2 条通知'));
    const modal = await screen.findByRole('dialog');
    const cancel = within(modal).getByRole('button', { name: '取消' });
    await waitFor(() => expect(cancel).toHaveFocus());
    fireEvent.click(cancel);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByText('办公室开放时间调整 2')).toBeInTheDocument();
  });
});

describe('Data retention safeguards', () => {
  it.each(['', '2', '3700', '10.9'])('does not silently change an invalid value %j', async raw => {
    renderWithProviders(<OpsMaintenanceCard />);
    const field = await auditField();
    fireEvent.change(field, { target: { value: raw } });
    fireEvent.blur(field);
    expect(field).toHaveValue(raw === '' ? null : Number(raw));
    expect(field).toHaveAttribute('aria-invalid', 'true');
    expect(field).toHaveAccessibleDescription('请输入 7 至 3650 之间的整数天数。');
    expect(button('保存')).toBeDisabled();
    expect(button('立即执行清理')).toBeDisabled();
    fireEvent.click(button('还原未保存的更改'));
    expect(field).toHaveValue(120);
    expect(screen.queryByRole('alert')).toBeNull();
    expect(button('保存')).toBeDisabled();
  });

  it('prevents cleanup when the user is looking at unsaved values', async () => {
    renderWithProviders(<OpsMaintenanceCard />);
    await auditField();
    expect(screen.getAllByRole('spinbutton')).toHaveLength(4);
    expect(screen.queryAllByRole('spinbutton', { name: '' })).toHaveLength(0);
    const field = screen.getByRole('spinbutton', { name: '站内通知保留（天）' });
    fireEvent.change(field, { target: { value: '366' } });
    expect(field).toHaveAccessibleDescription('请输入 1 至 365 之间的整数天数。');
    fireEvent.change(field, { target: { value: '25' } });
    expect(button('保存')).toBeEnabled();
    expect(button('立即执行清理')).toBeDisabled();
  });

  it('blocks cleanup until the policy is available and focuses cancel by default', async () => {
    fixtures.policy.mockRejectedValueOnce(new Error('offline'));
    renderWithProviders(<OpsMaintenanceCard />);
    await screen.findByRole('alert');
    expect(button('立即执行清理')).toBeDisabled();
    fireEvent.click(button('重试'));
    expect(await auditField()).toHaveValue(120);
    fireEvent.click(button('立即执行清理'));
    const modal = await screen.findByRole('dialog');
    expect(modal).toHaveTextContent('无法从本页面恢复');
    const cancel = within(modal).getByRole('button', { name: '取消' });
    await waitFor(() => expect(cancel).toHaveFocus());
    fireEvent.click(cancel);
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });
});

describe('Private error details', () => {
  it.each(['Meeting room@example.invalid', 'Loading chunk demo failed'])(
    'does not echo %s into the error screen',
    async message => {
      vi.spyOn(console, 'error').mockImplementation(() => {});
      function BrokenView(): never {
        throw new Error(message);
      }
      renderWithProviders(<AppErrorBoundary><BrokenView /></AppErrorBoundary>);
      expect(await screen.findByText('页面出现异常')).toBeInTheDocument();
      expect(screen.queryByText(message)).toBeNull();
      expect(button('刷新页面')).toBeEnabled();
      if (message.includes('chunk')) expect(screen.getByText(/前端资源可能/)).toBeInTheDocument();
    },
  );
});
