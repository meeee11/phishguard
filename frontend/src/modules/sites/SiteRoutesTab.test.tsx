import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import type { SiteConfig, SiteService } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { SiteRoutesTab } from './SiteRoutesTab';

const mockInfraApi = vi.hoisted(() => ({
  getSiteRoutes: vi.fn(),
  updateSite: vi.fn(),
}));
const mockContentApi = vi.hoisted(() => ({
  listScenarios: vi.fn(),
}));
const mockToast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }));

vi.mock('@/api/infra', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/infra')>();
  return { ...actual, ...mockInfraApi };
});
vi.mock('@/api/content', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/content')>();
  return { ...actual, ...mockContentApi };
});
vi.mock('sonner', () => ({ toast: mockToast }));

function makeSite(config?: SiteConfig): SiteService {
  return {
    id: 'site-routes-1',
    name: 'Portal Site',
    bind_addr: '0.0.0.0',
    port: 8443,
    serving_mode: 'port',
    scheme: 'https',
    hostnames: [],
    scenario_id: 'sc-1',
    public_url: 'https://portal.corp.example',
    favicon_asset_id: '',
    status: 'running',
    config: config ?? {},
    requests: 0,
    submissions: 0,
    created_at: 1700000000000,
    updated_at: 1700000000000,
  };
}

describe('SiteRoutesTab — EntryLinkSection', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.clear();
    mockInfraApi.getSiteRoutes.mockResolvedValue([
      { path: '/login', method: 'GET', desc: 'Login', type: 'scenario_page' },
    ]);
    mockContentApi.listScenarios.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mockInfraApi.updateSite.mockImplementation((_id: string, body: { config?: SiteConfig }) =>
      Promise.resolve(makeSite(body.config)),
    );
  });

  it('enables entry links, upserts presets without duplicates, and omits url_param in cookie mode', async () => {
    renderWithProviders(<SiteRoutesTab site={makeSite()} />, { initialEntries: ['/sites/site-routes-1?tab=routes'] });

    const toggle = screen.getByRole('switch', { name: '启用入口链接格式（替代 /r/{token}）' });
    fireEvent.click(toggle);

    const statePreset = screen.getByRole('button', { name: 'SSO state 预设' });
    const pathPreset = screen.getByRole('button', { name: '路径短链预设' });
    fireEvent.click(statePreset);
    fireEvent.click(statePreset); // clicking twice must upsert instead of creating a duplicate
    fireEvent.click(pathPreset);

    const nameInputs = screen.getAllByPlaceholderText('格式名（如 default）');
    expect(nameInputs).toHaveLength(2);
    expect(await screen.findByText('https://portal.corp.example/login?state=k8m2p9x4')).toBeInTheDocument();
    expect(screen.getByText('https://portal.corp.example/sso/k8m2p9x4')).toBeInTheDocument();
    expect(screen.getByText('{{.ClickURL}}')).toBeInTheDocument();
    expect(screen.getByText('{{.ClickURL:path}}')).toBeInTheDocument();

    // Switch to Cookie mode -> URL param input hides and url_param is omitted from patch
    fireEvent.click(screen.getByRole('radio', { name: 'Cookie' }));
    expect(screen.queryByPlaceholderText('t')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(() => expect(mockInfraApi.updateSite).toHaveBeenCalledTimes(1));

    const payload = mockInfraApi.updateSite.mock.calls[0]?.[1] as { config?: SiteConfig } | undefined;
    expect(payload?.config?.entry_link).toEqual({
      enabled: true,
      session_mode: 'cookie',
      formats: {
        default: '{entry}?state={token}',
        path: '/sso/{token}',
      },
    });
  });

  it('blocks saving when duplicate names or incomplete rows exist, then clears entry_link when disabled', async () => {
    const initialSite = makeSite({
      entry_link: {
        enabled: true,
        session_mode: 'url',
        url_param: 'state',
        formats: { default: '{entry}?state={token}' },
      },
    });
    renderWithProviders(<SiteRoutesTab site={initialSite} />, { initialEntries: ['/sites/site-routes-1?tab=routes'] });

    // Add a new row with the same name but empty template -> triggers both duplicate and incomplete warnings
    fireEvent.click(screen.getByRole('button', { name: '添加格式' }));
    const nameInputs = screen.getAllByPlaceholderText('格式名（如 default）');
    fireEvent.change(nameInputs[1]!, { target: { value: 'default' } });

    expect(screen.getByText('存在重复的入口链接格式名 “default”，请去重后再保存。')).toBeInTheDocument();
    expect(screen.getByText('存在未填写完整的入口链接格式行，请补全格式名与模板或删除空行。')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '保存配置' })).toBeDisabled();

    // Disable entry_link -> validation errors disappear and saving clears entry_link
    fireEvent.click(screen.getByRole('switch', { name: '启用入口链接格式（替代 /r/{token}）' }));
    const saveBtn = screen.getByRole('button', { name: '保存配置' });
    expect(saveBtn).toBeEnabled();
    fireEvent.click(saveBtn);

    await waitFor(() => expect(mockInfraApi.updateSite).toHaveBeenCalledTimes(1));
    const payload = mockInfraApi.updateSite.mock.calls[0]?.[1] as { config?: SiteConfig } | undefined;
    expect(payload?.config?.entry_link).toBeUndefined();
  });
});
