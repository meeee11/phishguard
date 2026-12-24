import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import type { SiteService } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { SiteCallbacksTab } from './SiteCallbacksTab';

const mockApi = vi.hoisted(() => ({
  listSiteCallbacks: vi.fn(),
  updateSite: vi.fn(),
  deleteSiteCallback: vi.fn(),
  clearSiteCallbacks: vi.fn(),
}));
const mockToast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }));

vi.mock('@/api/infra', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/infra')>();
  return { ...actual, ...mockApi };
});
vi.mock('sonner', () => ({ toast: mockToast }));

const SITE: SiteService = {
  id: 'site-cb-1',
  name: 'Callback Lab',
  bind_addr: '0.0.0.0',
  port: 8443,
  serving_mode: 'port',
  scheme: 'https',
  hostnames: [],
  scenario_id: '',
  public_url: 'https://cb.corp.example',
  favicon_asset_id: '',
  status: 'running',
  config: {
    callback_capture: {
      enabled: true,
      max_per_minute: 120,
      rules: [{ path: '/cb/oauth', methods: ['GET'], token_param: 't' }],
    },
  },
  requests: 2,
  submissions: 0,
  created_at: 1700000000000,
  updated_at: 1700000000000,
};

describe('SiteCallbacksTab', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.clear();
    mockApi.updateSite.mockResolvedValue(SITE);
    mockApi.listSiteCallbacks.mockResolvedValue({
      data: [
        {
          id: 'cap-1',
          site_service_id: SITE.id,
          rule_path: '/cb/oauth',
          method: 'GET',
          request_path: '/cb/oauth',
          query_json: '{"code":"oa…54 (len:19)","state":"ok"}',
          headers_json: '{}',
          body_preview: '',
          body_bytes: 0,
          body_truncated: false,
          content_type: '',
          redacted_keys: ['code', 't'],
          source_ip: '203.0.113.9',
          user_agent: 'Mozilla/5.0',
          referer: 'https://sso.corp.example/',
          origin: '',
          campaign_id: 'camp-1',
          target_id: 'tgt-1',
          token_id: 'tok-1',
          target_email: 'alice@corp.example',
          attributed: true,
          created_at: 1700000010000,
        },
        {
          id: 'cap-2',
          site_service_id: SITE.id,
          rule_path: '/cb/cors/*',
          method: 'POST',
          request_path: '/cb/cors/exfil',
          query_json: '{}',
          headers_json: '{"Authorization":"Be…99 (len:32)"}',
          body_preview: '{"access_token":"ey…23 (len:48)","user":"bob"}',
          body_bytes: 512,
          body_truncated: true,
          content_type: 'application/json',
          redacted_keys: ['body:access_token', 'header:authorization'],
          source_ip: '203.0.113.10',
          user_agent: 'Mozilla/5.0',
          referer: '',
          origin: 'https://vuln.corp.example',
          attributed: false,
          created_at: 1700000020000,
        },
      ],
      total: 2,
      page: 1,
      page_size: 20,
      attributed_count: 1,
      unattributed_count: 1,
    });
  });

  it('adds CORS preset rule, saves config, and displays attributed & unattributed redacted captures', async () => {
    renderWithProviders(<SiteCallbacksTab site={SITE} />, { initialEntries: ['/sites/site-cb-1?tab=callbacks'] });

    expect(await screen.findByText('alice@corp.example')).toBeInTheDocument();
    expect(screen.getByText('无令牌留证')).toBeInTheDocument();
    expect(screen.getByText('Body 已截断')).toBeInTheDocument();

    // Save is disabled when pristine; adding a preset enables Save and Discard reverts it
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: 'CORS 跨域回传' }));
    expect(screen.getByRole('button', { name: '保存' })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: '放弃修改' }));
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled();

    // Add CORS preset and save
    fireEvent.click(screen.getByRole('button', { name: 'CORS 跨域回传' }));
    fireEvent.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => expect(mockApi.updateSite).toHaveBeenCalledTimes(1));
    const savedPayload = mockApi.updateSite.mock.calls[0]?.[1] as { config?: SiteService['config'] } | undefined;
    expect(savedPayload?.config?.callback_capture?.rules).toHaveLength(2);

    // Inspect unattributed capture detail sheet
    const detailButtons = screen.getAllByRole('button', { name: '查看详情' });
    fireEvent.click(detailButtons[1]!);
    expect(await screen.findByText('以下敏感字段已在服务端落盘前自动脱敏')).toBeInTheDocument();
    expect(screen.getByText('body:access_token')).toBeInTheDocument();
  });
});
