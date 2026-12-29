import { describe, expect, it, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { ConfirmProvider } from '@/design-system';
import { I18nProvider } from '@/i18n';
import { BeaconPage } from './BeaconPage';

const mocks = vi.hoisted(() => ({
  listListeners: vi.fn(),
  listHosts: vi.fn(),
  getHost: vi.fn(),
  listRuns: vi.fn(),
  getRun: vi.fn(),
  deleteHost: vi.fn(),
  revokeBeaconPayload: vi.fn(),
  getEvidenceQuota: vi.fn(),
  pinEvidence: vi.fn(),
  mergeHost: vi.fn(),
}));

vi.mock('@/api/beacon', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/beacon')>();
  return {
    ...actual,
    listListeners: mocks.listListeners,
    listHosts: mocks.listHosts,
    getHost: mocks.getHost,
    listRuns: mocks.listRuns,
    getRun: mocks.getRun,
    deleteHost: mocks.deleteHost,
    revokeBeaconPayload: mocks.revokeBeaconPayload,
    getEvidenceQuota: mocks.getEvidenceQuota,
    pinEvidence: mocks.pinEvidence,
    mergeHost: mocks.mergeHost,
  };
});

function renderBeacon(initialUrl = '/beacon') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <I18nProvider>
      <ConfirmProvider>
        <QueryClientProvider client={qc}>
          <MemoryRouter initialEntries={[initialUrl]}>
            <Routes>
              <Route path="/beacon" element={<BeaconPage />} />
            </Routes>
          </MemoryRouter>
        </QueryClientProvider>
      </ConfirmProvider>
    </I18nProvider>,
  );
}

describe('BeaconPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.listListeners.mockResolvedValue({
      data: [{
        id: 'lis-1', name: 'Office C2', bind_addr: '0.0.0.0', callback_host: 'c2.corp.test',
        port: 443, status: 'running', started_at: Date.now() - 120_000, created_at: 1000, updated_at: 1000,
      }],
      total: 1, page: 1, page_size: 100,
    });
    mocks.listHosts.mockResolvedValue({
      data: [{
        id: 'host-1', fingerprint: 'ws-fin-01|AA:BB:CC:DD:EE:FF', hostname: 'WS-FIN-01',
        username: 'alice', domain: 'CORP', os_version: 'Windows 11 Build 22631',
        mac_addresses: 'AA:BB:CC:DD:EE:FF', internal_ips: '10.10.2.5', public_ip: '203.0.113.10',
        first_seen_at: Date.now() - 60_000, last_seen_at: Date.now() - 10_000, checkin_count: 3,
        target_labels: ['alice@corp.test', 'finance@corp.test'],
        created_at: Date.now() - 60_000, updated_at: Date.now() - 10_000,
      }],
      total: 1, page: 1, page_size: 20,
    });
    mocks.getHost.mockResolvedValue({
      host: {
        id: 'host-1', fingerprint: 'ws-fin-01|AA:BB:CC:DD:EE:FF', hostname: 'WS-FIN-01',
        username: 'alice', domain: 'CORP', os_version: 'Windows 11 Build 22631',
        mac_addresses: 'AA:BB:CC:DD:EE:FF', internal_ips: '10.10.2.5', public_ip: '203.0.113.10',
        first_seen_at: Date.now() - 60_000, last_seen_at: Date.now() - 10_000, checkin_count: 3,
        target_labels: ['alice@corp.test', 'finance@corp.test'],
        created_at: Date.now() - 60_000, updated_at: Date.now() - 10_000,
      },
      links: [{
        host_id: 'host-1', payload_id: '0123456789abcdef0123456789abcdef',
        campaign_id: 'camp-1', target_id: 't-1', target_label: 'alice@corp.test',
        payload_status: 'active', first_seen_at: Date.now() - 60_000, last_seen_at: Date.now() - 10_000, checkin_count: 3,
      }],
      observations: [
        { id: 'o1', run_id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', host_id: 'host-1', instance: 'id', module_type: 'system.identity', schema_version: 4, data_json: '{"hostname":"WS-FIN-01","username":"alice","is_admin":true,"custom_tag":"lab-zone"}', captured_at: Date.now(), created_at: Date.now() },
        { id: 'o-os', run_id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', host_id: 'host-1', instance: 'os', module_type: 'system.os', schema_version: 4, data_json: '{"os_version":"Windows 11 Pro","os_build":"22631.3880","uptime_seconds":3600}', captured_at: Date.now(), created_at: Date.now() },
        { id: 'o2', run_id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', host_id: 'host-1', instance: 'procs', module_type: 'process.list', schema_version: 4, data_json: '{"name":"explorer.exe","pid":1200,"exe_path":"C:\\\\Windows\\\\explorer.exe"}', captured_at: Date.now(), created_at: Date.now() },
        { id: 'o3', run_id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', host_id: 'host-1', instance: 'procs', module_type: 'process.list', schema_version: 4, data_json: '{"name":"notepad.exe","pid":4242,"exe_path":"C:\\\\Windows\\\\notepad.exe"}', captured_at: Date.now(), created_at: Date.now() },
      ],
      evidence: [
        { id: 'ev-1', payload_id: '0123456789abcdef0123456789abcdef', run_id: 'r1', host_id: 'host-1', category: 'screenshots', name: 'shot_01.jpg', storage_name: 'shot_01.jpg', content_type: 'image/jpeg', size_bytes: 20480, sha256: 'deadbeef', received_at: Date.now(), created_at: Date.now() },
      ],
      runs: [
        { id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', listener_id: 'lis-1', host_id: 'host-1', session_id: 'aabbccdd11223344', source_ip: '203.0.113.10', client_version: 'v4', started_at: Date.now() - 30_000, received_at: Date.now(), created_at: Date.now() },
      ],
    });
    mocks.deleteHost.mockResolvedValue(undefined);
    mocks.getEvidenceQuota.mockResolvedValue({
      files: 1, pinned_files: 0, bytes: 20480, pinned_bytes: 0,
      max_bytes: 2 * 1024 * 1024 * 1024,
      max_pinned_global_files: 500, max_pinned_global_bytes: 4 * 1024 * 1024 * 1024,
      max_pinned_per_campaign_files: 50, max_pinned_per_campaign_bytes: 512 * 1024 * 1024,
    });
    mocks.pinEvidence.mockResolvedValue({ id: 'ev-1', pinned: true });
    mocks.mergeHost.mockResolvedValue({});
    mocks.listRuns.mockResolvedValue({
      data: [{
        id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', listener_id: 'lis-1', host_id: 'host-1',
        session_id: 'aabbccdd11223344', source_ip: '203.0.113.10', client_version: 'v4',
        started_at: Date.now() - 30_000, received_at: Date.now(), created_at: Date.now(),
        hostname: 'WS-FIN-01', username: 'alice', domain: 'CORP',
        target_label: 'alice@corp.test', artifact_filename: 'Audit.exe',
        observation_count: 1, evidence_count: 1,
      }],
      total: 1, page: 1, page_size: 20,
    });
    mocks.getRun.mockResolvedValue({
      run: {
        id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', listener_id: 'lis-1', host_id: 'host-1',
        session_id: 'aabbccdd11223344', source_ip: '203.0.113.10', client_version: 'v4',
        started_at: Date.now() - 30_000, received_at: Date.now(), created_at: Date.now(),
        hostname: 'WS-FIN-01', username: 'alice', domain: 'CORP',
        target_label: 'alice@corp.test', observation_count: 1, evidence_count: 1,
      },
      host: {
        id: 'host-1', fingerprint: 'ws-fin-01|AA:BB:CC:DD:EE:FF', hostname: 'WS-FIN-01',
        username: 'alice', domain: 'CORP', os_version: 'Windows 11 Build 22631',
        mac_addresses: 'AA:BB:CC:DD:EE:FF', internal_ips: '10.10.2.5', public_ip: '203.0.113.10',
        first_seen_at: Date.now() - 60_000, last_seen_at: Date.now() - 10_000, checkin_count: 3,
        target_labels: ['alice@corp.test', 'finance@corp.test'],
        created_at: Date.now() - 60_000, updated_at: Date.now() - 10_000,
      },
      observations: [
        { id: 'o-only-r1', run_id: 'r1', payload_id: '0123456789abcdef0123456789abcdef', host_id: 'host-1', instance: 'run_only', module_type: 'custom.single_run', schema_version: 4, data_json: '{"marker":"only-this-run"}', captured_at: Date.now(), created_at: Date.now() },
      ],
      evidence: [
        { id: 'ev-1', payload_id: '0123456789abcdef0123456789abcdef', run_id: 'r1', host_id: 'host-1', category: 'screenshots', name: 'shot_01.jpg', storage_name: 'shot_01.jpg', content_type: 'image/jpeg', size_bytes: 20480, sha256: 'deadbeef', received_at: Date.now(), created_at: Date.now() },
      ],
    });
  });

  it('renders structured observations, os_build, extra fields, evidence quota details, and run/link metadata', async () => {
    const user = userEvent.setup();
    renderBeacon('/beacon?listener=lis-1');
    expect(await screen.findByRole('button', { name: 'Office C2' })).toBeInTheDocument();
    expect(await screen.findByText('WS-FIN-01')).toBeInTheDocument();
    expect(screen.getByText('alice@corp.test')).toBeInTheDocument();
    expect(screen.getByText('+1')).toBeInTheDocument();

    // Open host detail Sheet
    await user.click(screen.getByRole('button', { name: '详情' }));
    expect(await screen.findByText('管理员权限')).toBeInTheDocument();
    expect(screen.getByText('22631.3880')).toBeInTheDocument();
    expect(screen.getByText('lab-zone')).toBeInTheDocument();
    expect(screen.getByText('explorer.exe')).toBeInTheDocument();
    expect(screen.getByText('notepad.exe')).toBeInTheDocument();

    // Filter process table
    const procSearch = screen.getByPlaceholderText('搜索进程名 / PID / 路径…');
    await user.type(procSearch, 'notepad');
    await waitFor(() => {
      expect(screen.queryByText('explorer.exe')).not.toBeInTheDocument();
      expect(screen.getByText('notepad.exe')).toBeInTheDocument();
    });

    // Switch to Screenshots tab and verify thumbnail + category + pinned quota limits rendered
    await user.click(screen.getByRole('radio', { name: /截图/ }));
    expect(await screen.findByAltText('shot_01.jpg')).toBeInTheDocument();
    expect(screen.getByText('screenshots')).toBeInTheDocument();
    expect(screen.getByText(/全局上限 500 个/)).toBeInTheDocument();

    // Switch to Payloads tab and verify per-link checkins and run metadata (client_version + listener + started_at)
    await user.click(screen.getByRole('radio', { name: /程序与运行/ }));
    expect(await screen.findByText('客户端 v4')).toBeInTheDocument();
    expect(screen.getByText(/0123456789abcdef…/)).toBeInTheDocument();
    expect(screen.getByText(/开始于/)).toBeInTheDocument();
  });

  it('keeps existing hosts accessible above a compact onboarding banner when 0 listeners remain', async () => {
    const user = userEvent.setup();
    mocks.listListeners.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    renderBeacon('/beacon');

    expect(await screen.findByText('WS-FIN-01')).toBeInTheDocument();
    expect(screen.getByText('还没有任何反连监听器')).toBeInTheDocument();
    expect(screen.queryByText('暂无主机上报')).not.toBeInTheDocument();

    // Operator can still inspect host details even with 0 listeners.
    await user.click(screen.getByRole('button', { name: '详情' }));
    expect(await screen.findByText('管理员权限')).toBeInTheDocument();
  });

  it('supports switching to per-callback runs view and scoping detail drawer to a single run', async () => {
    const user = userEvent.setup();
    renderBeacon('/beacon');
    expect(await screen.findByText('WS-FIN-01')).toBeInTheDocument();

    // Switch top toolbar to By Callback (按反连)
    await user.click(screen.getByRole('radio', { name: '按反连' }));
    expect(await screen.findByText('alice@corp.test')).toBeInTheDocument();
    expect(screen.getByText('1 条观测')).toBeInTheDocument();
    expect(screen.getByText('1 份证据')).toBeInTheDocument();

    // Inspect this specific run -> scopes observations strictly to getRun()
    await user.click(screen.getByRole('button', { name: '查看本次' }));
    expect(await screen.findByText('only-this-run')).toBeInTheDocument();
    expect(screen.queryByText('notepad.exe')).not.toBeInTheDocument();
    expect(screen.getByText(/当前仅展示单次反连会话/)).toBeInTheDocument();

    // Reset back to all runs for the host -> shows aggregated host processes again
    await user.click(screen.getByRole('button', { name: '查看主机全部' }));
    expect(await screen.findByText('notepad.exe')).toBeInTheDocument();
  });
});
