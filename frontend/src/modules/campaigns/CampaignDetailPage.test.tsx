import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Campaign } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { CampaignDetailPage } from './CampaignDetailPage';

vi.mock('@/api/campaigns', () => ({
  getCampaign: vi.fn(), getCampaignFunnel: vi.fn(), getCampaignPrecheck: vi.fn(), getCampaignStats: vi.fn(),
  getCampaignOrgUnitStats: vi.fn(), getCampaignLinkStats: vi.fn(), getFormSubmissions: vi.fn(),
  getFlowFunnel: vi.fn(), getFlowBranches: vi.fn(), getFlowStatusByTarget: vi.fn(),
  getTargetEvents: vi.fn(), listCampaignTargets: vi.fn(), listTargetLinks: vi.fn(),
  listCampaignSendLogs: vi.fn(), listCampaignJobs: vi.fn(), getCampaignJobTargets: vi.fn(),
  getAttachmentDistStatus: vi.fn(), addCampaignTargets: vi.fn(), archiveCampaign: vi.fn(),
  batchRemoveCampaignTargets: vi.fn(), batchResendCampaignTargets: vi.fn(), cloneCampaign: vi.fn(), deleteCampaign: vi.fn(),
  downloadCampaignArchiveZip: vi.fn(), downloadCampaignBundle: vi.fn(), downloadCampaignReportDocx: vi.fn(),
  downloadCampaignReportHtml: vi.fn(), downloadCampaignReportJson: vi.fn(),
  downloadCampaignReportPdf: vi.fn(), downloadTargetAttachment: vi.fn(),
  exportTargetAttachmentsZip: vi.fn(), generateTargetLinks: vi.fn(),
  getCampaignDeletionImpact: vi.fn(), removeCampaignTarget: vi.fn(),
  resendTargetEmail: vi.fn(), restoreCampaign: vi.fn(), revokeTargetLinks: vi.fn(),
  setCampaignLifecycle: vi.fn(),
  campaignUrls: { reportSvg: () => '/api/campaigns/cmp-1/report?format=svg', reportHtmlPreview: () => '/api/campaigns/cmp-1/report?format=html&inline=1' },
  campaignDownloads: { statsCsv: vi.fn(), eventsCsv: vi.fn(), logsCsv: vi.fn(), formSubmissionsCsv: vi.fn(), linksCsv: vi.fn(), targetEventsCsv: vi.fn() },
}));
vi.mock('@/api/infra', () => ({ getSite: vi.fn() }));
vi.mock('@/api/audience', () => ({ getRoster: vi.fn(), listOrgUnits: vi.fn(), listPeople: vi.fn(), listRosters: vi.fn(), resolvePeopleByAddresses: vi.fn() }));
vi.mock('@/lib/sse', () => ({ campaignTopic: (id: string) => `campaign:${id}`, siteTopic: (id: string) => `site:${id}`, reconnectSseNow: vi.fn(), useLiveInvalidation: vi.fn(() => true) }));
vi.mock('./CampaignDeliveryTab', () => ({ CampaignDeliveryTab: () => <div data-testid="delivery-tab" /> }));

import {
  downloadCampaignReportDocx, getCampaign, getCampaignFunnel, getCampaignJobTargets, getCampaignLinkStats,
  getCampaignOrgUnitStats, getCampaignPrecheck, getCampaignStats, getFlowBranches, getFlowFunnel,
  getFormSubmissions, listCampaignJobs, listCampaignSendLogs, listCampaignTargets, restoreCampaign,
} from '@/api/campaigns';
import { getSite } from '@/api/infra';

const makeCampaign = (over: Partial<Campaign> = {}): Campaign => ({
  id: 'cmp-1', code: 'PG-2026-001', name: 'Q4 Security Drill', org_name: 'HQ', org_unit_id: '', status: 'running',
  smtp_account_id: 'smtp-1', smtp_pool_id: '', email_template_id: 'tpl-1', site_service_id: 'site-1',
  build_recipe_id: '',
  notes: '', track_pixel: 1, redact_passwords: 0, send_batch_size: 20, send_interval_seconds: 60,
  send_per_email_interval_seconds: 2, send_per_email_interval_max_seconds: 5, batch_schedule: '',
  scheduled_at: 0, schedule_version: 1,
  created_at: 1700000000000, updated_at: 1700000000000, archived_at: 0, archive_size: 0, target_count: 10,
  ...over,
});

describe('CampaignDetailPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getCampaign).mockResolvedValue(makeCampaign());
    vi.mocked(getCampaignFunnel).mockResolvedValue({
      target_total: 10, pending: 0, sent: 10, failed: 0, opened: 6, clicked: 4, qr_scanned: 0,
      interacted: 3, downloaded: 2, submitted: 2, delivery_rate: 100, open_rate: 60, click_rate: 40, download_rate: 20, submit_rate: 20,
    });
    vi.mocked(getCampaignPrecheck).mockResolvedValue({
      ready: true, blockers: 0, warnings: 0,
      items: [
        { key: 'smtp', label: 'SMTP', status: 'passed', message: 'ok', blocking: false, owner: 'smtp' },
        { key: 'targets', label: 'Targets', status: 'passed', message: '10 targets', blocking: false, owner: 'targets' },
        { key: 'site', label: 'Site', status: 'passed', message: 'running', blocking: false, owner: 'sites' },
        { key: 'scenario', label: 'Scenario', status: 'passed', message: 'bound', blocking: false, owner: 'sites' },
        { key: 'email_template', label: 'Template', status: 'passed', message: 'ok', blocking: false, owner: 'templates' },
      ],
    });
    vi.mocked(getSite).mockResolvedValue({
      id: 'site-1', name: 'SSO Portal', bind_addr: '0.0.0.0', port: 8080, serving_mode: 'port', scheme: 'http',
      hostnames: [], scenario_id: 'sc-1', scenario_name: 'Corp SSO Flow', public_url: 'https://sso.example.test',
      favicon_asset_id: '', status: 'running', requests: 12, submissions: 2, created_at: 1700000000000, updated_at: 1700000000000,
    });
    vi.mocked(getCampaignStats).mockResolvedValue({ data: [], total: 0, page: 1, page_size: 20 });
    vi.mocked(getCampaignOrgUnitStats).mockResolvedValue({ departments: [] });
    vi.mocked(getCampaignLinkStats).mockResolvedValue({
      items: [{ event_type: 'file_downloaded', link_kind: 'download', label: 'Security Handbook PDF', href: '/assets/handbook.pdf', page_path: '/portal', goal: true, unique_targets: 2, click_count: 3, last_clicked_at: 1700000000000 }],
      summary: { total_clicks: 3, link_clicks: 0, download_clicks: 3, goal_clicks: 3, distinct_links: 1, downloaded_count: 2 },
    });
    vi.mocked(getFormSubmissions).mockResolvedValue({ submissions: [], total: 0, page: 1, page_size: 15, field_keys: [] });
    vi.mocked(getFlowFunnel).mockResolvedValue([{ page_path: '/login', page_title: 'SSO Login', visits: 10, submissions: 5 }]);
    vi.mocked(getFlowBranches).mockResolvedValue([{ from_page: '/login', to_page: '/mfa', count: 5 }]);
    vi.mocked(listCampaignTargets).mockResolvedValue({ data: [], total: 0, page: 1, page_size: 20 });
  });

  it('renders live tabs, flow/hotspot analytics, and drills hotspot clicks into activity records', async () => {
    const user = userEvent.setup();
    renderWithProviders(<CampaignDetailPage />, { initialEntries: ['/campaigns/cmp-1'], routePath: '/campaigns/:id' });

    expect(await screen.findByText('Q4 Security Drill')).toBeInTheDocument();
    expect(await screen.findByText('5 节点链路健康拓扑')).toBeInTheDocument();
    expect(screen.getByText('全链路就绪')).toBeInTheDocument();
    expect(screen.getByText('Corp SSO Flow')).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: '数据概览' })).toHaveAttribute('data-state', 'active');
    expect(screen.getByRole('tab', { name: '投递控制' })).toBeInTheDocument();

    // Switch unified analysis tab to multi-page flow and inspect SSO Login
    await user.click(await screen.findByRole('tab', { name: '多页流程转化与分支路径' }, { timeout: 5000 }));
    expect(await screen.findByText('SSO Login', undefined, { timeout: 5000 })).toBeInTheDocument();

    // Switch unified analysis tab to link hotspots and drill into activity records
    await user.click(screen.getByRole('tab', { name: '页内链接与下载热点榜' }));
    const hotspotBtn = await screen.findByRole('button', { name: /Security Handbook PDF/ });
    await user.click(hotspotBtn);
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: '行为明细' })).toHaveAttribute('data-state', 'active');
      expect(getCampaignStats).toHaveBeenCalledWith('cmp-1', 1, 20, '', 'downloaded');
    }, { timeout: 5000 });
  });

  it('counts deduplicated emails live inside Add Targets modal and supports report preview & DOCX export', async () => {
    const user = userEvent.setup();
    vi.mocked(downloadCampaignReportDocx).mockResolvedValue({ blob: new Blob(['PK']), filename: 'report.docx' });
    renderWithProviders(<CampaignDetailPage />, { initialEntries: ['/campaigns/cmp-1?tab=targets'], routePath: '/campaigns/:id' });

    await user.click(await screen.findByRole('button', { name: '添加目标' }, { timeout: 5000 }));
    await user.type(screen.getByRole('textbox'), 'alice@example.com\nbob@example.com\nalice@example.com');
    expect(screen.getByText('已识别 2 个去重邮箱')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '取消' }));
    await user.click(await screen.findByRole('button', { name: '放弃更改' }));

    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce(
      new Response('<html><body><h1>HTML Drill Report</h1></body></html>', {
        status: 200,
        headers: { 'Content-Type': 'text/html; charset=utf-8' },
      }),
    );
    await user.click(screen.getByRole('button', { name: '报告与导出' }));
    await user.click(await screen.findByRole('menuitem', { name: '预览报告' }));
    await user.click(await screen.findByRole('radio', { name: 'HTML 交互预览' }));
    await waitFor(() => {
      expect(document.querySelector('iframe')?.getAttribute('srcdoc')).toContain('HTML Drill Report');
    });
    expect(fetchSpy).toHaveBeenCalledTimes(1);
    fetchSpy.mockRestore();
    await user.click(screen.getByRole('button', { name: '导出 Word 报告' }));
    expect(downloadCampaignReportDocx).toHaveBeenCalledWith('cmp-1');
  }, 15_000);

  it('renders archive panel for archived campaigns and confirms ZIP upload restore', async () => {
    const user = userEvent.setup();
    vi.mocked(getCampaign).mockResolvedValue(makeCampaign({
      status: 'completed', archived_at: 1700500000000, archive_size: 2 * 1024 * 1024, target_count: 120,
      archive_summary: JSON.stringify({ campaign_targets: 120, campaign_events: 75, build_records: 14, report: 1 }),
    }));
    vi.mocked(restoreCampaign).mockResolvedValue(makeCampaign({ status: 'completed', target_count: 120 }));
    renderWithProviders(<CampaignDetailPage />, { initialEntries: ['/campaigns/cmp-1'], routePath: '/campaigns/:id' });

    expect(await screen.findByText('冷存储归档快照')).toBeInTheDocument();
    expect(screen.getByText('75')).toBeInTheDocument();
    expect(screen.getByText('14')).toBeInTheDocument();
    expect(screen.queryByRole('tab', { name: '数据概览' })).not.toBeInTheDocument();

    const zipFile = new File(['PK-bytes'], 'backup.zip', { type: 'application/zip' });
    await user.upload(screen.getByLabelText('选择 ZIP 并恢复'), zipFile);
    expect(await screen.findByText('确认上传归档包恢复')).toBeInTheDocument();
    const btns = screen.getAllByRole('button', { name: '从归档恢复' });
    await user.click(btns[btns.length - 1]!);
    expect(restoreCampaign).toHaveBeenCalledWith('cmp-1', zipFile);
  });

  it('drills interacted and pending counters from overview and shows polling badge when SSE disconnects', async () => {
    const user = userEvent.setup();
    const { useLiveInvalidation } = await import('@/lib/sse');
    vi.mocked(useLiveInvalidation).mockReturnValueOnce(false).mockReturnValue(false);
    vi.mocked(getCampaignFunnel).mockResolvedValue({
      target_total: 10, pending: 4, sent: 6, failed: 1, opened: 5, clicked: 3, qr_scanned: 0,
      interacted: 2, downloaded: 1, submitted: 1, delivery_rate: 60, open_rate: 83, click_rate: 50, download_rate: 16, submit_rate: 16,
    });
    renderWithProviders(<CampaignDetailPage />, { initialEntries: ['/campaigns/cmp-1'], routePath: '/campaigns/:id' });

    expect(await screen.findByText('轮询兜底中')).toBeInTheDocument();
    expect(await screen.findByText('页面交互')).toBeInTheDocument();

    // Click pending counter -> targets tab filtered to pending
    const pendingRow = screen.getByText('待发送').parentElement!;
    await user.click(pendingRow.querySelector('button')!);
    await waitFor(() => {
      expect(screen.getByRole('tab', { name: /目标名单/ })).toHaveAttribute('data-state', 'active');
      expect(listCampaignTargets).toHaveBeenCalledWith('cmp-1', 1, 20, '', 'pending');
    }, { timeout: 5000 });
  });

  it('renders pre-launch overview for 0-sent drafts with expanded topology and no giant empty analytics', async () => {
    const user = userEvent.setup();
    vi.mocked(getCampaign).mockResolvedValue(makeCampaign({
      status: 'draft', site_service_id: '', email_template_name: 'IT 维护通知模板', target_count: 14,
    }));
    vi.mocked(getCampaignFunnel).mockResolvedValue({
      target_total: 14, pending: 14, sent: 0, failed: 0, opened: 0, clicked: 0, qr_scanned: 0,
      interacted: 0, downloaded: 0, submitted: 0, delivery_rate: 0, open_rate: 0, click_rate: 0, download_rate: 0, submit_rate: 0,
    });
    vi.mocked(getCampaignPrecheck).mockResolvedValue({
      ready: false, blockers: 1, warnings: 0,
      items: [
        { key: 'smtp', label: 'SMTP', status: 'passed', message: 'ok', blocking: false, owner: 'smtp' },
        { key: 'email_template', label: 'Template', status: 'passed', message: 'ok', blocking: false, owner: 'templates' },
        { key: 'site', label: 'Site', status: 'failed', message: '未关联站点服务', blocking: true, owner: 'sites' },
      ],
    });
    vi.mocked(getCampaignOrgUnitStats).mockResolvedValue({
      departments: [{ org_unit_id: 'org-1', company: 'HQ', department: '研发中心', path: '星云科技集团 / 研发中心', targets: 14, sent: 0, opened: 0, clicked: 0, submitted: 0 }],
    });
    vi.mocked(getCampaignLinkStats).mockResolvedValue({
      items: [], summary: { total_clicks: 0, link_clicks: 0, download_clicks: 0, goal_clicks: 0, distinct_links: 0, downloaded_count: 0 },
    });
    vi.mocked(getFlowFunnel).mockResolvedValue([]);
    vi.mocked(getFlowBranches).mockResolvedValue([]);

    renderWithProviders(<CampaignDetailPage />, { initialEntries: ['/campaigns/cmp-1?tab=stats'], routePath: '/campaigns/:id' });

    // Topology is auto-expanded for drafts/blockers and displays dedicated Email Template node
    expect(await screen.findByText('演练尚未发起投递')).toBeInTheDocument();
    expect(screen.getByText('邮件模板')).toBeInTheDocument();
    expect(screen.getByText('IT 维护通知模板')).toBeInTheDocument();
    expect(screen.getByText('参演受众与部门构成')).toBeInTheDocument();

    // No zero-funnel, no misleading "零提交" badge, and no giant empty link/flow cards
    expect(screen.queryByText('演练转化漏斗')).not.toBeInTheDocument();
    expect(screen.queryByText(/零提交/)).not.toBeInTheDocument();
    expect(screen.queryByText('暂无页内链接或下载记录')).not.toBeInTheDocument();
    expect(screen.queryByText('暂无多页流程访问记录')).not.toBeInTheDocument();

    // Collapsing topology hides the 5-node grid cleanly
    await user.click(screen.getByRole('button', { name: '收起' }));
    expect(screen.queryByText('未关联站点服务')).not.toBeInTheDocument();

    // CTA navigates straight to Delivery tab
    await user.click(screen.getByRole('button', { name: '前往投递控制 / 先导试跑' }));
    expect(await screen.findByTestId('delivery-tab')).toBeInTheDocument();
  });

  it('renders unified targets status tabs with separate org & sent-time columns and inline failure details', async () => {
    const user = userEvent.setup();
    vi.mocked(listCampaignTargets).mockResolvedValue({
      data: [
        {
          id: 't-1', campaign_id: 'cmp-1', person_id: 'p-1', roster_version_id: '', org_unit_id: 'org-1',
          email: 'wu.tao@demo.example.test', display_name: '吴涛', org_path_snapshot: '星云科技集团 / 研发中心',
          tags: '', status: 'active', send_status: 'sent', send_error: '',
          first_sent_at: 1700000000000, last_sent_at: 1700000000000, created_at: 1700000000000, updated_at: 1700000000000,
        },
        {
          id: 't-2', campaign_id: 'cmp-1', person_id: 'p-2', roster_version_id: '', org_unit_id: 'org-2',
          email: 'bad@demo.example.test', display_name: '周敏', org_path_snapshot: '星云科技集团 / 财务部',
          tags: '', status: 'active', send_status: 'failed', send_error: '550 mailbox unavailable',
          first_sent_at: 0, last_sent_at: 0, created_at: 1700000000000, updated_at: 1700000000000,
        },
      ],
      total: 2, page: 1, page_size: 20,
    });

    renderWithProviders(<CampaignDetailPage />, { initialEntries: ['/campaigns/cmp-1?tab=targets'], routePath: '/campaigns/:id' });

    expect(await screen.findByText('wu.tao@demo.example.test')).toBeInTheDocument();
    expect(screen.getByText('星云科技集团 / 研发中心')).toBeInTheDocument();
    expect(screen.getByText('550 mailbox unavailable')).toBeInTheDocument();
    expect(screen.getByText('投递时间')).toBeInTheDocument();
    expect(screen.queryByText('异常说明')).not.toBeInTheDocument();

    // Switching underline status tab filters targets query
    await user.click(screen.getByRole('radio', { name: '失败' }));
    await waitFor(() => {
      expect(listCampaignTargets).toHaveBeenCalledWith('cmp-1', 1, 20, '', 'failed');
    });
  });

  it('unifies send logs and scheduled jobs into tabs inside CampaignLogsTab and opens job drawer', async () => {
    const user = userEvent.setup();
    vi.mocked(listCampaignSendLogs).mockResolvedValue({
      data: [{
        id: 'log-1', campaign_id: 'cmp-1', target_id: 't-1', email: 'alice@demo.test',
        smtp_account_id: 'smtp-1', smtp_account_name: '主发信网关', action: 'send', status: 'sent',
        message: '250 2.0.0 OK', open_token_id: '', click_token_id: '', click_token_hash: '', created_at: 1700000000000,
      }],
      total: 1, page: 1, page_size: 20,
    });
    vi.mocked(listCampaignJobs).mockResolvedValue({
      data: [{
        id: 'job-1', campaign_id: 'cmp-1', kind: 'batch_schedule', batch_no: 1, batch_size: 16,
        run_at: 1700000000000, status: 'succeeded', attempts: 1, locked_at: 0,
        started_at: 1700000000000, finished_at: 1700000060000, sent_count: 16, failed_count: 0,
        last_error: '', schedule_version: 1, created_at: 1700000000000, updated_at: 1700000060000,
      }],
      total: 1, page: 1, page_size: 10,
    });
    vi.mocked(getCampaignJobTargets).mockResolvedValue({
      job_id: 'job-1', kind: 'batch_schedule', status: 'succeeded', batch_no: 1,
      allocation_mode: 'executed_logs', batch_size: 16, total: 1, truncated: false,
      targets: [{
        target_id: 't-1', email: 'alice@demo.test', display_name: 'Alice', org_path: '研发中心',
        send_status: 'sent', log_status: 'sent', log_message: '250 OK', smtp_account_name: '主发信网关', sent_at: 1700000005000,
      }],
    });

    renderWithProviders(<CampaignDetailPage />, { initialEntries: ['/campaigns/cmp-1?tab=logs'], routePath: '/campaigns/:id' });

    expect(await screen.findByText('alice@demo.test')).toBeInTheDocument();
    expect(screen.getByText('主发信网关')).toBeInTheDocument();
    expect(screen.getByText('250 2.0.0 OK')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: '排程任务队列' }));
    expect(await screen.findByText('波次计划 #1')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: /查看名单/ }));
    expect(await screen.findByText('实际投递记录')).toBeInTheDocument();
  });
});
