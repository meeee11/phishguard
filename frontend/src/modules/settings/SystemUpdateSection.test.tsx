import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SystemUpdateStaged, SystemUpdateStatus } from '@/api/system';
import { renderWithProviders } from '@/test/renderWithProviders';
import { SystemUpdateSection } from './SystemUpdateSection';

const mockApi = vi.hoisted(() => ({
  getSystemUpdateStatus: vi.fn<() => Promise<SystemUpdateStatus>>(),
  saveSystemUpdateConfig: vi.fn(),
  checkSystemUpdateOnline: vi.fn(),
  stageSystemUpdatePackage: vi.fn(),
  discardSystemUpdateStage: vi.fn(),
  applySystemUpdate: vi.fn(),
}));

vi.mock('@/api/system', () => mockApi);

const baseStatus: SystemUpdateStatus = {
  current: {
    version: 'v2.16.0',
    short_commit: 'de60e54',
    go_version: 'go1.25.0',
    os: 'windows',
    arch: 'amd64',
  },
  started_at: '2026-12-20T01:00:00Z',
  executable_path: 'D:\\deploy\\phishguard.exe',
  can_self_update: true,
  public_key_configured: true,
  public_key_source: 'setting',
  public_key_fingerprint: 'abcdef0123456789',
  public_key_editable: true,
  public_key: 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=',
  manifest_url: 'https://mirror.internal/manifest.json',
  staged: null,
  backups: [
    { name: 'pre-update-v2.15.0-20261219-120000.db', size_bytes: 204800, created_at: '2026-12-19T12:00:00Z' },
  ],
  last_update: null,
};

const stagedSample: SystemUpdateStaged = {
  stage_id: 'stg-123',
  filename: 'phishguard-v2.17.0-windows-amd64.pgupdate',
  uploaded_at: '2026-12-20T02:00:00Z',
  expires_at: '2026-12-20T02:30:00Z',
  manifest: {
    schema: 1,
    version: 'v2.17.0',
    os: 'windows',
    arch: 'amd64',
    binary_size: 30_000_000,
    binary_sha256: 'a'.repeat(64),
    notes: 'Added offline signed update support',
  },
  version_relation: 'upgrade',
  signature_valid: true,
  checksum_valid: true,
  preflight: {
    running_campaigns: 1,
    running_sites: 2,
    running_listeners: 0,
    disk_available_bytes: 20 * 1024 ** 3,
    executable_writable: true,
  },
};

describe('SystemUpdateSection', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockApi.getSystemUpdateStatus.mockResolvedValue(baseStatus);
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('displays build overview, checks online manifest, and lists automatic backups', async () => {
    mockApi.checkSystemUpdateOnline.mockResolvedValue({
      current_version: 'v2.16.0',
      latest_version: 'v2.17.0',
      update_available: true,
      version_relation: 'upgrade',
      signature_valid: true,
      manifest: stagedSample.manifest,
      download_url: 'https://mirror.internal/phishguard-v2.17.0.pgupdate',
      checked_at: '2026-12-20T02:05:00Z',
    });

    renderWithProviders(<SystemUpdateSection />);

    expect(await screen.findByText('v2.16.0')).toBeInTheDocument();
    expect(screen.getByText('windows/amd64')).toBeInTheDocument();
    expect(screen.getByText('支持原子替换')).toBeInTheDocument();
    expect(screen.getByText('pre-update-v2.15.0-20261219-120000.db')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '检查在线更新' }));
    expect(await screen.findByText('发现新版本 v2.17.0（当前 v2.16.0）')).toBeInTheDocument();
    expect(screen.getByText('清单签名已验证')).toBeInTheDocument();
    expect(screen.getByText('Added offline signed update support')).toBeInTheDocument();
    expect(screen.getByText('28.6 MB')).toBeInTheDocument();
  });

  it('shows staged verification checks, requires admin password, and triggers apply + restart tracking', async () => {
    mockApi.getSystemUpdateStatus.mockResolvedValue({ ...baseStatus, staged: stagedSample });
    mockApi.applySystemUpdate.mockResolvedValue({
      accepted: true,
      from_version: 'v2.16.0',
      to_version: 'v2.17.0',
      backup_file: 'pre-update-v2.16.0-20261220-020500.db',
      restarting: true,
      record: { from_version: 'v2.16.0', to_version: 'v2.17.0', applied_at: '2026-12-20T02:05:00Z' },
    });

    renderWithProviders(<SystemUpdateSection />);

    expect(await screen.findByText('v2.17.0')).toBeInTheDocument();
    expect(screen.getByText('Ed25519 签名有效')).toBeInTheDocument();
    expect(screen.getByText('SHA-256 一致')).toBeInTheDocument();
    expect(screen.getByText(/进行中演练 1 个/)).toBeInTheDocument();

    const applyBtn = screen.getByRole('button', { name: '自动备份并立即升级' });
    expect(applyBtn).toBeDisabled();

    fireEvent.change(screen.getByPlaceholderText('输入当前登录密码以授权替换程序'), {
      target: { value: 'super-secret-pass' },
    });
    expect(applyBtn).toBeEnabled();

    fireEvent.click(applyBtn);
    await waitFor(() => {
      expect(mockApi.applySystemUpdate).toHaveBeenCalledWith({
        stage_id: 'stg-123',
        current_password: 'super-secret-pass',
        allow_downgrade: false,
      });
    });

    expect(await screen.findByText('新版本已就位，正在平滑重启服务…')).toBeInTheDocument();
    expect(screen.getByText(/pre-update-v2\.16\.0-20261220-020500\.db/)).toBeInTheDocument();
  });

  it('polls update status across 1s elapsed ticks without starvation and blocks unsafe download URLs', async () => {
    mockApi.checkSystemUpdateOnline.mockResolvedValue({
      current_version: 'v2.16.0',
      latest_version: 'v2.17.0',
      update_available: true,
      version_relation: 'upgrade',
      signature_valid: true,
      manifest: stagedSample.manifest,
      download_url: 'javascript:alert(1)',
      checked_at: '2026-12-20T02:05:00Z',
    });

    const { unmount } = renderWithProviders(<SystemUpdateSection />);
    expect(await screen.findByText('v2.16.0')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '检查在线更新' }));
    expect(await screen.findByText('发现新版本 v2.17.0（当前 v2.16.0）')).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: /下载离线更新包/ })).not.toBeInTheDocument();
    unmount();

    // Verify restart polling fires across elapsed-second ticks and transitions to recovered.
    mockApi.getSystemUpdateStatus
      .mockResolvedValueOnce({ ...baseStatus, staged: stagedSample })
      .mockRejectedValueOnce(new Error('restarting'))
      .mockResolvedValueOnce({
        ...baseStatus,
        current: { ...baseStatus.current, version: 'v2.17.0' },
        started_at: '2026-12-20T02:06:00Z',
      });
    mockApi.applySystemUpdate.mockResolvedValue({
      accepted: true,
      from_version: 'v2.16.0',
      to_version: 'v2.17.0',
      backup_file: 'pre-update-v2.16.0.db',
      restarting: true,
      record: { from_version: 'v2.16.0', to_version: 'v2.17.0', applied_at: '2026-12-20T02:05:00Z' },
    });

    renderWithProviders(<SystemUpdateSection />);
    expect(await screen.findByText('v2.17.0')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('输入当前登录密码以授权替换程序'), {
      target: { value: 'super-secret-pass' },
    });

    vi.useFakeTimers({ shouldAdvanceTime: false });
    fireEvent.click(screen.getByRole('button', { name: '自动备份并立即升级' }));
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(screen.getByText('新版本已就位，正在平滑重启服务…')).toBeInTheDocument();

    // Advance 3.5s (spanning three 1s elapsed ticks and two 1.5s poll intervals)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3500);
    });
    expect(mockApi.getSystemUpdateStatus.mock.calls.length).toBeGreaterThanOrEqual(3);
    expect(screen.getByText(/已成功升级至 v2\.17\.0/)).toBeInTheDocument();
  });

  it('requires current_password when modifying the release public key and waits for started_at change on same-version restart', async () => {
    mockApi.saveSystemUpdateConfig.mockResolvedValue({ ...baseStatus, public_key: 'BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=' });
    const { unmount } = renderWithProviders(<SystemUpdateSection />);
    expect(await screen.findByText('v2.16.0')).toBeInTheDocument();

    const keyInput = screen.getByDisplayValue(baseStatus.public_key ?? '');
    fireEvent.change(keyInput, { target: { value: 'BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=' } });

    const saveBtn = screen.getByRole('button', { name: '保存' });
    expect(saveBtn).toBeDisabled();

    const pwInput = screen.getByPlaceholderText('输入当前登录密码以授权替换程序');
    fireEvent.change(pwInput, { target: { value: 'admin-pw-123' } });
    expect(saveBtn).toBeEnabled();
    fireEvent.click(saveBtn);
    await waitFor(() => {
      expect(mockApi.saveSystemUpdateConfig).toHaveBeenCalledWith({
        public_key: 'BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=',
        manifest_url: baseStatus.manifest_url,
        current_password: 'admin-pw-123',
      });
    });
    unmount();

    // Same-version reinstall: old process still answering with same started_at must NOT be treated as recovered.
    const sameVerStaged: SystemUpdateStaged = {
      ...stagedSample,
      manifest: { ...stagedSample.manifest, version: 'v2.16.0' },
      version_relation: 'same',
    };
    mockApi.getSystemUpdateStatus
      .mockResolvedValueOnce({ ...baseStatus, staged: sameVerStaged })
      .mockResolvedValueOnce({ ...baseStatus, staged: null, started_at: baseStatus.started_at })
      .mockResolvedValueOnce({ ...baseStatus, staged: null, started_at: '2026-12-20T02:10:00Z' });
    mockApi.applySystemUpdate.mockResolvedValue({
      accepted: true,
      from_version: 'v2.16.0',
      to_version: 'v2.16.0',
      backup_file: 'pre-update-v2.16.0.db',
      restarting: true,
      record: { from_version: 'v2.16.0', to_version: 'v2.16.0', applied_at: '2026-12-20T02:05:00Z' },
    });

    renderWithProviders(<SystemUpdateSection />);
    expect(await screen.findByText('Ed25519 签名有效')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('输入当前登录密码以授权替换程序'), {
      target: { value: 'super-secret-pass' },
    });
    fireEvent.click(screen.getByRole('checkbox'));

    vi.useFakeTimers({ shouldAdvanceTime: false });
    fireEvent.click(screen.getByRole('button', { name: '自动备份并立即升级' }));
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    // After first poll (same started_at), must STILL be restarting, NOT recovered.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1600);
    });
    expect(screen.getByText('新版本已就位，正在平滑重启服务…')).toBeInTheDocument();
    expect(screen.queryByText(/已成功升级至/)).not.toBeInTheDocument();

    // After second poll (new started_at), transitions to recovered and schedules auto-reload.
    const reloadSpy = vi.fn();
    const origLocation = window.location;
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { ...origLocation, reload: reloadSpy },
    });
    try {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1600);
      });
      expect(screen.getByText(/已成功升级至 v2\.16\.0/)).toBeInTheDocument();
      expect(screen.getByRole('button', { name: '立即刷新页面' })).toBeInTheDocument();

      await act(async () => {
        await vi.advanceTimersByTimeAsync(1600);
      });
      expect(reloadSpy).toHaveBeenCalledTimes(1);
    } finally {
      Object.defineProperty(window, 'location', { configurable: true, value: origLocation });
    }
  });
});
