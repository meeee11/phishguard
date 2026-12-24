import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { SiteDetailPage } from './SiteDetailPage';

vi.mock('@/api/content', () => ({ getScenario: vi.fn(), listScenarios: vi.fn() }));
vi.mock('@/api/system', () => ({ getGeoipStatus: vi.fn() }));
vi.mock('@/api/infra', () => ({
  getSite: vi.fn(), createSite: vi.fn(), updateSite: vi.fn(), deleteSite: vi.fn(), getSiteDeletionImpact: vi.fn(),
  listNetworkInterfaces: vi.fn(), checkPortAvailable: vi.fn(), startSite: vi.fn(), stopSite: vi.fn(),
  createSitePreviewLink: vi.fn(), getSiteTimeline: vi.fn(), getSiteTimelineTargets: vi.fn(), listSiteVisitLogs: vi.fn(),
  downloadSiteTimelineCsv: vi.fn(), downloadSiteVisitLogsCsv: vi.fn(), getSiteRoutes: vi.fn(), simulateSiteRequest: vi.fn(),
  listSiteAssets: vi.fn(), uploadSiteAsset: vi.fn(), deleteSiteAsset: vi.fn(), setSiteFavicon: vi.fn(), clearSiteFavicon: vi.fn(),
  getSiteCertificates: vi.fn(), uploadSiteCertificate: vi.fn(), deleteSiteCertificate: vi.fn(), getSiteTunnelStatus: vi.fn(),
  startSiteTunnel: vi.fn(), stopSiteTunnel: vi.fn(), createSiteTunnelPreviewLink: vi.fn(), installCloudflaredBinary: vi.fn(),
}));
vi.mock('@/lib/sse', () => ({ siteTopic: (id: string) => `site:${id}`, useLiveInvalidation: vi.fn(() => true) }));
vi.mock('@/lib/clipboard', () => ({
  copyWithToast: vi.fn(() => Promise.resolve(true)),
  useCopyFeedback: () => ({ copiedKey: null, setCopiedKey: vi.fn(), copy: vi.fn(() => Promise.resolve(undefined)) }),
}));

import { listScenarios } from '@/api/content';
import {
  createSitePreviewLink, getSite, getSiteCertificates, getSiteRoutes, getSiteTimeline,
  getSiteTimelineTargets, getSiteTunnelStatus, listSiteAssets, stopSite,
} from '@/api/infra';
import { getGeoipStatus } from '@/api/system';

const BASE_SITE = {
  id: 'site-1', name: 'SSO Portal', bind_addr: '0.0.0.0', port: 8443, serving_mode: 'port', scheme: 'https',
  hostnames: ['portal.corp.local'], scenario_id: 'sc-1', scenario_name: 'Corporate SSO',
  public_url: 'https://portal.corp.local:8443', favicon_asset_id: '', status: 'running', requests: 18,
  submissions: 4, created_at: 1700000000000, updated_at: 1700000000000,
};

describe('SiteDetailPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getSite).mockResolvedValue(BASE_SITE);
    vi.mocked(listScenarios).mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    vi.mocked(getGeoipStatus).mockResolvedValue({ installed: true, v4: { installed: true, ip_version: 4 }, v6: { installed: false, ip_version: 6 }, presets: [], intranet_zones: [], downloading: false });
    vi.mocked(getSiteTimeline).mockResolvedValue({ data: [], total: 0, page: 1, page_size: 20 });
    vi.mocked(getSiteTimelineTargets).mockResolvedValue({ targets: [] });
    vi.mocked(getSiteRoutes).mockResolvedValue([{ method: 'GET', path: '/r/:token', desc: 'Click tracking', type: 'tracking' }]);
    vi.mocked(listSiteAssets).mockResolvedValue({ assets: [] });
    vi.mocked(getSiteCertificates).mockResolvedValue([]);
    vi.mocked(getSiteTunnelStatus).mockResolvedValue({ site_id: 'site-1', state: 'stopped', binary_available: true, binary_source: 'managed', download_supported: true, downloading: false });
    vi.mocked(createSitePreviewLink).mockResolvedValue({ url: 'https://portal.corp.local:8443/?t=preview', expires_at: '2026-11-21T00:00:00Z' });
    vi.mocked(stopSite).mockResolvedValue({ status: 'stopped' });
  });

  it('renders site detail, generates preview link, stops site, and switches tabs', async () => {
    const user = userEvent.setup();
    renderWithProviders(<SiteDetailPage />, { initialEntries: ['/sites/site-1'], routePath: '/sites/:id' });

    expect(await screen.findByText('SSO Portal')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '生成预览链接' }));
    expect(await screen.findByText('https://portal.corp.local:8443/?t=preview')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '停止站点' }));
    await waitFor(() => expect(stopSite).toHaveBeenCalledWith('site-1'));

    await user.click(screen.getByRole('tab', { name: /路由/ }));
    expect(await screen.findByText('自定义路径前缀伪装')).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /策略/ }));
    expect(await screen.findByRole('button', { name: '执行模拟' })).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /证书|TLS/ }));
    expect(await screen.findByRole('button', { name: '上传自定义证书' })).toBeInTheDocument();
  });
});
