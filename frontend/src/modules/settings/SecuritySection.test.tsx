import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { NetworkGeoipSection } from './NetworkGeoipSection';
import { SecuritySection } from './SecuritySection';
import { SettingsPage } from './SettingsPage';
vi.mock('@/api/system', () => ({
  getAccessGuard: vi.fn(), updateAccessGuard: vi.fn(), addAccessGuardBan: vi.fn(), removeAccessGuardBan: vi.fn(),
  unbanAccessGuard: vi.fn(), getTrustedProxies: vi.fn(), updateTrustedProxies: vi.fn(), getVhostPorts: vi.fn(),
  updateVhostPorts: vi.fn(), getConnectivityPolicySettings: vi.fn(), updateConnectivityPolicySettings: vi.fn(),
  getGeoipStatus: vi.fn(), startGeoipDownload: vi.fn(), uploadGeoipDatabase: vi.fn(), removeGeoipDatabase: vi.fn(),
  lookupGeoip: vi.fn(), getAcmeSettings: vi.fn(), updateAcmeSettings: vi.fn(), getMingwSettings: vi.fn(), updateMingwSettings: vi.fn(),
}));
vi.mock('@/api/builder', () => ({ checkMingw: vi.fn() }));
import { checkMingw } from '@/api/builder';
import { getAccessGuard, getAcmeSettings, getConnectivityPolicySettings, getGeoipStatus, getMingwSettings, getTrustedProxies, getVhostPorts, updateAccessGuard, updateConnectivityPolicySettings, updateTrustedProxies } from '@/api/system';

describe('Security, Network & SettingsPage smoke', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getAccessGuard).mockResolvedValue({
      config: {
        anon_visit_log: { record: true, ip: { enabled: true, max: 30, window_sec: 60, block_sec: 300 } },
        c2: { ip: { enabled: true, max: 60, window_sec: 60, block_sec: 600 }, payload: { enabled: false, max: 120, window_sec: 60, block_sec: 600 } },
        form_submit: { target: { enabled: true, max: 10, window_sec: 600, block_sec: 3600 }, ip: { enabled: true, max: 200, window_sec: 600, block_sec: 3600 } },
      },
      events: [], stats: { c2_dropped_total: 12 }, manual_bans: [],
    });
    vi.mocked(updateAccessGuard).mockImplementation(cfg => Promise.resolve(cfg));
    vi.mocked(getTrustedProxies).mockResolvedValue({ spec: '' });
    vi.mocked(updateTrustedProxies).mockImplementation(spec => Promise.resolve({ spec }));
    vi.mocked(getVhostPorts).mockResolvedValue({ http_port: 80, tls_port: 443 });
    vi.mocked(getConnectivityPolicySettings).mockResolvedValue({ allow_private_targets: true });
    vi.mocked(updateConnectivityPolicySettings).mockImplementation(allow => Promise.resolve({ allow_private_targets: allow }));
    vi.mocked(getGeoipStatus).mockResolvedValue({ installed: false, v4: { installed: false, ip_version: 4 }, v6: { installed: false, ip_version: 6 }, presets: [], intranet_zones: [], downloading: false });
    vi.mocked(getAcmeSettings).mockResolvedValue({ enabled: false, email: '' });
    vi.mocked(getMingwSettings).mockResolvedValue({ x64: '', x86: '' });
    vi.mocked(checkMingw).mockResolvedValue({ ok: true, compiler: 'x86_64-w64-mingw32-g++', error: '' });
  });

  it('toggles guard rule, shows change summary, supports discard and saved feedback, plus connectivity and toolchain tab routing', async () => {
    const user = userEvent.setup();
    renderWithProviders(<SecuritySection />, { initialEntries: ['/settings?tab=security'] });
    const c2Switch = await screen.findByRole('switch', { name: 'C2 按载荷限流 启用' });
    const savePolicyBtn = screen.getByRole('button', { name: '保存防护策略' });
    expect(savePolicyBtn).toBeDisabled();
    await user.click(c2Switch);
    expect(savePolicyBtn).toBeEnabled();
    expect(screen.getByText('C2 按载荷限流: 关闭 → 开启')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '放弃修改' }));
    expect(savePolicyBtn).toBeDisabled();
    expect(screen.queryByText('C2 按载荷限流: 关闭 → 开启')).toBeNull();
    await user.click(c2Switch);
    await user.click(savePolicyBtn);
    await waitFor(() => expect(vi.mocked(updateAccessGuard).mock.calls[0]?.[0]?.c2.payload.enabled).toBe(true));
    expect(await screen.findByText('刚刚已保存')).toBeInTheDocument();
    renderWithProviders(<NetworkGeoipSection />, { initialEntries: ['/settings?tab=network'] });
    await user.click(await screen.findByRole('switch', { name: '允许探测内网/环回地址' }));
    await waitFor(() => expect(updateConnectivityPolicySettings).toHaveBeenCalledWith(false));
    renderWithProviders(<SettingsPage />, { initialEntries: ['/settings?tab=toolchain'] });
    expect(await screen.findByText('MinGW C++ 编译器路径')).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: '网络与工具链' })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('radio', { name: '证书与编译' })).toHaveAttribute('aria-checked', 'true');
  });

  it('enables saving Trusted Proxies when initial server spec is empty', async () => {
    const user = userEvent.setup();
    renderWithProviders(<NetworkGeoipSection />, { initialEntries: ['/settings?tab=network'] });
    const proxyBox = await screen.findByPlaceholderText('127.0.0.1, 10.0.0.0/8, 172.16.0.0/12');
    await user.type(proxyBox, '10.0.0.0/8');
    const saveBtns = screen.getAllByRole('button', { name: '保存配置' });
    const proxySaveBtn = saveBtns[saveBtns.length - 1]!;
    expect(proxySaveBtn).toBeEnabled();
    await user.click(proxySaveBtn);
    await waitFor(() => expect(updateTrustedProxies).toHaveBeenCalledWith('10.0.0.0/8'));
  });
});
