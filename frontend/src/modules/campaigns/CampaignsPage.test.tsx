import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Campaign, DashboardSummary } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { CampaignsPage } from './CampaignsPage';

const mocks = vi.hoisted(() => ({
  getDashboardSummary: vi.fn(),
  listCampaigns: vi.fn(),
  setCampaignLifecycle: vi.fn(),
  cloneCampaign: vi.fn(),
  deleteCampaign: vi.fn(),
}));

vi.mock('@/lib/sse', () => ({ useLiveInvalidation: vi.fn() }));
vi.mock('@/app/routeLoaders', () => ({ prefetchRoute: vi.fn() }));
vi.mock('@/api/dashboard', () => ({ getDashboardSummary: mocks.getDashboardSummary }));
vi.mock('@/api/campaigns', () => ({
  listCampaigns: mocks.listCampaigns,
  setCampaignLifecycle: mocks.setCampaignLifecycle,
  cloneCampaign: mocks.cloneCampaign,
  deleteCampaign: mocks.deleteCampaign,
  archiveCampaign: vi.fn(),
  restoreCampaign: vi.fn(),
  batchDeleteCampaigns: vi.fn(),
  downloadCampaignArchiveZip: vi.fn(),
  downloadCampaignBundle: vi.fn(),
  getCampaignDeletionImpact: vi.fn(),
}));

const emptyFunnel = {
  target_total: 0, pending: 0, sent: 0, failed: 0, opened: 0, clicked: 0, qr_scanned: 0,
  interacted: 0, downloaded: 0, submitted: 0, delivery_rate: 0, open_rate: 0, click_rate: 0,
  download_rate: 0, submit_rate: 0,
};

const makeSummary = (over: Partial<DashboardSummary> = {}): DashboardSummary => ({
  campaign_total: 0, archived_total: 0, target_total: 0,
  unique_targets_covered: 0, org_people_total: 12, smtp_account_total: 0, smtp_pool_total: 0,
  beacon_host_total: 0, campaign_beacon_hits: 0, pending_jobs: 0, running_jobs: 0,
  workspace_funnel: emptyFunnel, site_total: 2, running_site_total: 2,
  status_counts: { draft: 0, scheduled: 0, running: 0, paused: 0, completed: 0, cancelled: 0 },
  recent_campaigns: [], recent_funnels: {}, recent_sites: [],
  live_campaigns: [], top_risk_org_units: [], recent_campaign_trend: [],
  ...over,
});

const makeCampaign = (over: Partial<Campaign> = {}): Campaign => ({
  id: 'cmp-1', code: 'PG-2026-001', name: '2026 Q4 域控密码过期演练', drill_type: 'credential',
  org_name: '研发与运维中心', org_unit_id: 'u1', status: 'running',
  smtp_account_id: 's1', smtp_account_name: 'smtp-relay-01', smtp_pool_id: '',
  email_template_id: 't1', build_recipe_id: '', site_service_id: 'site1',
  site_service_name: '统一门户', site_public_url: 'https://sso.demo.test/login',
  notes: '', track_pixel: 1, redact_passwords: 0, send_batch_size: 20, send_interval_seconds: 60,
  send_per_email_interval_seconds: 0, send_per_email_interval_max_seconds: 0, batch_schedule: '',
  scheduled_at: 0, schedule_version: 1, created_at: 1798080000000, updated_at: 1798080000000,
  archived_at: 0, archive_size: 0, target_count: 100, sent_count: 80, failed_count: 4,
  opened_count: 50, clicked_count: 20, submitted_count: 10, beacon_count: 0,
  ...over,
});

describe('CampaignsPage', () => {
  beforeEach(() => {
    window.localStorage.clear();
    vi.clearAllMocks();
  });

  it('renders readiness empty state with single primary CTA when workspace has no campaigns', async () => {
    mocks.getDashboardSummary.mockResolvedValue(makeSummary());
    mocks.listCampaigns.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 20 });

    renderWithProviders(<CampaignsPage />, { initialEntries: ['/campaigns'], routePath: '/campaigns' });

    expect(await screen.findByText('暂无演练活动')).toBeInTheDocument();
    expect(screen.getByText('发信通道未配置')).toBeInTheDocument();
    expect(screen.getByText('落地站点已就绪 (2)')).toBeInTheDocument();
    expect(screen.getByText('目标受众 12 人')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '从场景模板创建' })).toBeInTheDocument();
    // Only one primary "+ 新建演练" button in empty workspace (no duplicate in header).
    expect(screen.getAllByRole('button', { name: '新建演练' })).toHaveLength(1);
  });

  it('renders unified metric strip, live spotlight, color-coded table, and 3-column card view with topology', async () => {
    const user = userEvent.setup();
    mocks.getDashboardSummary.mockResolvedValue(makeSummary({
      campaign_total: 2, target_total: 100, unique_targets_covered: 12, org_people_total: 12,
      smtp_account_total: 2, beacon_host_total: 3, campaign_beacon_hits: 2,
      status_counts: { draft: 1, scheduled: 0, running: 1, paused: 0, completed: 0, cancelled: 0 },
      workspace_funnel: { ...emptyFunnel, target_total: 100, sent: 80, failed: 4, opened: 50, clicked: 20, submitted: 10 },
    }));
    mocks.listCampaigns.mockResolvedValue({
      data: [
        makeCampaign(),
        makeCampaign({
          id: 'cmp-2', code: 'PG-2026-002', name: '新员工入职演练（草稿）', drill_type: 'click',
          status: 'draft', site_service_id: '', site_public_url: '', sent_count: 0, failed_count: 0,
          opened_count: 0, clicked_count: 0, submitted_count: 0, target_count: 25,
        }),
      ],
      total: 2, page: 1, page_size: 20,
    });

    renderWithProviders(<CampaignsPage />, { initialEntries: ['/campaigns'], routePath: '/campaigns' });

    expect(await screen.findByText('正在进行中的演练')).toBeInTheDocument();
    expect(screen.getAllByText('2026 Q4 域控密码过期演练').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('PG-2026-001')).toBeInTheDocument();
    expect(screen.getByText('凭据收集')).toBeInTheDocument();
    expect(screen.getByText('综合中招率')).toBeInTheDocument();
    expect(screen.getByText('15.0%')).toBeInTheDocument();
    expect(screen.getByText('— 待启动投递（目标 25）')).toBeInTheDocument();

    // Switch to Card View and verify labeled KPI box + delivery topology footer.
    await user.click(screen.getByRole('radio', { name: '卡片视图' }));
    await waitFor(() => {
      expect(screen.getByText('smtp-relay-01 → sso.demo.test')).toBeInTheDocument();
      expect(screen.getAllByRole('button', { name: '进入工作台' }).length).toBeGreaterThanOrEqual(1);
    });
  });
});
