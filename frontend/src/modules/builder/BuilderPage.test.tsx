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

const behaviorConfig = {
  schema_version: 4 as const,
  modules: [{ id: 'identity', type: 'system.identity', fields: ['hostname', 'username'] }],
  actions: [
    { type: 'collect', params: { instances: ['identity'] } },
    { type: 'send', params: { what: 'events' } },
  ],
  runtime: {},
  source_mode: 'declarative',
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
      modules: [{
        id: 'system.identity', label: '系统身份', description: 'identity', version: 1, sdk_version: 1,
        fields: [
          { key: 'hostname', label: '主机名', type: 'string', canonical: true },
          { key: 'username', label: '用户名', type: 'string', canonical: true },
        ],
        params_schema: { type: 'object', properties: {} },
      }],
      actions: [
        { type: 'collect', label: '采集', description: 'collect', params_schema: { type: 'object', properties: { instances: { type: 'array', items: { type: 'string' } } } } },
        { type: 'send', label: '回传', description: 'send', params_schema: { type: 'object', properties: { what: { type: 'string', enum: ['both', 'events', 'artifacts'], default: 'both' } } } },
      ],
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
      behavior_profile: behaviorConfig,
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
  });

  it('renders the 3-step wizard, toggles visual/JSON mode, and saves a behavior profile', async () => {
    const user = userEvent.setup();
    renderBuilder('/builder');
    expect(await screen.findByText('行为与架构')).toBeInTheDocument();
    expect(screen.getByText('包装与传输')).toBeInTheDocument();
    expect(screen.getByText('端点与构建计划')).toBeInTheDocument();
    expect(await screen.findByText('MinGW 就绪')).toBeInTheDocument();

    // Defaults are loaded into the visual behavior editor (catalog module label shown).
    expect((await screen.findAllByText(/系统身份/)).length).toBeGreaterThan(0);

    await user.click(screen.getAllByRole('radio', { name: '高级 JSON' })[0]!);
    expect(await screen.findByText('JSON 有效')).toBeInTheDocument();
    await user.click(screen.getAllByRole('radio', { name: '可视化积木' })[0]!);
    expect((await screen.findAllByText(/系统身份/)).length).toBeGreaterThan(0);

    const nameInputs = screen.getAllByLabelText(/配置名称/);
    await user.type(nameInputs[0]!, 'Corp Agent');
    const saveButtons = screen.getAllByRole('button', { name: '保存配置' });
    await user.click(saveButtons[0]!);
    await waitFor(() => {
      expect(mocks.createProfile).toHaveBeenCalledTimes(1);
    });
    expect(mocks.createProfile.mock.calls[0]![0]).toBe('behavior');
    expect(mocks.createProfile.mock.calls[0]![1].name).toBe('Corp Agent');
  });

  it('loads a recipe, shows pinned upgrade hint, and saves the upgraded revision without silent repinning', async () => {
    const user = userEvent.setup();
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return {
          data: [{ id: 'beh-1', kind: 'behavior', name: 'Corp Agent', description: '', revision: 3, schema_version: 4, config: behaviorConfig, created_at: 1, updated_at: 1 }],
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
    // Upgrade hint: pinned r1 vs latest r3.
    const upgradeBtn = await screen.findByRole('button', { name: '当前钉住 r1 · 最新 r3' });
    await user.click(upgradeBtn);
    await user.click(screen.getByRole('button', { name: '更新配方' }));
    await waitFor(() => expect(mocks.updateRecipe).toHaveBeenCalledTimes(1));
    const body = mocks.updateRecipe.mock.calls[0]![1];
    expect(body.refs.behavior).toEqual({ id: 'beh-1', revision: 3, pin: 'pinned' });
    expect(body.refs.packaging).toEqual({ id: 'pkg-1', revision: 1, pin: 'pinned' });
    expect(body.expected_revision).toBe(2);
  });

  it('opens revision history drawer and shows diffs', async () => {
    const user = userEvent.setup();
    mocks.listProfiles.mockImplementation(async (kind: string) => {
      if (kind === 'behavior') {
        return {
          data: [{ id: 'beh-1', kind: 'behavior', name: 'Corp Agent', description: '', revision: 2, schema_version: 4, config: behaviorConfig, created_at: 1, updated_at: 1 }],
          total: 1, page: 1, page_size: 100,
        };
      }
      if (kind === 'packaging') return { data: [], total: 0, page: 1, page_size: 100 };
      return { data: [], total: 0, page: 1, page_size: 100 };
    });
    mocks.listRevisions.mockResolvedValue({
      data: [
        { kind: 'behavior', resource_id: 'beh-1', revision: 2, name: 'Corp Agent', description: '', content_sha256: 'bbbb', config: behaviorConfig, note: 'add username', created_at: 2 },
        { kind: 'behavior', resource_id: 'beh-1', revision: 1, name: 'Corp Agent', description: '', content_sha256: 'aaaa', config: behaviorConfig, note: 'init', created_at: 1 },
      ],
      total: 2, page: 1, page_size: 100,
    });
    mocks.diffRevisions.mockResolvedValue({
      kind: 'behavior', id: 'beh-1', from: 1, to: 2,
      changes: [{ op: 'replace', path: '/modules/0/fields/1', from: 'hostname', to: 'username' }],
    });

    renderBuilder('/builder');
    // Select the existing behavior via the trigger's accessible label then history button.
    const rec = await screen.findByRole('combobox', { name: '选择行为配置' });
    await user.click(rec);
    const item = await screen.findByRole('option', { name: /Corp Agent/ });
    await user.click(item);
    const historyButtons = await screen.findAllByRole('button', { name: '版本历史' });
    await user.click(historyButtons[0]!);
    expect(await screen.findByText(/版本历史 · Corp Agent/)).toBeInTheDocument();
    expect(await screen.findByText(/字段差异/)).toBeInTheDocument();
    expect(await screen.findByText('/modules/0/fields/1')).toBeInTheDocument();
  });

  it('honors listener deep link and deduplicates builtin transport options', async () => {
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
    await user.click(await screen.findByText('传输配置（默认内置 HTTPS raw）'));
    const combo = await screen.findByRole('combobox', { name: '选择传输配置' });
    await user.click(combo);
    const options = await screen.findAllByRole('option');
    expect(options.filter(o => /内置默认 HTTPS · raw/.test(o.textContent ?? '')).length).toBe(1);
    expect(options.some(o => /Custom Transport/.test(o.textContent ?? ''))).toBe(true);
    // Selecting a builtin preset must never expose the custom editor/save action.
    await user.click(options.find(o => /内置默认 HTTPS · raw/.test(o.textContent ?? ''))!);
    expect(screen.queryByRole('button', { name: '保存传输配置' })).not.toBeInTheDocument();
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

    // Switching to Recipe Two must display its own listener (lis-two), not lis-deep.
    const recipeCombo = screen.getByRole('combobox', { name: '选择已有配方' });
    await user.click(recipeCombo);
    await user.click(await screen.findByRole('option', { name: /Recipe Two/ }));
    expect(await screen.findByDisplayValue('Recipe Two')).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.getByRole('combobox', { name: '监听节点' })).toHaveTextContent(/Second C2/);
    });
  });

  it('produces typed ConditionNode values, saves PE version_info, and blocks invalid inline JSON', async () => {
    const user = userEvent.setup();
    renderBuilder('/builder');
    expect(await screen.findByText('行为与架构')).toBeInTheDocument();
    expect((await screen.findAllByText(/系统身份/)).length).toBeGreaterThan(0);

    // 1) Add default condition on first action -> must emit boolean true (not string "true").
    const addCondBtns = screen.getAllByRole('button', { name: '添加条件' });
    await user.click(addCondBtns[0]!);
    const nameInputs = screen.getAllByLabelText(/配置名称/);
    await user.type(nameInputs[0]!, 'Typed Condition Agent');
    const saveButtons = screen.getAllByRole('button', { name: '保存配置' });
    await user.click(saveButtons[0]!);
    await waitFor(() => expect(mocks.createProfile).toHaveBeenCalledTimes(1));
    const savedCfg = mocks.createProfile.mock.calls[0]![1].config as {
      actions: Array<{ when?: { op: string; lhs?: { field?: string }; rhs?: unknown } }>;
    };
    expect(savedCfg.actions[0]!.when).toEqual({
      op: 'eq',
      lhs: { field: 'env.has_desktop' },
      rhs: true,
    });

    // 2) Visual SchemaParamsForm renders module checkboxes & send scope controls,
    // and toggling "原始 JSON" lets us verify malformed inline JSON blocks saving.
    expect(screen.getByRole('checkbox', { name: /系统身份 \(identity\)/ })).toBeChecked();
    expect(screen.getByRole('radio', { name: '仅结构化事件' })).toBeInTheDocument();
    const rawJsonToggles = screen.getAllByRole('button', { name: '原始 JSON' });
    await user.click(rawJsonToggles[0]!);
    const actionParamBoxes = screen.getAllByLabelText(/动作参数/);
    await user.clear(actionParamBoxes[0]!);
    await user.type(actionParamBoxes[0]!, '{{bad json');
    await user.click(saveButtons[0]!);
    expect(await screen.findByText('存在语法错误的内联 JSON 参数，请先修正后再保存')).toBeInTheDocument();
    expect(mocks.updateProfile).not.toHaveBeenCalled();

    // 3) Expand PE version_info in PackagingEditor, fill product_name, and save packaging.
    await user.click(await screen.findByText('PE 版本信息'));
    await user.type(screen.getByLabelText('产品名称'), 'Acme Telemetry Suite');
    await user.type(nameInputs[1]!, 'Branded Package');
    await user.click(saveButtons[1]!);
    await waitFor(() => expect(mocks.createProfile).toHaveBeenCalledTimes(2));
    const pkgCall = mocks.createProfile.mock.calls[1]!;
    expect(pkgCall[0]).toBe('packaging');
    expect(pkgCall[1].config.metadata.version_info).toEqual({ product_name: 'Acme Telemetry Suite' });

    // 4) Open Keyring management modal from the header/deck and inspect active key.
    await user.click(screen.getAllByRole('button', { name: '密钥环管理' })[0]!);
    expect(await screen.findByText('信封加密密钥环 (ECDH P-256)')).toBeInTheDocument();
    expect(screen.getAllByText('key-active').length).toBeGreaterThan(0);
  });
});
