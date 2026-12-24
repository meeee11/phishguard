import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { queryKeys } from '@/api/queryKeys';
import { DashboardPage } from '@/modules/dashboard/DashboardPage';
import { TemplatesPage } from '@/modules/templates/TemplatesPage';
import { TemplatePreviewFrame } from '@/modules/templates/TemplatePreviewFrame';
import { renderWithProviders } from './renderWithProviders';

const fixtures = vi.hoisted(() => ({
  summary: vi.fn(), readiness: vi.fn(), timeseries: vi.fn(), list: vi.fn(),
  blocked: vi.fn(() => { throw new Error('Unexpected network or write'); }),
}));
vi.mock('@/lib/sse', () => ({ useLiveInvalidation: () => false }));
vi.mock('@/app/routeLoaders', () => ({ prefetchRoute: vi.fn() }));
vi.mock('@/api/dashboard', () => ({
  getDashboardSummary: fixtures.summary, getDashboardReadiness: fixtures.readiness, getDashboardTimeseries: fixtures.timeseries,
}));
vi.mock('@/api/infra', () => ({ startSite: fixtures.blocked }));
vi.mock('@/api/campaigns', () => ({ setCampaignLifecycle: fixtures.blocked }));
vi.mock('@/api/content', () => ({
  listEmailTemplates: fixtures.list, batchDeleteEmailTemplates: fixtures.blocked,
  updateEmailTemplate: fixtures.blocked, cloneEmailTemplate: fixtures.blocked,
  exportEmailTemplate: fixtures.blocked, importEmailTemplates: fixtures.blocked, deleteEmailTemplate: fixtures.blocked,
}));
vi.mock('@/modules/templates/TemplateEditorSheet', () => ({
  TemplateEditorSheet: () => <div role="dialog" aria-label="Placeholder" />,
}));

const summary = {
  campaign_total: 0, target_total: 0, archived_total: 0, site_total: 1, running_site_total: 0, status_counts: {},
  recent_campaigns: [], recent_sites: [{ id: 'sample', name: '阅读室', public_url: 'https://private.invalid', status: 'stopped' }],
  top_risk_org_units: [{ company: 'PrivateCo', department: 'PrivateTeam', click_rate: 0, submit_rate: 0 }],
};
const empty = { data: [], total: 0, page: 1, page_size: 20 };
const row = { id: '1', name: '办公室开放时间', subject: 'Hidden subject', status: 'draft', updated_at: 1700000000000, text_body: 'Office hours' };
const button = (name: string) => screen.getByRole('button', { name });

beforeEach(() => {
  localStorage.clear();
  vi.clearAllMocks();
  vi.stubGlobal('fetch', fixtures.blocked);
  fixtures.readiness.mockResolvedValue({ steps: [], campaigns: 0 });
  fixtures.timeseries.mockResolvedValue({ series: [] });
  fixtures.summary.mockResolvedValue(summary);
  fixtures.list.mockResolvedValue(empty);
});
afterEach(() => {
  vi.unstubAllGlobals();
  expect(fixtures.blocked).not.toHaveBeenCalled();
});

describe('Dashboard privacy and navigation', () => {
  it('clears identity text and titles without changing the selected range', async () => {
    const { container, router } = renderWithProviders(<DashboardPage />, { initialEntries: ['/dashboard?days=30'] });
    expect(await screen.findByText('地址已隐藏')).toBeInTheDocument();
    const toggle = button('隐私模式');
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    expect(container.innerHTML).not.toMatch(/private.invalid|PrivateCo|PrivateTeam/);
    fireEvent.click(toggle);
    expect(screen.getByText('PrivateTeam')).toBeVisible();
    expect(screen.getByText('https://private.invalid')).toBeVisible();
    fireEvent.click(toggle);
    expect(container.innerHTML).not.toMatch(/private.invalid|PrivateCo|PrivateTeam/);
    expect(router.state.location.search).toBe('?days=30');
    expect(await screen.findByText('近 30 天暂无演练动态')).toBeInTheDocument();
    const group = screen.getByRole('radiogroup', { name: '趋势时间范围' });
    fireEvent.click(within(group).getByRole('radio', { name: '近 90 天' }));
    expect(await screen.findByText('近 90 天暂无演练动态')).toBeInTheDocument();
    expect(router.state.location.search).toBe('?days=90');
  });

  it('omits personal and organization details from the DOM by default', async () => {
    fixtures.summary.mockResolvedValueOnce({
      ...summary, live_campaigns: [{
        campaign: { id: 'sample', name: '阅读计划', org_name: 'PrivateOrg' },
        funnel: { opened: 0, clicked: 0, submitted: 0, interacted: 0 },
        recent_hits: [{ id: 'sample', target_name: 'PrivateName', target_email: 'sample@example.invalid', department: 'PrivateTeam', created_at: Date.now() }],
      }],
    });
    const { container } = renderWithProviders(<DashboardPage />);
    expect(await screen.findByText('身份已隐藏')).toBeVisible();
    expect(container.innerHTML).not.toMatch(/PrivateName|PrivateTeam|PrivateOrg|sample@example.invalid/);
  });

  it('retains an accessible disclosure and a safe fallback for unknown ranges', async () => {
    renderWithProviders(<DashboardPage />, { initialEntries: ['/dashboard?days=bad'] });
    expect(await screen.findByText('近 7 天暂无演练动态')).toBeVisible();
    const collapse = screen.getByRole('button', { name: '收起', expanded: true });
    const panel = document.getElementById(collapse.getAttribute('aria-controls')!);
    expect(panel).toBeVisible();
    fireEvent.click(collapse);
    expect(panel).not.toBeVisible();
    expect(button('展开')).toHaveAttribute('aria-expanded', 'false');
  });

  it('distinguishes a failed summary from an empty result without leaking details', async () => {
    fixtures.summary.mockRejectedValueOnce(new Error('private@example.invalid'));
    renderWithProviders(<DashboardPage />);
    expect(await screen.findByRole('alert')).toHaveTextContent('无法加载安全运营控制台');
    expect(document.body.innerHTML).not.toContain('private@example.invalid');
    fireEvent.click(button('重试'));
    expect(await screen.findByText('暂无近期演练')).toBeInTheDocument();
  });

  it('shows one notice when both overview requests fail and restores both sections on retry', async () => {
    fixtures.summary.mockRejectedValueOnce(new Error('private@example.invalid'));
    fixtures.readiness.mockRejectedValueOnce(new Error('private@example.invalid'));
    renderWithProviders(<DashboardPage />);
    expect(await screen.findByRole('alert')).toHaveTextContent('无法加载安全运营控制台');
    expect(document.body.innerHTML).not.toContain('private@example.invalid');
    fireEvent.click(button('重试'));
    expect(await screen.findByRole('region', { name: '数据概览' })).toBeVisible();
    expect(await screen.findByText('首次演练准备清单')).toBeVisible();
  });

  it('starts collapsed on a phone and remembers an explicit choice', async () => {
    const match = window.matchMedia.bind(window);
    vi.stubGlobal('matchMedia', (query: string) => ({ ...match(query), matches: query.includes('max-width') }));
    const { unmount } = renderWithProviders(<DashboardPage />);
    fireEvent.click(await screen.findByRole('button', { name: '展开', expanded: false }));
    unmount();
    renderWithProviders(<DashboardPage />);
    expect(await screen.findByRole('button', { name: '收起', expanded: true })).toBeVisible();
  });
});

describe('Template list and preview privacy', () => {
  it('shows subjects by default, hides them from list markup and titles when toggled on, and resets on remount', async () => {
    fixtures.list.mockResolvedValue({ ...empty, data: [row], total: 1 });
    const { container, unmount } = renderWithProviders(<TemplatesPage />);
    await screen.findByText(row.name);
    const toggle = button('隐藏列表主题');
    expect(toggle).toHaveAttribute('aria-pressed', 'false');
    expect(await screen.findByTitle(row.subject)).toHaveTextContent(row.subject);
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-pressed', 'true');
    await waitFor(() => expect(container.innerHTML).not.toContain(row.subject));
    expect(screen.getByText('主题已隐藏')).toBeVisible();
    fireEvent.click(toggle);
    expect(await screen.findByTitle(row.subject)).toHaveTextContent(row.subject);
    fireEvent.click(toggle);
    unmount();
    renderWithProviders(<TemplatesPage />);
    expect(await screen.findByTitle(row.subject)).toBeVisible();
  });

  it('does not expose exception text or show an empty state when a list fails', async () => {
    fixtures.list.mockRejectedValueOnce(new Error('private@example.invalid'));
    renderWithProviders(<TemplatesPage />);
    expect(await screen.findByRole('alert')).toHaveTextContent('无法加载邮件模板');
    expect(document.body.innerHTML).not.toContain('private@example.invalid');
    expect(screen.queryByText('暂无邮件模板')).toBeNull();
    fireEvent.click(button('重试'));
    expect(await screen.findByText('暂无邮件模板')).toBeVisible();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('keeps a stale list masked when privacy toggle is active and announces a failed refresh', async () => {
    fixtures.list.mockResolvedValueOnce({ ...empty, data: [row], total: 1 });
    const { queryClient } = renderWithProviders(<TemplatesPage />);
    expect(await screen.findByRole('table', { name: '邮件模板' })).toBeVisible();
    fireEvent.click(button('隐藏列表主题'));
    fixtures.list.mockRejectedValueOnce(new Error('private@example.invalid'));
    await queryClient.invalidateQueries({ queryKey: queryKeys.templates.all });
    expect(await screen.findByText('邮件模板刷新失败')).toBeVisible();
    expect(screen.getByText('主题已隐藏')).toBeVisible();
    expect(document.body.innerHTML).not.toMatch(/private@example.invalid|Hidden subject/);
  });

  it('preserves the filtered URL behind the new overlay', async () => {
    const { router } = renderWithProviders(<TemplatesPage />, { initialEntries: ['/templates?status=draft&page=2&q=book&new=1'] });
    expect(await screen.findByRole('dialog', { name: 'Placeholder' })).toBeVisible();
    expect(router.state.location.search).toBe('?status=draft&page=2&q=book');
    expect(await screen.findByText('未找到匹配结果')).toBeInTheDocument();
    expect(button('隐藏列表主题')).toHaveAttribute('aria-pressed', 'false');
  });

  it('describes the isolated frame and places its resource policy before all content', () => {
    const html = '<p>Read only</p>';
    renderWithProviders(<TemplatePreviewFrame srcDoc={html} className="w-full" />);
    const iframe = screen.getByTitle('邮件内容预览');
    expect(iframe).toHaveAttribute('sandbox', '');
    expect(iframe).toHaveAttribute('referrerpolicy', 'no-referrer');
    expect(iframe).toHaveAccessibleDescription(/阻止加载外部资源/);
    const doc = iframe.getAttribute('srcdoc')!;
    expect(doc).toMatch(/^<!doctype html><meta http-equiv="Content-Security-Policy"/);
    expect(doc).toContain("default-src 'none'; img-src data:");
    expect(doc).toContain("form-action 'none'");
    expect(doc.endsWith(html)).toBe(true);
  });

  it('returns focus to the opener and preserves active list privacy after Escape', async () => {
    const user = userEvent.setup();
    fixtures.list.mockResolvedValueOnce({ ...empty, data: [row], total: 1 });
    renderWithProviders(<TemplatesPage />);
    await screen.findByText(row.name);
    await user.click(button('隐藏列表主题'));
    const opener = await screen.findByRole('button', { name: '预览' });
    await user.click(opener);
    const dialog = await screen.findByRole('dialog', { name: row.name });
    expect(within(dialog).getByTitle('邮件内容预览')).toHaveAttribute('sandbox', '');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(opener).toHaveFocus());
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.body.innerHTML).not.toContain(row.subject);
  });
});
