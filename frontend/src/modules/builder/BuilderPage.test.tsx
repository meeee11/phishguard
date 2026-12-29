/* eslint-disable @typescript-eslint/require-await, @typescript-eslint/no-unsafe-member-access, @typescript-eslint/no-unsafe-assignment, @typescript-eslint/no-unnecessary-type-assertion */
import { describe, expect, it, vi, beforeEach } from 'vitest';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { renderWithProviders } from '@/test/renderWithProviders';
import { BuilderPage } from './BuilderPage';
import { parseHeaderSymbols, sampleDeliveryPath, schemaValidationErrors } from './builderShared';

const mocks = vi.hoisted(() => ({
  getBuilderCatalog: vi.fn(),
  getBuilderDefaults: vi.fn(),
  getBuilderSchema: vi.fn(),
  checkMingw: vi.fn(),
  listProfiles: vi.fn(),
  getProfile: vi.fn(),
  listRecipes: vi.fn(),
  listRevisions: vi.fn(),
  getRevision: vi.fn(),
  diffRevisions: vi.fn(),
  restoreRevision: vi.fn(),
  listKeyring: vi.fn(),
  listRuntimeHeaders: vi.fn(),
  createRuntimeHeader: vi.fn(),
  updateRuntimeHeader: vi.fn(),
  deleteRuntimeHeader: vi.fn(),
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
    getProfile: mocks.getProfile,
    listRecipes: mocks.listRecipes,
    listRevisions: mocks.listRevisions,
    getRevision: mocks.getRevision,
    diffRevisions: mocks.diffRevisions,
    restoreRevision: mocks.restoreRevision,
    listKeyring: mocks.listKeyring,
    listRuntimeHeaders: mocks.listRuntimeHeaders,
    createRuntimeHeader: mocks.createRuntimeHeader,
    updateRuntimeHeader: mocks.updateRuntimeHeader,
    deleteRuntimeHeader: mocks.deleteRuntimeHeader,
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
  return renderWithProviders(<BuilderPage />, { initialEntries: [initialUrl], routePath: '/builder' });
}

describe('BuilderPage v4', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    let behaviors: Array<Record<string, unknown>> = [];
    mocks.getBuilderCatalog.mockResolvedValue({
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
      additionalProperties: false,
      required: kind === 'behavior' ? ['schema_version', 'custom_source'] : kind === 'recipe' ? ['name', 'arch', 'refs'] : kind === 'packaging' ? ['schema_version', 'delivery'] : ['schema_version', 'codec'],
      properties: kind === 'behavior'
        ? {
            schema_version: { type: 'integer', const: 4 }, custom_source: { type: 'string', minLength: 1 },
            files: { type: 'array' }, compile: { type: 'object' },
          }
        : kind === 'recipe'
          ? {
              name: { type: 'string', minLength: 1 },
              description: { type: 'string' },
              arch: { type: 'string', enum: ['x64', 'x86'] },
              refs: { type: 'object' },
              endpoint: { type: 'object' },
              output_name: { type: 'string' },
            }
          : kind === 'packaging'
            ? { schema_version: { type: 'integer', const: 4 }, metadata: { type: 'object' }, delivery: { type: 'object' } }
            : { schema_version: { type: 'integer', const: 4 }, builtin: { type: 'boolean' }, transport: { type: 'string' }, method: { type: 'string' }, path: { type: 'string' }, headers: { type: 'object' }, user_agent: { type: 'string' }, codec: { enum: ['raw', 'json_b64', 'form_b64'] }, response: { type: 'object' } },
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
    mocks.getProfile.mockResolvedValue({});
    mocks.listRecipes.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listRevisions.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listKeyring.mockResolvedValue({ active_key_id: 'key-active', keys: [{ key_id: 'key-active', active: true }] });
    mocks.listRuntimeHeaders.mockResolvedValue({
      builtin: [
        {
          name: 'agent_runtime.h',
          description: 'Runtime entry',
          builtin: true,
          content: '#pragma once\nnamespace agentrt {\nstruct ConfigPayload { bool loaded = false; };\ninline bool load_config() { return true; }\n}\n',
        },
        {
          name: 'agent_win.h',
          description: 'Win32 helpers',
          builtin: true,
          content: '#pragma once\nnamespace agentrt {\ninline std::string get_hostname() { return "host"; }\n}\n',
        },
      ],
      custom: [],
    });
    mocks.createRuntimeHeader.mockImplementation(async (body: { name: string; description?: string; content: string }) => ({
      name: body.name, description: body.description ?? '', content: body.content, builtin: false, created_at: 1, updated_at: 1,
    }));
    mocks.updateRuntimeHeader.mockImplementation(async (name: string, body: { description?: string; content: string }) => ({
      name, description: body.description ?? '', content: body.content, builtin: false, created_at: 1, updated_at: 2,
    }));
    mocks.deleteRuntimeHeader.mockResolvedValue(undefined);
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
    expect(screen.getByRole('tab', { name: /生成方案/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /源码模板/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /打包方式/ })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: /回连方式/ })).toBeInTheDocument();

    await user.click(screen.getByRole('tab', { name: /源码模板/ }));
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
    expect(mocks.createProfile.mock.calls[0]![1].config).toEqual({
      schema_version: 4,
      custom_source: expect.stringContaining('agentrt::load_config'),
    });
  });

  it('loads a recipe using latest revisions without pin controls and supports searching recipes without a bogus All option', async () => {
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
      data: [
        {
          id: 'rec-1', name: 'Prod Recipe', description: '', revision: 2, arch: 'x64',
          refs: {
            behavior: { id: 'beh-1', revision: 1, pin: 'pinned' },
            packaging: { id: 'pkg-1', revision: 1, pin: 'pinned' },
            transport: { id: 'builtin-https-raw@v1', revision: 1, pin: 'pinned' },
          },
          endpoint: { listener_id: '', callback_host: '127.0.0.1', callback_port: 443 },
          output_name: 'report.exe', created_at: 1, updated_at: 1,
        },
        {
          id: 'rec-2', name: 'Finance Audit', description: 'Q4', revision: 1, arch: 'x64',
          refs: {
            behavior: { id: 'beh-1', revision: 0, pin: 'latest' },
            packaging: { id: 'pkg-1', revision: 0, pin: 'latest' },
            transport: { id: 'builtin-https-raw@v1', revision: 0, pin: 'latest' },
          },
          endpoint: { listener_id: '', callback_host: '127.0.0.1', callback_port: 443 },
          output_name: 'finance.exe', created_at: 2, updated_at: 2,
        },
      ],
      total: 2, page: 1, page_size: 100,
    });
    mocks.updateRecipe.mockResolvedValue({
      id: 'rec-1', name: 'Prod Recipe Updated', description: '', revision: 3, arch: 'x64',
      refs: {
        behavior: { id: 'beh-1', revision: 0, pin: 'latest' },
        packaging: { id: 'pkg-1', revision: 0, pin: 'latest' },
        transport: { id: 'builtin-https-raw@v1', revision: 0, pin: 'latest' },
      },
      endpoint: { listener_id: '', callback_host: '127.0.0.1', callback_port: 443 },
      output_name: 'report.exe', created_at: 1, updated_at: 1,
    });

    renderBuilder('/builder');
    expect(await screen.findByDisplayValue('Prod Recipe')).toBeInTheDocument();
    // Pin controls & upgrade button are removed; latest revision badge (r3) is shown directly.
    expect(screen.queryByText('钉住')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /当前钉住/ })).not.toBeInTheDocument();

    // Open recipe Combobox -> no bogus "全部" option, typing filters live.
    await user.click(screen.getByRole('combobox', { name: '选择已有方案' }));
    expect(screen.queryByRole('option', { name: '全部' })).not.toBeInTheDocument();
    const searchInput = await screen.findByPlaceholderText('搜索方案名称 / 文件名…');
    await user.type(searchInput, 'Finance');
    expect(await screen.findByRole('option', { name: /Finance Audit/ })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /Prod Recipe/ })).not.toBeInTheDocument();
    await user.keyboard('{Escape}');

    // Saving recipe always persists pin: 'latest'.
    const nameInput = screen.getByDisplayValue('Prod Recipe');
    await user.clear(nameInput);
    await user.type(nameInput, 'Prod Recipe Updated');
    await user.click(screen.getByRole('button', { name: '更新方案' }));
    await waitFor(() => expect(mocks.updateRecipe).toHaveBeenCalledTimes(1));
    const body = mocks.updateRecipe.mock.calls[0]![1];
    expect(body.refs.behavior).toEqual({ id: 'beh-1', revision: 0, pin: 'latest' });
    expect(body.refs.packaging).toEqual({ id: 'pkg-1', revision: 0, pin: 'latest' });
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

    const combo = await screen.findByRole('combobox', { name: '选择回连方式' });
    await user.click(combo);
    const options = await screen.findAllByRole('option');
    expect(options.filter(o => /内置默认 HTTPS · raw/.test(o.textContent ?? '')).length).toBe(1);
    expect(options.some(o => /Custom Transport/.test(o.textContent ?? ''))).toBe(true);
    await user.click(options.find(o => /内置默认 HTTPS · raw/.test(o.textContent ?? ''))!);

    await user.click(screen.getByRole('tab', { name: /回连方式/ }));
    expect(await screen.findByRole('button', { name: '基于此预设新建自定义配置' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '保存回连方式' })).not.toBeInTheDocument();
    await user.click(screen.getByText('Custom Transport'));
    expect(await screen.findByRole('button', { name: '保存回连方式' })).toBeInTheDocument();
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

    const recipeCombo = screen.getByRole('combobox', { name: '选择已有方案' });
    await user.click(recipeCombo);
    await user.click(await screen.findByRole('option', { name: /Recipe Two/ }));
    expect(await screen.findByDisplayValue('Recipe Two')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole('combobox', { name: '监听节点' })).toHaveTextContent(/Second C2/);
    });
  });

  it('generates C++ source via AI modal, saves PE version_info, and opens Keyring modal', async () => {
    const user = userEvent.setup();
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return {
          data: [{ id: 'beh-1', kind: 'behavior', name: 'Corp Agent', description: '', revision: 1, schema_version: 4, config: customBehaviorConfig, created_at: 1, updated_at: 1 }],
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
    expect(await screen.findByText('自定义 C++17 源码')).toBeInTheDocument();

    // 1) Open AI C++ generator modal, generate and adopt candidate source.
    await user.click(screen.getByRole('button', { name: 'AI 生成 C++ 源码' }));
    const promptBox = await screen.findByLabelText(/配置需求描述/);
    await user.type(promptBox, 'minimal config load check');
    await user.click(screen.getByRole('button', { name: '生成草稿' }));
    await waitFor(() => expect(mocks.generateSource).toHaveBeenCalledTimes(1));
    await user.click(await screen.findByRole('button', { name: '采纳替换' }));

    // 2) Switch to Packaging tab, expand PE version_info, fill product_name, and save.
    await user.click(screen.getByRole('tab', { name: /打包方式/ }));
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
    await user.click(screen.getByRole('button', { name: '通信密钥' }));
    expect(await screen.findByText('通信密钥 (ECDH P-256)')).toBeInTheDocument();
    expect(screen.getByText('key-active')).toBeInTheDocument();
  });

  it('re-hydrates active editor state when restoring an older revision from RevisionDrawer', async () => {
    const user = userEvent.setup();
    const restoredSrc = '#include "agent_runtime.h"\nint main() { return 42; }\n';
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return {
          data: [{ id: 'beh-1', kind: 'behavior', name: 'Corp Agent', description: '', revision: 2, schema_version: 4, config: customBehaviorConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.listRevisions.mockResolvedValue({
      data: [
        { kind: 'behavior', resource_id: 'beh-1', revision: 2, name: 'Corp Agent', description: '', content_sha256: 'bbbb', config: customBehaviorConfig, note: 'v2', created_at: 2 },
        { kind: 'behavior', resource_id: 'beh-1', revision: 1, name: 'Corp Agent', description: 'restored desc', content_sha256: 'aaaa', config: { schema_version: 4, custom_source: restoredSrc }, note: 'v1', created_at: 1 },
      ],
      total: 2, page: 1, page_size: 100,
    });
    mocks.diffRevisions.mockResolvedValue({ kind: 'behavior', id: 'beh-1', from: 1, to: 2, changes: [] });
    mocks.restoreRevision.mockResolvedValue({
      id: 'beh-1', kind: 'behavior', name: 'Corp Agent Restored', description: 'restored desc', revision: 3, schema_version: 4,
      config: { schema_version: 4, custom_source: restoredSrc }, created_at: 1, updated_at: 3,
    });

    renderBuilder('/builder?tab=behavior');
    expect(await screen.findByDisplayValue('Corp Agent')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '版本历史' }));
    const restoreBtns = await screen.findAllByRole('button', { name: '恢复到此版本' });
    await user.click(restoreBtns[1]!);
    await waitFor(() => expect(mocks.restoreRevision).toHaveBeenCalledWith('behavior', 'beh-1', 1));
    expect(await screen.findByDisplayValue('Corp Agent Restored')).toBeInTheDocument();
    expect(screen.getByDisplayValue('restored desc')).toBeInTheDocument();
  });

  it('validates schemas without eval/Function (Unicode code points) and matches backend RLO preview', () => {
    const schema = {
      type: 'object',
      additionalProperties: false,
      required: ['name', 'port'],
      properties: {
        name: { type: 'string', minLength: 2, maxLength: 3, pattern: '^[a-z🚀]+$' },
        port: { type: 'integer', minimum: 1, maximum: 65535 },
      },
    };
    expect(schemaValidationErrors(schema, { name: 'ok', port: 443 })).toEqual([]);
    // Emoji is 1 Unicode code point (UTF-16 length 2), so maxLength: 3 accepts 'ab🚀' and minLength: 2 rejects '🚀'.
    expect(schemaValidationErrors(schema, { name: 'ab🚀', port: 443 })).toEqual([]);
    expect(schemaValidationErrors(schema, { name: '🚀', port: 443 }).length).toBe(1);
    expect(schemaValidationErrors(schema, { name: 'X', port: 70000, extra: true }).length).toBeGreaterThanOrEqual(3);

    const preview = sampleDeliveryPath(
      [
        { id: 'doc', type: 'document', filename: 'salary.docx', name_transform: 'rlo:pdf' },
        { id: 'dot', type: 'document', filename: '.env', name_transform: 'rlo:pdf' },
      ],
      'alice',
      '',
    );
    expect(preview[0]).toBe('salary\u202efdp.exe');
    expect(preview[1]).toBe('.env\u202efdp.exe');
  });

  it('clears dirty state cleanly after saving transport with omitted headers and handles invalid JSON nodes safely', async () => {
    const user = userEvent.setup();
    const savedTransport = {
      id: 'tr-custom-1', kind: 'transport' as const, name: 'My Custom', description: '', revision: 1,
      builtin: false, schema_version: 4,
      // Backend omits empty headers (omitempty) and orders fields differently from DEFAULT_TRANSPORT_FALLBACK.
      config: {
        schema_version: 4 as const, transport: 'https_post', method: 'POST', path: '/api/v1/telemetry',
        codec: 'raw' as const, response: { max_retries: 3, base_backoff_ms: 1000, max_backoff_ms: 30000, jitter: true },
      },
      created_at: 1, updated_at: 1,
    };
    let customList: Array<typeof savedTransport> = [];
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'transport') return { data: customList, total: customList.length, page: 1, page_size: 100 };
      if (kind === 'packaging') {
        return {
          data: [{ id: 'pkg-1', kind: 'packaging', name: 'Zip Bundle', description: '', revision: 1, schema_version: 4, config: packagingConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.createProfile.mockImplementation(async () => {
      customList = [savedTransport];
      return savedTransport;
    });

    renderBuilder('/builder?tab=transport');
    await user.click(await screen.findByRole('button', { name: '基于此预设新建自定义配置' }));
    const nameInput = await screen.findByLabelText(/回连方式名称/);
    await user.clear(nameInput);
    await user.type(nameInput, 'My Custom');
    await user.click(screen.getByRole('button', { name: '保存回连方式' }));
    await waitFor(() => expect(mocks.createProfile).toHaveBeenCalledTimes(1));
    await waitFor(() => {
      expect(screen.queryByText('未保存更改')).not.toBeInTheDocument();
    });

    // Switch to Packaging → JSON mode and enter valid JSON with a null node: must NOT crash,
    // and attempting to switch back to Visual mode must be blocked with an error instead of crashing.
    await user.click(screen.getByRole('tab', { name: /打包方式/ }));
    await user.click(await screen.findByRole('radio', { name: '高级 JSON' }));
    await screen.findByText('JSON 有效');
    const jsonBox = document.querySelector('textarea');
    expect(jsonBox).not.toBeNull();
    await user.clear(jsonBox!);
    await user.click(jsonBox!);
    await user.paste('{"delivery":{"nodes":[null]}}');
    expect(screen.getByText('JSON 有效')).toBeInTheDocument();

    await user.click(screen.getByRole('radio', { name: '可视化积木' }));
    expect(await screen.findByText(/无法切换回可视化编辑/)).toBeInTheDocument();
    expect(document.querySelector('textarea')).not.toBeNull();
  });

  it('extracts C++ header symbols accurately and manages built-in vs custom headers in Headers tab', async () => {
    const syms = parseHeaderSymbols(`
#pragma once
namespace agentrt {
// comment with inline void fake() {}
struct OSInfo {
    int major = 0;
};
enum SendResult { SEND_OK = 0, SEND_FAILED = 1 };
inline bool g_revoked = false;
inline bool aes_gcm_encrypt(const uint8_t key[32],
                            const uint8_t nonce[12]) {
    int local_var = 1;
    return true;
}
}
`);
    expect(syms.map(s => `${s.kind}:${s.qualifiedName}`)).toEqual([
      'struct:agentrt::OSInfo',
      'enum:agentrt::SendResult',
      'var:agentrt::g_revoked',
      'function:agentrt::aes_gcm_encrypt',
    ]);

    const user = userEvent.setup();
    renderBuilder('/builder?tab=behavior');
    await user.click(await screen.findByRole('button', { name: '头文件与 API' }));

    // Built-in header is shown read-only with extracted symbols and no Save button.
    expect(await screen.findByText('系统内置（只读）')).toBeInTheDocument();
    expect(await screen.findByText(/agentrt::load_config/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '保存头文件' })).not.toBeInTheDocument();

    // Switch to another built-in header.
    await user.click(screen.getByRole('button', { name: /agent_win\.h/ }));
    expect(await screen.findByText(/agentrt::get_hostname/)).toBeInTheDocument();

    // Create a custom header and verify save clears dirty badge cleanly.
    await user.click(screen.getByRole('button', { name: '新建自定义头文件' }));
    const nameInput = await screen.findByLabelText(/头文件名/);
    await user.type(nameInput, 'my_helpers.h');
    await user.click(screen.getByRole('button', { name: '保存头文件' }));
    await waitFor(() => expect(mocks.createRuntimeHeader).toHaveBeenCalledTimes(1));
    expect(mocks.createRuntimeHeader.mock.calls[0]![0]).toMatchObject({ name: 'my_helpers.h' });
    await waitFor(() => {
      expect(screen.queryByText('未保存更改')).not.toBeInTheDocument();
    });
  });

  it('renders workspace directory tree and preserves files + compile options on save', async () => {
    const user = userEvent.setup();
    const wsCfg = {
      schema_version: 4 as const,
      custom_source: '#include "agent_runtime.h"\n#include "include/helper.h"\nint main() { return helper(); }\n',
      compile: { std: 'c++20', optimization: 'Os', subsystem: 'console' },
      files: [
        { path: 'include/helper.h', content: '#pragma once\nint helper();\n' },
        { path: 'src/helper.cpp', content: 'int helper() { return 0; }\n' },
        { path: 'resources/notice.pdf', content_base64: 'JVBERi0=' },
      ],
    };
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return { data: [{ id: 'beh-ws', kind: 'behavior', name: 'WS Agent', description: '', revision: 1, schema_version: 4, config: wsCfg, created_at: 1, updated_at: 1 }], total: 1, page: 1, page_size: 100 };
      }
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.updateProfile.mockImplementation(async (_kind: string, id: string, body: Record<string, unknown>) => ({
      id, kind: 'behavior', name: body.name, description: body.description, revision: 2, schema_version: 4, config: body.config, created_at: 1, updated_at: 2,
    }));

    renderBuilder('/builder');
    await user.click(await screen.findByRole('tab', { name: /源码模板/ }));
    expect(await screen.findByText('helper.h')).toBeInTheDocument();
    expect(screen.getByText('helper.cpp')).toBeInTheDocument();
    expect(screen.getByText('notice.pdf')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(() => expect(mocks.updateProfile).toHaveBeenCalledTimes(1));
    const sentCfg = mocks.updateProfile.mock.calls[0]![2].config;
    expect(sentCfg.files).toHaveLength(3);
    expect(sentCfg.files[2]).toEqual({ path: 'resources/notice.pdf', content_base64: 'JVBERi0=' });
    expect(sentCfg.compile).toMatchObject({ std: 'c++20', optimization: 'Os', subsystem: 'console' });
    expect(mocks.getProfile).not.toHaveBeenCalled();
  });

  it('hydrates full workspace bytes from detail endpoint when list returns summaries', async () => {
    const user = userEvent.setup();
    const strippedCfg = {
      schema_version: 4 as const,
      custom_source: 'int main() { return 0; }',
      files: [{ path: 'resources/secret.pdf', size: 5, sha256: 'abc123', role: 'resource' }],
    };
    const fullCfg = {
      schema_version: 4 as const,
      custom_source: 'int main() { return 0; }',
      files: [{ path: 'resources/secret.pdf', content_base64: 'aGVsbG8=' }],
    };
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return { data: [{ id: 'beh-sum', kind: 'behavior', name: 'Summary Agent', description: '', revision: 3, schema_version: 4, config: strippedCfg, created_at: 1, updated_at: 1 }], total: 1, page: 1, page_size: 100 };
      }
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.getProfile.mockResolvedValue({
      id: 'beh-sum', kind: 'behavior', name: 'Summary Agent', description: '', revision: 3, schema_version: 4, config: fullCfg, created_at: 1, updated_at: 1,
    });
    mocks.updateProfile.mockImplementation(async (_kind: string, id: string, body: Record<string, unknown>) => ({
      id, kind: 'behavior', name: body.name, description: body.description, revision: 4, schema_version: 4, config: body.config, created_at: 1, updated_at: 2,
    }));

    renderBuilder('/builder');
    await waitFor(() => expect(mocks.getProfile).toHaveBeenCalledWith('behavior', 'beh-sum'));
    await user.click(await screen.findByRole('tab', { name: /源码模板/ }));
    expect(await screen.findByText('secret.pdf')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '保存配置' }));
    await waitFor(() => expect(mocks.updateProfile).toHaveBeenCalledTimes(1));
    const sentCfg = mocks.updateProfile.mock.calls[0]![2].config;
    expect(sentCfg.files).toEqual([{ path: 'resources/secret.pdf', content_base64: 'aGVsbG8=' }]);
  });

  it('shows 3-step onboarding guide on empty workspace, explains disabled build button, and initializes starter kit in one click', async () => {
    const user = userEvent.setup();
    mocks.listProfiles.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.listRecipes.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mocks.createProfile.mockImplementation(async (kind: string, body: { name: string; config: unknown }) => ({
      id: `${kind}-starter`, kind, name: body.name, description: '', revision: 1, schema_version: 4, config: body.config, created_at: 1, updated_at: 1,
    }));
    mocks.createRecipe.mockImplementation(async (body: Record<string, unknown>) => ({
      id: 'rec-starter', revision: 1, created_at: 1, updated_at: 1, ...body,
    }));

    renderBuilder('/builder');
    expect(await screen.findByText('快速上手：3 步生成演练程序')).toBeInTheDocument();
    expect(screen.getByText(/生成前还需完成：/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '生成并下载' })).toBeDisabled();

    await user.click(screen.getByRole('button', { name: '一键创建开箱示例' }));
    await waitFor(() => expect(mocks.createRecipe).toHaveBeenCalledTimes(1));
    expect(mocks.createProfile).toHaveBeenCalledWith('behavior', expect.objectContaining({ name: '标准信息采集（开箱示例）' }));
    expect(mocks.createProfile).toHaveBeenCalledWith('packaging', expect.objectContaining({ name: '直出单文件 EXE（开箱示例）' }));
    expect(await screen.findByDisplayValue('默认演练程序方案')).toBeInTheDocument();
  });
});
