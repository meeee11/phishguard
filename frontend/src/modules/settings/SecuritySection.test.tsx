import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { BanListsSection } from './BanListsSection';
import { NetworkGeoipSection } from './NetworkGeoipSection';
import { ProtectionRulesSection } from './ProtectionRulesSection';
import { SettingsPage } from './SettingsPage';

vi.mock('@/api/system', () => ({
  getAccessGuard: vi.fn(), updateAccessGuard: vi.fn(), addAccessGuardBan: vi.fn(), removeAccessGuardBan: vi.fn(),
  unbanAccessGuard: vi.fn(), getUaFilters: vi.fn(), updateUaFilters: vi.fn(),
  listBannedEmails: vi.fn(), addBannedEmail: vi.fn(), removeBannedEmail: vi.fn(),
  getTrustedProxies: vi.fn(), updateTrustedProxies: vi.fn(), getVhostPorts: vi.fn(),
  updateVhostPorts: vi.fn(), getConnectivityPolicySettings: vi.fn(), updateConnectivityPolicySettings: vi.fn(),
  getGeoipStatus: vi.fn(), startGeoipDownload: vi.fn(), uploadGeoipDatabase: vi.fn(), removeGeoipDatabase: vi.fn(),
  lookupGeoip: vi.fn(), getAcmeSettings: vi.fn(), updateAcmeSettings: vi.fn(), getMingwSettings: vi.fn(), updateMingwSettings: vi.fn(),
}));
vi.mock('@/api/builder', () => ({ checkMingw: vi.fn() }));

import { checkMingw } from '@/api/builder';
import {
  addAccessGuardBan, addBannedEmail, getAccessGuard, getAcmeSettings,
  getConnectivityPolicySettings, getGeoipStatus, getMingwSettings, getTrustedProxies,
  getUaFilters, getVhostPorts, listBannedEmails, removeAccessGuardBan, removeBannedEmail,
  unbanAccessGuard, updateAccessGuard, updateConnectivityPolicySettings, updateTrustedProxies,
} from '@/api/system';

describe('Security, Ban Lists, Network & SettingsPage smoke', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getAccessGuard).mockResolvedValue({
      config: {
        anon_visit_log: { record: true, ip: { enabled: true, max: 30, window_sec: 60, block_sec: 300 } },
        c2: { ip: { enabled: true, max: 60, window_sec: 60, block_sec: 600 }, payload: { enabled: false, max: 120, window_sec: 60, block_sec: 600 } },
        form_submit: { target: { enabled: true, max: 10, window_sec: 600, block_sec: 3600 }, ip: { enabled: true, max: 200, window_sec: 600, block_sec: 3600 } },
      },
      events: [
        {
          id: 'ev1', at: '2027-01-02T10:00:00Z', entry: 'form_submit', dimension: 'ip',
          rule: 'form_submit.ip', key: '198.51.100.7', hits: 201, until: '2027-01-02T11:00:00Z',
          manual: false, released: false, active: true,
        },
      ],
      stats: { c2_callback: 12, form_submit: 4, email_block: 3 },
      manual_bans: [
        { ip: '203.0.113.0/24', note: '外网扫描探测', permanent: true, created_at: '2027-01-02T09:00:00Z' },
      ],
    });
    vi.mocked(getUaFilters).mockResolvedValue({ rules: [] });
    vi.mocked(listBannedEmails).mockResolvedValue({
      data: [
        { email: 'dead@corp.test', source: 'auto', reason: '550 5.1.1 User unknown', hit_count: 2, last_hit_at: 1798880000000, created_at: 1798870000000 },
        { email: 'ceo@corp.test', source: 'manual', reason: '高管免测', hit_count: 1, last_hit_at: 1798881000000, created_at: 1798881000000 },
      ],
      total: 2, page: 1, page_size: 10,
      counts: { total: 2, auto: 1, manual: 1 },
      dropped: 3,
    });
    vi.mocked(addAccessGuardBan).mockResolvedValue({ ok: true });
    vi.mocked(removeAccessGuardBan).mockResolvedValue({ ok: true });
    vi.mocked(unbanAccessGuard).mockResolvedValue({ ok: true });
    vi.mocked(addBannedEmail).mockResolvedValue({
      email: 'vip@corp.test', source: 'manual', reason: '免测', hit_count: 1, last_hit_at: 1798882000000, created_at: 1798882000000,
    });
    vi.mocked(removeBannedEmail).mockResolvedValue(undefined);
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

  it('displays unified auto & manual IP/email bans and supports adding and unbanning', async () => {
    const user = userEvent.setup();
    renderWithProviders(<BanListsSection />, { initialEntries: ['/settings?tab=security'] });

    expect(await screen.findByText('198.51.100.7')).toBeInTheDocument();
    expect(screen.getByText('203.0.113.0/24')).toBeInTheDocument();
    expect(screen.getByText('外网扫描探测')).toBeInTheDocument();
    expect(screen.getByText('dead@corp.test')).toBeInTheDocument();
    expect(screen.getByText('ceo@corp.test')).toBeInTheDocument();
    expect(screen.getByText('高管免测')).toBeInTheDocument();

    // Add manual IP ban
    await user.type(screen.getByPlaceholderText('203.0.113.10 或 203.0.113.0/24'), '192.0.2.55');
    await user.type(screen.getByPlaceholderText('如：外网扫描探测 / 恶意刷表单'), '测试封禁');
    const addButtons = screen.getAllByRole('button', { name: '添加封禁' });
    await user.click(addButtons[0]!);
    await waitFor(() => expect(addAccessGuardBan).toHaveBeenCalledWith('192.0.2.55', '测试封禁', 24, false));

    // Add manual email ban
    await user.type(screen.getByPlaceholderText('ceo@company.com'), 'vip@corp.test');
    await user.type(screen.getByPlaceholderText('如：高管免测 / 离职员工 / 测试账号'), '免测');
    await user.click(addButtons[1]!);
    await waitFor(() => expect(addBannedEmail).toHaveBeenCalledWith('vip@corp.test', '免测'));

    // Unban an auto IP block via confirmation dialog
    const unbanBtns = screen.getAllByRole('button', { name: '解封' });
    await user.click(unbanBtns[0]!);
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: '解封' }));
    await waitFor(() => expect(unbanAccessGuard).toHaveBeenCalledWith('form_submit.ip', '198.51.100.7'));
  });

  it('toggles guard rule, shows change summary, supports discard and saved feedback, plus connectivity and toolchain tab routing', async () => {
    const user = userEvent.setup();
    renderWithProviders(<ProtectionRulesSection />, { initialEntries: ['/settings?tab=filtering'] });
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
