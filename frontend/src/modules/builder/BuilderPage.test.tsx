/* eslint-disable @typescript-eslint/require-await, @typescript-eslint/no-unsafe-member-access, @typescript-eslint/no-unsafe-assignment, @typescript-eslint/no-unnecessary-type-assertion */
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
  getBuilderSchema: vi.fn(),
  checkMingw: vi.fn(),
  listProfiles: vi.fn(),
  listRecipes: vi.fn(),
  listRevisions: vi.fn(),
  getRevision: vi.fn(),
  diffRevisions: vi.fn(),
  restoreRevision: vi.fn(),
  listKeyring: vi.fn(),
  listListeners: vi.fn(),
  listAttachments: vi.fn(),
  listLlmConfigs: vi.fn(),
  createProfile: vi.fn(),
  updateProfile: vi.fn(),
  deleteProfile: vi.fn(),
  createRecipe: vi.fn(),
  updateRecipe: vi.fn(),
  deleteRecipe: vi.fn(),
  checkBuild: vi.fn(),
  aiDraft: vi.fn(),
  generateSource: vi.fn(),
}));

vi.mock('@/api/builder', async importOriginal => {
  const actual = await importOriginal<typeof import('@/api/builder')>();
  return {
    ...actual,
    getBuilderCatalog: mocks.getBuilderCatalog,
    getBuilderDefaults: mocks.getBuilderDefaults,
    getBuilderSchema: mocks.getBuilderSchema,
    checkMingw: mocks.checkMingw,
    listProfiles: mocks.listProfiles,
    listRecipes: mocks.listRecipes,
    listRevisions: mocks.listRevisions,
    getRevision: mocks.getRevision,
    diffRevisions: mocks.diffRevisions,
    restoreRevision: mocks.restoreRevision,
    listKeyring: mocks.listKeyring,
    createProfile: mocks.createProfile,
    updateProfile: mocks.updateProfile,
    deleteProfile: mocks.deleteProfile,
    createRecipe: mocks.createRecipe,
    updateRecipe: mocks.updateRecipe,
    deleteRecipe: mocks.deleteRecipe,
    checkBuild: mocks.checkBuild,
    aiDraft: mocks.aiDraft,
    generateSource: mocks.generateSource,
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

const customBehaviorConfig = {
  schema_version: 4 as const,
  modules: [],
  actions: [],
  runtime: {},
  source_mode: 'custom' as const,
  custom_source: '#include "agent_runtime.h"\nint main() { return 0; }\n',
};
const packagingConfig = {
  schema_version: 4 as const,
  metadata: {},
  delivery: {
    schema_version: 4,
    entry: 'exe',
    nodes: [{ id: 'exe', type: 'executable', filename: 'invoice.exe', name_transform: 'rlo:pdf' }],
  },
};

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

describe('BuilderPage v4', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    let behaviors: Array<Record<string, unknown>> = [];
    mocks.getBuilderCatalog.mockResolvedValue({
      modules: [],
      actions: [],
      runtime_version: 'agent-runtime-v4.0',
      codecs: ['raw', 'json_b64', 'form_b64'],
      transports: ['https_post'],
      delivery_node_types: ['executable', 'document', 'text', 'shortcut'],
      delivery_containers: ['none', 'zip'],
      zip_encryptions: ['none', 'aes256'],
      builtin_transports: [{
        schema_version: 4, builtin: true, transport: 'https_post', method: 'POST',
        path: '/api/v1/telemetry', codec: 'raw',
        response: { max_retries: 3, base_backoff_ms: 1000, max_backoff_ms: 30000, jitter: true },
      }],
    });
    mocks.getBuilderDefaults.mockResolvedValue({
      behavior_profile: customBehaviorConfig,
      transport_profile: {
        schema_version: 4, transport: 'https_post', method: 'POST', path: '/api/v1/telemetry', codec: 'raw',
        response: { max_retries: 3, base_backoff_ms: 1000, max_backoff_ms: 30000, jitter: true },
      },
      packaging_profile: packagingConfig,
      recipe: {},
      builtin_transports: [],
    });
    mocks.getBuilderSchema.mockImplementation(async (kind: string) => ({
      $schema: 'https://json-schema.org/draft/2020-12/schema',
      type: 'object',
      required: kind === 'behavior' ? ['schema_version', 'modules', 'actions'] : kind === 'recipe' ? ['name', 'arch', 'refs'] : kind === 'packaging' ? ['schema_version', 'delivery'] : ['schema_version', 'codec'],
      properties: kind === 'transport' ? { codec: { enum: ['raw', 'json_b64', 'form_b64'] } } : {},
    }));
    mocks.checkMingw.mockResolvedValue({ ok: true, error: '', compiler: 'x86_64-w64-mingw32-g++' });
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') return { data: behaviors, total: behaviors.length, page: 1, page_size: 100 };
      if (kind === 'packaging') {
        return {
          data: [{ id: 'pkg-1', kind: 'packaging', name: 'Zip Bundle', description: '', revision: 1, schema_version: 4, config: packagingConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.listRecipes.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listRevisions.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listKeyring.mockResolvedValue({ active_key_id: 'key-active', keys: [{ key_id: 'key-active', active: true }] });
    mocks.listListeners.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listAttachments.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 200 });
    mocks.listLlmConfigs.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.createProfile.mockImplementation(async (kind: string, body: { name: string; config: unknown }) => {
      const rec = { id: 'beh-1', kind, name: body.name, description: '', revision: 1, schema_version: 4, config: body.config, created_at: 1, updated_at: 1 };
      if (kind === 'behavior') behaviors = [rec as Record<string, unknown>];
      return rec;
    });
    mocks.updateProfile.mockImplementation(async (_kind: string, id: string, body: { name: string; config: unknown }) => ({
      id, kind: 'behavior', name: body.name, description: '', revision: 2, schema_version: 4, config: body.config, created_at: 1, updated_at: 1,
    }));
    mocks.generateSource.mockResolvedValue({
      source: '#include "agent_runtime.h"\nint main() { if (!agentrt::load_config()) return 11; return 0; }\n',
    });
  });

  it('renders dedicated tabs and saves a custom C++ behavior profile', async () => {
    const user = userEvent.setup();
    renderBuilder('/builder');
    expect(await screen.findByText('MinGW 就绪')).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /配方与构建/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /行为配置/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /外观包装/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /传输配置/ })).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /行为配置/ }));
    expect(await screen.findByText('自定义 C++17 源码')).toBeInTheDocument();
    // Declarative block builder toggle is removed from Behavior tab.
    expect(screen.queryByRole('radio', { name: '可视化积木' })).not.toBeInTheDocument();

    await user.type(screen.getByLabelText(/配置名称/), 'Corp Cpp Agent');
    await user.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(() => {
      expect(mocks.createProfile).toHaveBeenCalledTimes(1);
    });
    expect(mocks.createProfile.mock.calls[0]![0]).toBe('behavior');
    expect(mocks.createProfile.mock.calls[0]![1].name).toBe('Corp Cpp Agent');
    expect(mocks.createProfile.mock.calls[0]![1].config.source_mode).toBe('custom');
    expect(mocks.createProfile.mock.calls[0]![1].config.custom_source).toContain('agentrt::load_config');
  });

  it('loads a recipe, shows pinned upgrade hint, and saves the upgraded revision without silent repinning', async () => {
    const user = userEvent.setup();
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return {
          data: [{ id: 'beh-1', kind: 'behavior', name: 'Corp Agent', description: '', revision: 3, schema_version: 4, config: customBehaviorConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      if (kind === 'packaging') {
        return {
          data: [{ id: 'pkg-1', kind: 'packaging', name: 'Zip Bundle', description: '', revision: 1, schema_version: 4, config: packagingConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.listRecipes.mockResolvedValue({
      data: [{
        id: 'rec-1', name: 'Prod Recipe', description: '', revision: 2, arch: 'x64',
        refs: {
          behavior: { id: 'beh-1', revision: 1, pin: 'pinned' },
          packaging: { id: 'pkg-1', revision: 1, pin: 'pinned' },
          transport: { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' },
        },
        endpoint: { listener_id: '', callback_host: '127.0.0.1', callback_port: 443 },
        output_name: 'report.exe', created_at: 1, updated_at: 1,
      }],
      total: 1, page: 1, page_size: 100,
    });
    mocks.updateRecipe.mockResolvedValue({
      id: 'rec-1', name: 'Prod Recipe', description: '', revision: 3, arch: 'x64',
      refs: {
        behavior: { id: 'beh-1', revision: 3, pin: 'pinned' },
        packaging: { id: 'pkg-1', revision: 1, pin: 'pinned' },
        transport: { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' },
      },
      endpoint: { listener_id: '', callback_host: '127.0.0.1', callback_port: 443 },
      output_name: 'report.exe', created_at: 1, updated_at: 1,
    });

    renderBuilder('/builder');
    expect(await screen.findByDisplayValue('Prod Recipe')).toBeInTheDocument();
    const upgradeBtn = await screen.findByRole('button', { name: '当前钉住 r1 · 最新 r3' });
    await user.click(upgradeBtn);
    await user.click(screen.getByRole('button', { name: '更新配方' }));
    await waitFor(() => expect(mocks.updateRecipe).toHaveBeenCalledTimes(1));
    const body = mocks.updateRecipe.mock.calls[0]![1];
    expect(body.refs.behavior).toEqual({ id: 'beh-1', revision: 3, pin: 'pinned' });
    expect(body.refs.packaging).toEqual({ id: 'pkg-1', revision: 1, pin: 'pinned' });
    expect(body.expected_revision).toBe(2);
  });

  it('opens revision history drawer from Behavior tab and shows diffs', async () => {
    const user = userEvent.setup();
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return {
          data: [{ id: 'beh-1', kind: 'behavior', name: 'Corp Agent', description: '', revision: 2, schema_version: 4, config: customBehaviorConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      if (kind === 'packaging') return { data: [], total: 0, page: 1, page_size: 100 };
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.listRevisions.mockResolvedValue({
      data: [
        { kind: 'behavior', resource_id: 'beh-1', revision: 2, name: 'Corp Agent', description: '', content_sha256: 'bbbb', config: customBehaviorConfig, note: 'update cpp', created_at: 2 },
        { kind: 'behavior', resource_id: 'beh-1', revision: 1, name: 'Corp Agent', description: '', content_sha256: 'aaaa', config: customBehaviorConfig, note: 'init', created_at: 1 },
      ],
      total: 2, page: 1, page_size: 100,
    });
    mocks.diffRevisions.mockResolvedValue({
      kind: 'behavior', id: 'beh-1', from: 1, to: 2,
      changes: [{ op: 'replace', path: '/custom_source', from: 'old', to: 'new' }],
    });

    renderBuilder('/builder?tab=agents');
    expect(await screen.findByDisplayValue('Corp Agent')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '版本历史' }));
    expect(await screen.findByText(/版本历史 · Corp Agent/)).toBeInTheDocument();
    expect(await screen.findByText(/字段差异/)).toBeInTheDocument();
    expect(await screen.findByText('/custom_source')).toBeInTheDocument();
  });

  it('honors listener deep link and deduplicates builtin transport options across Recipe and Transport tabs', async () => {
    const user = userEvent.setup();
    mocks.listListeners.mockResolvedValue({
      data: [{
        id: 'lis-deep', name: 'Deep C2', bind_addr: '0.0.0.0', callback_host: 'c2.deep.test',
        port: 9443, codec_mode: 'auto', status: 'running', created_at: 1, updated_at: 1,
      }],
      total: 1, page: 1, page_size: 100,
    });
    const transportBase = {
      schema_version: 4 as const, transport: 'https_post', method: 'POST', path: '/api/v1/telemetry', codec: 'raw' as const,
      response: { max_retries: 3, base_backoff_ms: 1000, max_backoff_ms: 30000, jitter: true },
    };
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'transport') {
        return {
          data: [
            { id: 'builtin-https-raw@v1', kind: 'transport', name: '内置 HTTPS (raw)', description: '', revision: 1, builtin: true, schema_version: 4, config: transportBase, created_at: 1, updated_at: 1 },
            { id: 'custom-tr', kind: 'transport', name: 'Custom Transport', description: '', revision: 2, builtin: false, schema_version: 4, config: transportBase, created_at: 1, updated_at: 1 },
          ],
          total: 2, page: 1, page_size: 100,
        };
      }
      if (kind === 'behavior') return { data: [], total: 0, page: 1, page_size: 100 };
      if (kind === 'packaging') return { data: [], total: 0, page: 1, page_size: 100 };
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    renderBuilder('/builder?listener=lis-deep');
    await waitFor(() => {
      expect(screen.getByRole('combobox', { name: '监听节点' })).toHaveTextContent(/Deep C2/);
    });

    const combo = await screen.findByRole('combobox', { name: '选择传输配置' });
    await user.click(combo);
    const options = await screen.findAllByRole('option');
    expect(options.filter(o => /内置默认 HTTPS · raw/.test(o.textContent ?? '')).length).toBe(1);
    expect(options.some(o => /Custom Transport/.test(o.textContent ?? ''))).toBe(true);
    await user.click(options.find(o => /内置默认 HTTPS · raw/.test(o.textContent ?? ''))!);

    await user.click(screen.getByRole('tab', { name: /传输配置/ }));
    expect(await screen.findByRole('button', { name: '基于此预设新建自定义配置' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '保存传输配置' })).not.toBeInTheDocument();
    await user.click(screen.getByText('Custom Transport'));
    expect(await screen.findByRole('button', { name: '保存传输配置' })).toBeInTheDocument();
  });

  it('applies listener deep link only once and does not overwrite listener when switching recipes', async () => {
    const user = userEvent.setup();
    mocks.listListeners.mockResolvedValue({
      data: [
        { id: 'lis-deep', name: 'Deep C2', bind_addr: '0.0.0.0', callback_host: 'c2.deep.test', port: 9443, codec_mode: 'auto', status: 'running', created_at: 1, updated_at: 1 },
        { id: 'lis-two', name: 'Second C2', bind_addr: '0.0.0.0', callback_host: 'c2.two.test', port: 8443, codec_mode: 'auto', status: 'running', created_at: 2, updated_at: 2 },
      ],
      total: 2, page: 1, page_size: 100,
    });
    mocks.listRecipes.mockResolvedValue({
      data: [
        {
          id: 'rec-1', name: 'Recipe One', description: '', revision: 1, arch: 'x64',
          refs: { behavior: { id: 'beh-1', revision: 1, pin: 'pinned' }, packaging: { id: 'pkg-1', revision: 1, pin: 'pinned' }, transport: { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' } },
          endpoint: { listener_id: '', callback_host: '', callback_port: 0 }, output_name: 'one.exe', created_at: 1, updated_at: 1,
        },
        {
          id: 'rec-2', name: 'Recipe Two', description: '', revision: 1, arch: 'x64',
          refs: { behavior: { id: 'beh-1', revision: 1, pin: 'pinned' }, packaging: { id: 'pkg-1', revision: 1, pin: 'pinned' }, transport: { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' } },
          endpoint: { listener_id: 'lis-two', callback_host: '', callback_port: 0 }, output_name: 'two.exe', created_at: 2, updated_at: 2,
        },
      ],
      total: 2, page: 1, page_size: 100,
    });
    renderBuilder('/builder?listener=lis-deep');
    expect(await screen.findByDisplayValue('Recipe One')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole('combobox', { name: '监听节点' })).toHaveTextContent(/Deep C2/);
    });

    const recipeCombo = screen.getByRole('combobox', { name: '选择已有配方' });
    await user.click(recipeCombo);
    await user.click(await screen.findByRole('option', { name: /Recipe Two/ }));
    expect(await screen.findByDisplayValue('Recipe Two')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole('combobox', { name: '监听节点' })).toHaveTextContent(/Second C2/);
    });
  });

  it('generates C++ source via AI modal, shows legacy notice, saves PE version_info, and opens Keyring modal', async () => {
    const user = userEvent.setup();
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return {
          data: [{
            id: 'beh-legacy', kind: 'behavior', name: 'Old Declarative', description: '', revision: 1, schema_version: 4,
            config: { schema_version: 4, source_mode: 'declarative', modules: [], actions: [] }, created_at: 1, updated_at: 1,
          }],
          total: 1, page: 1, page_size: 100,
        };
      }
      if (kind === 'packaging') {
        return {
          data: [{ id: 'pkg-1', kind: 'packaging', name: 'Zip Bundle', description: '', revision: 1, schema_version: 4, config: packagingConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      return { data: [], total: 0, page: 1, page_size: 100 };
    });

    renderBuilder('/builder?tab=behavior');
    expect(await screen.findByText(/当前配置为历史声明式格式/)).toBeInTheDocument();

    // 1) Open AI C++ generator modal, generate and adopt candidate source.
    await user.click(screen.getByRole('button', { name: 'AI 生成 C++ 源码' }));
    const promptBox = await screen.findByLabelText(/配置需求描述/);
    await user.type(promptBox, 'minimal config load check');
    await user.click(screen.getByRole('button', { name: '生成草稿' }));
    await waitFor(() => expect(mocks.generateSource).toHaveBeenCalledTimes(1));
    await user.click(await screen.findByRole('button', { name: '采纳替换' }));

    // 2) Switch to Packaging tab, expand PE version_info, fill product_name, and save.
    await user.click(screen.getByRole('tab', { name: /外观包装/ }));
    await user.click(await screen.findByText('PE 版本信息'));
    const productInput = await screen.findByLabelText('产品名称');
    await user.type(productInput, 'Acme Reader');
    await user.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(() => expect(mocks.updateProfile).toHaveBeenCalledTimes(1));
    const savedPkg = mocks.updateProfile.mock.calls[0]![2].config as {
      metadata?: { version_info?: { product_name?: string } };
    };
    expect(savedPkg.metadata?.version_info?.product_name).toBe('Acme Reader');

    // 3) Open Keyring management modal from header.
    await user.click(screen.getByRole('button', { name: '密钥环管理' }));
    expect(await screen.findByText('信封加密密钥环 (ECDH P-256)')).toBeInTheDocument();
    expect(screen.getByText('key-active')).toBeInTheDocument();
  });
});
