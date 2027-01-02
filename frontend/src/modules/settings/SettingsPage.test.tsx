import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { OperationsStatus } from '@/api/system';
import { renderWithProviders } from '@/test/renderWithProviders';
import { SettingsPage } from './SettingsPage';

const api = vi.hoisted(() => ({
  status: vi.fn<() => Promise<OperationsStatus>>(),
  write: vi.fn(() => { throw Error('Unexpected write'); }),
}));

vi.mock('@/api/system', () => ({
  getOperationsStatus: api.status,
  getHealthDetail: () => Promise.resolve({ status: 'ok', checks: {} }),
  getMetricsText: () => Promise.resolve(''),
  getRetentionPolicy: () => Promise.resolve({
    auto_cleanup: false, audit_log_days: 365, visit_log_days: 180, notification_days: 30,
  }),
  downloadDbBackup: api.write, vacuumDatabase: api.write,
  runRetentionNow: api.write, updateRetentionPolicy: api.write,
}));

const GB = 1024 ** 3;
const status: OperationsStatus = {
  status: 'ok', refreshed_at: '2026-02-02T06:18:32Z',
  application: {
    version: '2.16.0', commit: '6a413df', go_version: 'go1.25.0', os: 'windows', architecture: 'amd64',
    started_at: '2026-02-02T04:00:00Z', uptime_seconds: 8312,
  },
  database: { status: 'ok', allocated_bytes: 134217728 },
  storage: {
    status: 'ok', data_usage_bytes: 1.5 * GB, attachment_bytes: GB, screenshot_bytes: 214958080,
    disk_available_bytes: 65 * GB, disk_free_bytes: 65 * GB, disk_total_bytes: 500 * GB,
  },
  scheduler: {
    running: true, jobs_processed: 0, pending_jobs: 0, running_jobs: 0, failed_jobs: 0, pending_targets: 0,
    emails_sent: 0, emails_failed: 0, last_run_at: '2026-02-02T06:18:25Z',
  },
  entities: {
    campaigns: 0, email_templates: 0, smtp_accounts: 0, active_smtp: 0, site_services: 0,
    running_sites: 0, scenarios: 0, attachments: 0, beacon_listeners: 0, running_listeners: 0, hosts: 0,
  },
};

beforeEach(() => {
  vi.clearAllMocks();
  api.status.mockResolvedValue(status);
});

afterEach(() => {
  expect(api.write).not.toHaveBeenCalled();
});

describe('Settings overview', () => {
  it('separates disk capacity from directory size and displays service health once', async () => {
    renderWithProviders(<SettingsPage />);
    const meter = await screen.findByRole('meter', { name: '磁盘使用率' });
    expect(meter).toHaveAttribute('aria-valuenow', '87');
    expect(meter).toHaveAttribute('aria-valuetext', '87% · 已用 435 GB · 总容量 500 GB');
    expect(screen.getByText('1.5 GB')).toBeInTheDocument();
    expect(screen.getByText('健康')).toBeInTheDocument();
    expect(screen.getByText('更新于 14:18:32')).toBeInTheDocument();
  });

  it('shows reserved space and accepts a genuinely empty disk on refresh', async () => {
    api.status.mockResolvedValueOnce({ ...status, storage: { ...status.storage, disk_free_bytes: 70 * GB } });
    renderWithProviders(<SettingsPage />);
    expect(await screen.findByText('已用及预留 435 GB')).toBeInTheDocument();
    api.status.mockResolvedValueOnce({ ...status, storage: { ...status.storage, disk_available_bytes: 500 * GB, disk_free_bytes: 500 * GB } });
    fireEvent.click(screen.getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(screen.getByRole('meter')).toHaveAttribute('aria-valuenow', '0'));
    expect(screen.getByText('已用 0 B')).toBeInTheDocument();
  });

  it.each([{ status: 'unavailable' as const }, { disk_total_bytes: 0 }, { disk_available_bytes: 501 * GB }])(
    'does not report 0% when disk capacity is unknown or invalid (%j)', async override => {
      api.status.mockResolvedValue({ ...status, storage: { ...status.storage, ...override } });
      renderWithProviders(<SettingsPage />);
      await screen.findByRole('spinbutton', { name: '审计日志保留（天）' });
      expect(screen.queryByRole('meter')).toBeNull();
      expect(screen.queryByText(/磁盘可用/)).toBeNull();
      expect(screen.getAllByText('暂时无法获取磁盘用量').length).toBeGreaterThan(0);
    },
  );

  it('reports unavailable storage separately from empty files', async () => {
    api.status.mockResolvedValue({
      ...status, status: 'degraded',
      database: { status: 'unavailable', allocated_bytes: 0 },
      storage: { ...status.storage, status: 'unavailable', attachment_bytes: 0, screenshot_bytes: 0 },
    });
    renderWithProviders(<SettingsPage />);
    expect(await screen.findByText('SQLite 暂不可用')).toBeInTheDocument();
    expect(screen.getByText('降级')).toBeInTheDocument();
    expect(screen.queryByText('0 B')).toBeNull();
  });

  it('keeps the 6-tab navigation, sub-view switcher and query string in sync', async () => {
    const { router } = renderWithProviders(<SettingsPage />, { initialEntries: ['/settings?tab=unknown&source=test'] });
    const tabs = screen.getAllByRole('tab');
    expect(tabs).toHaveLength(6);
    expect(screen.getByRole('tab', { name: '运行与维护' })).toHaveAttribute('aria-selected', 'true');
    fireEvent.click(screen.getByRole('radio', { name: '健康与指标' }));
    await waitFor(() => expect(screen.getByRole('radio', { name: '健康与指标' })).toHaveAttribute('aria-checked', 'true'));
    expect(screen.getByRole('region', { name: '运行与维护' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: '运行与维护' })).toHaveAttribute('aria-selected', 'true');
    expect(router.state.location.search).toBe('?tab=health&source=test');
    expect(await screen.findByRole('button', { name: '重新检测' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('radio', { name: '运行概览' }));
    await screen.findByRole('meter');
    expect(screen.getByRole('tab', { name: '运行与维护' })).toHaveAttribute('aria-selected', 'true');
    expect(router.state.location.search).toBe('?tab=ops&source=test');
  });

  it('retains edits and the selected section when a navigation is cancelled', async () => {
    const { router } = renderWithProviders(<SettingsPage />, { initialEntries: ['/settings'] });
    const field = await screen.findByRole('spinbutton', { name: '审计日志保留（天）' });
    fireEvent.change(field, { target: { value: '150' } });
    fireEvent.click(screen.getByRole('radio', { name: '健康与指标' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: '取消' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(router.state.location.search).toBe('');
    expect(screen.getByRole('tab', { name: '运行与维护' })).toHaveAttribute('aria-selected', 'true');
    expect(field).toHaveValue(150);
    expect(screen.getByRole('button', { name: '立即执行清理' })).toBeDisabled();
  });
});
