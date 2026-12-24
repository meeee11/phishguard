import { describe, expect, it, vi, beforeEach } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { ConfirmProvider } from '@/design-system';
import { I18nProvider } from '@/i18n';
import { BuilderPage } from './BuilderPage';

const mocks = vi.hoisted(() => ({
  getBuilderCatalog: vi.fn(),
  getBuilderDefaults: vi.fn(),
  checkMingw: vi.fn(),
  listRecipes: vi.fn(),
  listAgentProfiles: vi.fn(),
  listDeliveryProfiles: vi.fn(),
  listKeyring: vi.fn(),
  listListeners: vi.fn(),
  listAttachments: vi.fn(),
  listLlmConfigs: vi.fn(),
  updateAgentProfile: vi.fn(),
  createDeliveryProfile: vi.fn(),
}));

vi.mock('@/api/builder', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/builder')>();
  return {
    ...actual,
    getBuilderCatalog: mocks.getBuilderCatalog,
    getBuilderDefaults: mocks.getBuilderDefaults,
    checkMingw: mocks.checkMingw,
    listRecipes: mocks.listRecipes,
    listAgentProfiles: mocks.listAgentProfiles,
    listDeliveryProfiles: mocks.listDeliveryProfiles,
    listKeyring: mocks.listKeyring,
    updateAgentProfile: mocks.updateAgentProfile,
    createDeliveryProfile: mocks.createDeliveryProfile,
  };
});

vi.mock('@/api/beacon', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/beacon')>();
  return { ...actual, listListeners: mocks.listListeners };
});

vi.mock('@/api/content', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/content')>();
  return { ...actual, listAttachments: mocks.listAttachments };
});

vi.mock('@/api/system', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/system')>();
  return { ...actual, listLlmConfigs: mocks.listLlmConfigs };
});

function renderBuilder(initialUrl = '/builder') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <I18nProvider>
      <ConfirmProvider>
        <QueryClientProvider client={qc}>
          <MemoryRouter initialEntries={[initialUrl]}>
            <Routes>
              <Route path="/builder" element={<BuilderPage />} />
            </Routes>
          </MemoryRouter>
        </QueryClientProvider>
      </ConfirmProvider>
    </I18nProvider>,
  );
}

describe('BuilderPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mocks.getBuilderCatalog.mockResolvedValue({
      modules: [
        {
          id: 'system.identity', label: '系统身份', description: 'identity', version: 1, sdk_version: 1,
          fields: [
            { key: 'hostname', label: '主机名', type: 'string', canonical: true },
            { key: 'username', label: '用户名', type: 'string', canonical: true },
          ],
          params_schema: { type: 'object', properties: {} },
        },
      ],
      actions: [
        { type: 'collect', label: '采集', description: 'collect', params_schema: { type: 'object', properties: { instances: { type: 'array', items: { type: 'string' } } } } },
        { type: 'send', label: '回传', description: 'send', params_schema: { type: 'object', properties: { what: { type: 'string', enum: ['both', 'events', 'artifacts'], default: 'both' } } } },
      ],
      runtime_version: 'v2', body_formats: ['json', 'form'], wire_transports: ['https_post'],
      wire_artifact_modes: ['separate', 'multipart'], delivery_node_types: ['executable', 'document', 'text', 'shortcut'],
      delivery_containers: ['none', 'zip'], zip_encryptions: ['none', 'aes256'],
    });
    mocks.getBuilderDefaults.mockResolvedValue({
      agent_profile: {
        schema_version: 1, arch: 'x64',
        modules: [{ id: 'identity', type: 'system.identity', fields: ['hostname', 'username'] }],
        actions: [{ type: 'collect', params: { instances: ['identity'] } }, { type: 'send', params: { what: 'both' } }],
        wire: { transport: 'https_post', method: 'POST', path: '/', content_type: 'application/json', body_format: 'json', layout: { records: '$records' } },
      },
      delivery_profile: {
        schema_version: 1, entry: 'exe',
        nodes: [{ id: 'exe', type: 'executable', filename: 'report.exe', name_transform: 'rlo:pdf' }],
        container: { type: 'zip', filename: '{{target_label}}-pkg.zip', compression: 'deflate', encryption: 'aes256', password_mode: 'per_target' },
      },
    });
    mocks.checkMingw.mockResolvedValue({ ok: true, error: '', compiler: 'x86_64-w64-mingw32-g++' });
    mocks.listRecipes.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listAgentProfiles.mockResolvedValue({
      data: [{
        id: 'ap-1', name: 'Corp Agent', description: 'desc', revision: 1, schema_version: 1, arch: 'x64',
        config: {
          schema_version: 1, arch: 'x64',
          modules: [{ id: 'identity', type: 'system.identity', fields: ['hostname'] }],
          actions: [{ type: 'collect', params: { instances: ['identity'] } }, { type: 'send', params: { what: 'both' } }],
          wire: { transport: 'https_post', method: 'POST', path: '/', content_type: 'application/json', body_format: 'json', layout: { records: '$records' } },
        },
        created_at: 1, updated_at: 1,
      }],
      total: 1, page: 1, page_size: 100,
    });
    mocks.listDeliveryProfiles.mockResolvedValue({
      data: [{
        id: 'dp-1', name: 'Zip Bundle', description: 'zip pkg', revision: 1, schema_version: 1,
        config: {
          schema_version: 1, entry: 'exe',
          nodes: [{ id: 'exe', type: 'executable', filename: 'invoice.exe', name_transform: 'rlo:pdf' }],
          container: { type: 'zip', filename: '{{target_label}}-bundle.zip', compression: 'deflate', encryption: 'aes256', password_mode: 'per_target' },
        },
        created_at: 1, updated_at: 1,
      }],
      total: 1, page: 1, page_size: 100,
    });
    mocks.listKeyring.mockResolvedValue({ active_key_id: '0123456789abcdef', keys: [{ key_id: '0123456789abcdef', active: true }] });
    mocks.listListeners.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listAttachments.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 200 });
    mocks.listLlmConfigs.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.createDeliveryProfile.mockResolvedValue({
      id: 'dp-2', name: 'New Delivery', description: '', revision: 1, schema_version: 1,
      config: { schema_version: 1, entry: 'exe', nodes: [{ id: 'exe', type: 'executable', filename: 'a.exe' }] },
      created_at: 1, updated_at: 1,
    });
  });

  it('opens tab and applies filter from URL query params and shows RLO delivery tree preview', async () => {
    const user = userEvent.setup();
    renderBuilder('/builder?tab=deliveries&q=Zip');
    const item = await screen.findByText('Zip Bundle');
    await user.click(item);
    expect(await screen.findByText('alice@example.test-bundle.zip')).toBeInTheDocument();
    expect(screen.getAllByText('invoiceexe.pdf').length).toBeGreaterThanOrEqual(1);
  });

  it('resets editor kind when switching from agents tab to deliveries tab and supports visual/JSON toggle', async () => {
    const user = userEvent.setup();
    renderBuilder('/builder?tab=agents');
    const agentBtn = await screen.findByText('Corp Agent');
    await user.click(agentBtn);
    expect(screen.getByDisplayValue('Corp Agent')).toBeInTheDocument();
    // Visual editor shows catalog module & action pipeline
    expect(screen.getByText('系统身份')).toBeInTheDocument();

    // Switch to Advanced JSON mode and back to Visual mode
    await user.click(screen.getByRole('radio', { name: '高级 JSON' }));
    expect(await screen.findByText('JSON 有效')).toBeInTheDocument();
    await user.click(screen.getByRole('radio', { name: '可视化积木' }));
    expect(await screen.findByText('系统身份')).toBeInTheDocument();

    // Switch to Deliveries tab -> editor must switch to delivery mode, NOT keep ap-1
    await user.click(screen.getByRole('tab', { name: /交付配置/ }));
    await waitFor(() => {
      expect(screen.queryByDisplayValue('Corp Agent')).not.toBeInTheDocument();
    });
    const nameInput = screen.getByLabelText(/配置名称/);
    await user.type(nameInput, 'New Delivery');
    await user.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(() => {
      expect(mocks.createDeliveryProfile).toHaveBeenCalledTimes(1);
    });
    expect(mocks.updateAgentProfile).not.toHaveBeenCalled();
  });

  it('shows guided onboarding, opens quick wizard and recipe modal on Build Desk', async () => {
    const user = userEvent.setup();
    renderBuilder('/builder');
    expect(await screen.findByText('快速开始：3 步完成首次载荷构建')).toBeInTheDocument();
    expect(await screen.findByText('MinGW 就绪')).toBeInTheDocument();

    // Open Quick Wizard from primary CTA and step through Step 1 -> Step 2 -> Step 3
    const wizardBtns = screen.getAllByRole('button', { name: '向导快速创建' });
    await user.click(wizardBtns[0]!);
    expect(await screen.findByText('快速构建向导')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '下一步' }));
    expect(await screen.findByText(/复用已有交付配置/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '下一步' }));
    expect(await screen.findByText('选择反连监听节点')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '取消' }));

    // Open Recipe modal from secondary CTA
    const newRecipeBtns = screen.getAllByRole('button', { name: '新建配方' });
    await user.click(newRecipeBtns[0]!);
    expect(await screen.findByText('新建构建配方')).toBeInTheDocument();
  });
});
