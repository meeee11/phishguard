import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { BeaconPage } from './BeaconPage';

vi.mock('@/api/beacon', () => ({
  ...Object.fromEntries([
    'listListeners', 'createListener', 'updateListener', 'deleteListener', 'startListener', 'stopListener',
    'listVictims', 'getVictimActivitySummary', 'getListenerHostCounts', 'listVictimTagGroups', 'listVictimsByTag',
    'listVictimScreenshots', 'deleteVictim', 'deleteVictimsBatch', 'deleteAllVictims', 'revokeBeaconPayload',
  ].map(k => [k, vi.fn()])),
  downloadVictimsZip: vi.fn(() => Promise.resolve()), downloadVictimsByTagZip: vi.fn(() => Promise.resolve()),
  downloadTagGroupsCsv: vi.fn(() => Promise.resolve()), screenshotUrl: vi.fn(() => '/api/beacon/screenshots/p/shot.png'),
}));
vi.mock('@/api/infra', () => ({ listNetworkInterfaces: vi.fn(() => Promise.resolve([])), checkPortAvailable: vi.fn(() => Promise.resolve({ available: true, message: '' })) }));
vi.mock('@/api/system', () => ({ getAccessGuard: vi.fn(() => Promise.resolve({ enabled: false, stats: { c2_callback: 0 } })) }));

import * as beaconApi from '@/api/beacon';
import { checkPortAvailable } from '@/api/infra';

const NOW = 1_700_000_000_000;
const listener = { id: 'l-1', name: 'office-c2', bind_addr: '0.0.0.0', port: 9090, status: 'stopped', created_at: NOW - 9e6, updated_at: NOW - 6e4 };
const host = {
  id: 'v-1', listener_id: 'l-1', payload_id: 'aa1100000000000000000000000000ff', campaign_id: '', target_id: 't-1',
  hostname: 'WIN-TEST-01', username: 'alice', mac_address: '', internal_ips: '[08:00:27:aa:bb:cc] 10.0.0.5',
  public_ip: '203.0.113.9', os_version: 'Windows 11', uptime: '2 hours', screenshot_file: 'shot-1.png', screenshot_local: 'C:\\shot-1.png',
  socket_source_ip: '203.0.113.9', extra_data: '', first_seen_at: NOW - 12e4, last_seen_at: NOW - 3e4, created_at: NOW - 12e4, updated_at: NOW - 3e4,
};

describe('BeaconPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.spyOn(Date, 'now').mockReturnValue(NOW);
    vi.mocked(beaconApi.listListeners).mockResolvedValue({ data: [listener], total: 1, page: 1, page_size: 20 });
    vi.mocked(beaconApi.listVictims).mockResolvedValue({ data: [host], total: 1, page: 1, page_size: 20 });
    vi.mocked(beaconApi.listVictimTagGroups).mockResolvedValue({ data: [], total: 0, page: 1, page_size: 20 });
    vi.mocked(beaconApi.getVictimActivitySummary).mockResolvedValue({ active: 1, offline: 2, history: 3, last_seen_at: null });
    vi.mocked(beaconApi.getListenerHostCounts).mockResolvedValue({ 'l-1': 1 });
  });
  afterEach(() => vi.restoreAllMocks());

  it('renders listeners, victims, KPIs and starts/creates listeners', async () => {
    const user = userEvent.setup();
    vi.mocked(beaconApi.startListener).mockResolvedValue({ ...listener, status: 'running' });
    vi.mocked(beaconApi.createListener).mockResolvedValue({ ...listener, id: 'l-2' });
    renderWithProviders(<BeaconPage />, { routePath: '/beacon', initialEntries: ['/beacon'] });
    expect(await screen.findByRole('heading', { name: '反连管理' })).toBeInTheDocument();
    expect(await screen.findByText('WIN-TEST-01')).toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: /启动/ }));
    await waitFor(() => expect(beaconApi.startListener).toHaveBeenCalledWith('l-1'));
    await user.click(screen.getByRole('button', { name: /新建监听器/ }));
    await user.type(await screen.findByPlaceholderText(/办公网回连/), 'branch-c2');
    await user.click(screen.getByRole('button', { name: /检测端口/ }));
    await waitFor(() => expect(checkPortAvailable).toHaveBeenCalledWith('0.0.0.0', 9090));
    await user.click(screen.getByRole('button', { name: '新建' }));
    await waitFor(() => expect(beaconApi.createListener).toHaveBeenCalledWith({ name: 'branch-c2', bind_addr: '0.0.0.0', port: 9090 }));
  });

  it('switches filters/views, exports, and revokes credential in detail sheet', async () => {
    const user = userEvent.setup();
    vi.mocked(beaconApi.revokeBeaconPayload).mockResolvedValue({ status: 'revoked' });
    renderWithProviders(<BeaconPage />, { routePath: '/beacon', initialEntries: ['/beacon'] });
    await screen.findByText('WIN-TEST-01');
    await user.click(screen.getByRole('radio', { name: /离线/ }));
    await waitFor(() => expect(beaconApi.listVictims).toHaveBeenCalledWith(1, 20, '', '', 'offline', 'last_seen_at', 'desc'));
    await user.click(screen.getByRole('radio', { name: /表格/ }));
    await user.click(await screen.findByRole('checkbox', { name: /选择 WIN-TEST-01/ }));
    expect(await screen.findByRole('button', { name: /删除 1 条/ })).toBeInTheDocument();
    await user.click(screen.getByRole('radio', { name: /标签分组/ }));
    expect(screen.getByPlaceholderText(/搜索主机名/)).toBeInTheDocument();
    await user.click(screen.getByRole('radio', { name: /卡片/ }));
    await user.click(screen.getByRole('button', { name: /导出取证/ }));
    await waitFor(() => expect(beaconApi.downloadVictimsZip).toHaveBeenCalledWith('', '', 'offline'));
    await user.click(await screen.findByRole('button', { name: /详情/ }));
    await user.click(await screen.findByRole('button', { name: /吊销载荷凭证/ }));
    await user.click(await screen.findByRole('button', { name: '确认吊销' }));
    await waitFor(() => expect(beaconApi.revokeBeaconPayload).toHaveBeenCalledWith(host.payload_id));
  });
});
