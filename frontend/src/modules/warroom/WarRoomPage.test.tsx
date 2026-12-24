import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Route, Routes } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Campaign, CampaignWarRoomResponse } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { WarRoomPage } from './WarRoomPage';

vi.mock('@/api/campaigns', () => ({ listCampaigns: vi.fn(), getCampaignWarRoom: vi.fn() }));
import { getCampaignWarRoom, listCampaigns } from '@/api/campaigns';

const MOCK_CAMPAIGNS: Campaign[] = [{
  id: 'camp-live', code: 'PG-2026-001', name: '2026 Q4 全员钓鱼意识演练', org_name: 'ACME 科技', org_unit_id: '', notes: '', status: 'running',
  smtp_account_id: 'smtp-1', smtp_pool_id: '', email_template_id: 'tpl-1', site_service_id: 'site-1', track_pixel: 1, redact_passwords: 0,
  build_recipe_id: '',
  send_interval_seconds: 0, send_batch_size: 0, send_per_email_interval_seconds: 0, send_per_email_interval_max_seconds: 0,
  batch_schedule: '', scheduled_at: null, schedule_version: 1, archived_at: null,
  archive_size: 0, target_count: 100, created_at: 1_760_000_000_000, updated_at: 1_760_000_000_000,
}];

const MOCK_WAR_ROOM: CampaignWarRoomResponse = {
  campaign: { id: 'camp-live', name: '2026 Q4 全员钓鱼意识演练', org_name: 'ACME 科技', status: 'running', site_name: 'SSO 仿真门户', template_name: '年度密码合规升级通知', target_count: 100, created_at: 1_760_000_000_000, started_at: Date.now() - 1800_000, scheduled_at: null, server_now: Date.now() },
  funnel: { target_total: 100, pending: 10, sent: 90, failed: 0, opened: 63, clicked: 27, qr_scanned: 5, interacted: 20, downloaded: 0, submitted: 18, delivery_rate: 90, open_rate: 70, click_rate: 30, download_rate: 0, submit_rate: 20 },
  metrics: { risk_index: 50, delivery_pct: 90, open_rate: 70, click_rate: 30, download_rate: 0, submit_rate: 20, qr_rate: 5.6, downloaded: 0, payload_executed: 0, median_time_to_click: 240, median_time_to_submit: 420 },
  timeline_mode: '5m',
  timeline: [
    { label: '10:00', at: Date.now() - 600_000, sent: 50, opened: 20, clicked: 8, submitted: 4 },
    { label: '10:05', at: Date.now() - 300_000, sent: 40, opened: 43, clicked: 19, submitted: 14 },
  ],
  departments: [{ org_unit_id: 'org-fin', name: '财务部', path: '总部/财务部', targets: 20, sent: 20, opened: 18, clicked: 10, submitted: 6, click_rate: 50, submit_rate: 30, risk_score: 75 }],
  geoip_installed: true,
  intranet_zone_count: 0,
  geo_regions: [{ region: '浙江省 · 杭州市', country: '中国', province: '浙江省', city: '杭州市', hits: 14, clicks: 9, submits: 5, is_private: false }],
  devices: [{ os: 'Windows', count: 16, pct: 64 }, { os: 'iOS', count: 9, pct: 36 }],
  waves: { total_jobs: 2, running_jobs: 1, pending_jobs: 0, succeeded_jobs: 1, failed_jobs: 0, next_run_at: null, recent_jobs: [] },
  shield: { scanner_filtered: 7, duplicate_dropped: 2, blocked_email_dropped: 1, invalid_token_dropped: 0, other_dropped: 0, total_shielded: 10 },
  live_feed: [
    { id: 'ev-1', event_type: 'form_submitted', target_masked: '张*', target_label: '张三', department: '财务部', ip_masked: '223.5.*.*', ip: '223.5.5.5', location: '浙江省 · 杭州市', os: 'iOS', browser: 'WeCom', scanner_suspected: false, created_at: Date.now() - 30_000 },
    { id: 'ev-2', event_type: 'email_opened', target_masked: '李*', target_label: '李四', department: '研发部', ip_masked: '10.0.*.*', ip: '10.0.0.8', location: '内网 / LAN', os: 'Windows', browser: 'Chrome', scanner_suspected: false, created_at: Date.now() - 120_000 },
  ],
};

const renderWarRoom = () => renderWithProviders(
  <Routes>
    <Route path="/war-room" element={<WarRoomPage />} />
    <Route path="/campaigns/:id/war-room" element={<WarRoomPage />} />
    <Route path="/campaigns/:id" element={<div data-testid="campaign-detail-route" />} />
    <Route path="/campaigns" element={<div data-testid="campaigns-list-route" />} />
  </Routes>,
  { initialEntries: ['/war-room'] },
);

describe('WarRoomPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(listCampaigns).mockResolvedValue({ data: MOCK_CAMPAIGNS, total: 1, page: 1, page_size: 50 });
    vi.mocked(getCampaignWarRoom).mockResolvedValue(MOCK_WAR_ROOM);
  });

  it('auto-selects running campaign, enforces privacy mask by default, and toggles unmask + filters + hotkeys', async () => {
    const user = userEvent.setup();
    renderWarRoom();

    expect(await screen.findByText('实时战况大屏')).toBeInTheDocument();
    expect(await screen.findByText('综合暴露风险指数')).toBeInTheDocument();
    expect(screen.getByText('张*')).toBeInTheDocument();
    expect(screen.getByText('223.5.*.*')).toBeInTheDocument();
    expect(screen.queryByText('张三')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '隐私脱敏' }));
    expect(await screen.findByText('张三')).toBeInTheDocument();
    expect(screen.getByText('223.5.5.5')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '提交' }));
    await waitFor(() => expect(screen.queryByText('李四')).not.toBeInTheDocument());
    expect(screen.getByText('张三')).toBeInTheDocument();

    await user.keyboard('p');
    expect(await screen.findByText('张*')).toBeInTheDocument();
    const callsBefore = vi.mocked(getCampaignWarRoom).mock.calls.length;
    await user.keyboard('r');
    await waitFor(() => expect(vi.mocked(getCampaignWarRoom).mock.calls.length).toBeGreaterThan(callsBefore));
  });

  it('renders empty and error retry states', async () => {
    const user = userEvent.setup();
    vi.mocked(listCampaigns).mockResolvedValueOnce({ data: [], total: 0, page: 1, page_size: 100 });
    const { unmount } = renderWarRoom();
    expect(await screen.findByText('暂无可监控的演练活动')).toBeInTheDocument();
    unmount();

    vi.mocked(getCampaignWarRoom).mockRejectedValueOnce(new Error('network down'));
    renderWarRoom();
    expect(await screen.findByText('network down')).toBeInTheDocument();
    vi.mocked(getCampaignWarRoom).mockResolvedValueOnce(MOCK_WAR_ROOM);
    await user.click(screen.getByRole('button', { name: '重试' }));
    expect(await screen.findByText('综合暴露风险指数')).toBeInTheDocument();
  });

  it('toggles motion via button/Space and flashes live incident while preserving privacy mask', async () => {
    const user = userEvent.setup();
    const { container } = renderWarRoom();
    expect(await screen.findByText('实时情报播报')).toBeInTheDocument();
    const canvas = container.querySelector('.war-room-canvas') as HTMLElement;
    expect(canvas).toHaveAttribute('data-motion', 'live');
    expect(canvas).toHaveAttribute('data-posture', 'critical');

    await user.click(screen.getByRole('button', { name: '动态巡航' }));
    expect(canvas).toHaveAttribute('data-motion', 'paused');
    (document.activeElement as HTMLElement | null)?.blur?.();
    await user.keyboard(' ');
    expect(canvas).toHaveAttribute('data-motion', 'live');

    vi.mocked(getCampaignWarRoom).mockResolvedValueOnce({
      ...MOCK_WAR_ROOM,
      funnel: { ...MOCK_WAR_ROOM.funnel, submitted: MOCK_WAR_ROOM.funnel.submitted + 1 },
      live_feed: [
        { id: 'ev-new-99', event_type: 'form_submitted', target_masked: '王*', target_label: '王五', department: '法务部', ip_masked: '114.80.*.*', ip: '114.80.1.9', location: '上海市 · 浦东新区', os: 'macOS', browser: 'Chrome', scanner_suspected: false, created_at: Date.now() },
        ...MOCK_WAR_ROOM.live_feed,
      ],
    });
    await user.keyboard('r');
    expect(await screen.findByText('实时捕获')).toBeInTheDocument();
    expect(screen.getByText('王*')).toBeInTheDocument();
    expect(screen.queryByText('王五')).not.toBeInTheDocument();
  });

  it('sets document.title, preserves live UI on transient refresh error, protects last visible series, freezes feed, and exits on Escape', async () => {
    const user = userEvent.setup();
    renderWarRoom();

    expect(await screen.findByText('综合暴露风险指数')).toBeInTheDocument();
    expect(document.title).toBe('演练实时战况大屏 · PHISHGUARD');

    // Protect last visible series toggle
    const openToggle = screen.getByRole('button', { name: '实时态势脉冲: 打开' });
    const clickToggle = screen.getByRole('button', { name: '实时态势脉冲: 点击' });
    const submitToggle = screen.getByRole('button', { name: '实时态势脉冲: 提交' });
    await user.click(openToggle);
    await user.click(clickToggle);
    expect(openToggle).toHaveAttribute('aria-pressed', 'false');
    expect(clickToggle).toHaveAttribute('aria-pressed', 'false');
    await user.click(submitToggle);
    expect(submitToggle).toHaveAttribute('aria-pressed', 'true');

    // Freeze live feed, buffer a new event, then flush via pill
    await user.click(screen.getByRole('button', { name: '锁定滚动' }));
    expect(screen.getByText('滚动已锁定')).toBeInTheDocument();
    vi.mocked(getCampaignWarRoom).mockResolvedValueOnce({
      ...MOCK_WAR_ROOM,
      live_feed: [
        { id: 'ev-buf-1', event_type: 'link_clicked', target_masked: '赵*', target_label: '赵六', department: '市场部', ip_masked: '1.2.*.*', ip: '1.2.3.4', location: '北京', os: 'Windows', browser: 'Edge', scanner_suspected: false, created_at: Date.now() },
        ...MOCK_WAR_ROOM.live_feed,
      ],
    });
    await user.keyboard('r');
    const newCountBtn = await screen.findByRole('button', { name: '1 条新动态' });
    expect(screen.queryByText('赵*')).not.toBeInTheDocument();
    await user.click(newCountBtn);
    expect(await screen.findByText('赵*')).toBeInTheDocument();

    // Transient refresh error keeps live UI and shows slim warning strip
    vi.mocked(getCampaignWarRoom).mockRejectedValueOnce(new Error('transient timeout'));
    await user.keyboard('r');
    expect(await screen.findByText('后台刷新失败，当前保留上次快照')).toBeInTheDocument();
    expect(screen.getByText('综合暴露风险指数')).toBeInTheDocument();

    // Escape exits back to campaign detail page
    (document.activeElement as HTMLElement | null)?.blur?.();
    await user.keyboard('{Escape}');
    expect(await screen.findByTestId('campaign-detail-route')).toBeInTheDocument();
  });
});
