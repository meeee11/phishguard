import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { DrillKit } from '@/api/kits';
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { DEFAULT_KIT_ACCENT, KIT_ACCENT_SWATCHES } from './kitMeta';
import { KitsPage } from './KitsPage';

const mockKitsApi = vi.hoisted(() => ({
  listDrillKits: vi.fn(),
  cloneDrillKit: vi.fn(),
  deleteDrillKit: vi.fn(),
  exportDrillKit: vi.fn(),
  importDrillKit: vi.fn(),
}));

vi.mock('@/api/kits', () => mockKitsApi);
vi.mock('./KitPreviewModal', () => ({
  KitPreviewModal: ({ kit, open }: { kit: DrillKit; open: boolean }) =>
    open ? <div role="dialog" aria-label="kit-preview-stub">{kit.name}</div> : null,
}));
vi.mock('./KitEditorModal', () => ({
  KitEditorModal: ({ open, editing }: { open: boolean; editing?: DrillKit | null }) =>
    open ? <div role="dialog" aria-label="kit-editor-stub">{editing ? editing.name : 'new-kit'}</div> : null,
}));

const builtinBundleKit: DrillKit = {
  id: 'kit-builtin-1',
  source: 'builtin',
  kind: 'bundle',
  name: 'OA 统一下发通知套件',
  description: '含邮件与登录页流程',
  category: 'workflow',
  channel: 'link',
  difficulty: 'medium',
  accent_color: DEFAULT_KIT_ACCENT,
  tags: [],
  highlights: [],
  has_email: true,
  has_scenario: true,
  page_count: 2,
  email: { subject: 'OA 账号校验通知', html_body: '<p>请确认</p>', text_body: '请确认' },
  scenario: {
    name: 'OA 登录流程',
    entry_page_path: '/login',
    pages: [{ path: '/login', title: 'OA 登录', page_type: 'form', html_content: '<main><form><input name="u"/></form></main>', config_json: '{}', sort_order: 0, transitions: [] }],
  },
  created_at: 1700000000000,
  updated_at: 1700000000000,
};

const customEmailKit: DrillKit = {
  id: 'kit-custom-1',
  source: 'custom',
  kind: 'email',
  name: '自定义年终奖通知',
  description: '自定义纯邮件模板',
  category: 'general',
  channel: 'qr',
  difficulty: 'easy',
  accent_color: KIT_ACCENT_SWATCHES[2],
  tags: [],
  highlights: [],
  has_email: true,
  has_scenario: false,
  page_count: 0,
  email: { subject: '年终绩效确认', html_body: '<p>扫码查看</p>', text_body: '扫码查看' },
  created_at: 1700000100000,
  updated_at: 1700000100000,
};

describe('KitsPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockKitsApi.listDrillKits.mockResolvedValue({
      items: [builtinBundleKit, customEmailKit],
      counts: { total: 2, builtin: 1, custom: 1, bundle: 1, email: 1, scenario: 0 },
    });
    mockKitsApi.cloneDrillKit.mockResolvedValue({ ...builtinBundleKit, id: 'kit-cloned-1', source: 'custom' });
    mockKitsApi.deleteDrillKit.mockResolvedValue({ deleted: true });
  });

  it('lists kits, filters by source/kind/channel, and opens preview & editor modals', async () => {
    const user = userEvent.setup();
    renderWithProviders(<KitsPage />, { initialEntries: ['/kits'], routePath: '/kits' });

    expect(await screen.findByText('OA 统一下发通知套件')).toBeInTheDocument();
    expect(screen.getByText('自定义年终奖通知')).toBeInTheDocument();

    // Filter by source = custom
    await user.click(screen.getByRole('radio', { name: zhCN['kits.source.custom'] }));
    await waitFor(() => {
      expect(mockKitsApi.listDrillKits).toHaveBeenLastCalledWith(expect.objectContaining({ source: 'custom' }));
    });

    // Filter by kind = email
    await user.click(screen.getByRole('radio', { name: zhCN['kits.kind.email'] }));
    await waitFor(() => {
      expect(mockKitsApi.listDrillKits).toHaveBeenLastCalledWith(expect.objectContaining({ source: 'custom', kind: 'email' }));
    });

    // Filter by channel = qr
    const channelGroup = screen.getByRole('radiogroup', { name: zhCN['kits.editor.channelLabel'] });
    await user.click(within(channelGroup).getByRole('radio', { name: zhCN['kits.channel.qr'] }));
    await waitFor(() => {
      expect(mockKitsApi.listDrillKits).toHaveBeenLastCalledWith(expect.objectContaining({ channel: 'qr' }));
    });

    // Open preview modal from first kit card
    const previewBtns = screen.getAllByRole('button', { name: zhCN['kits.card.previewUse'] });
    await user.click(previewBtns[0]!);
    expect(await screen.findByRole('dialog', { name: 'kit-preview-stub' })).toHaveTextContent('OA 统一下发通知套件');

    // Open create editor modal
    await user.click(screen.getByRole('button', { name: zhCN['kits.newBtn'] }));
    expect(await screen.findByRole('dialog', { name: 'kit-editor-stub' })).toHaveTextContent('new-kit');
  });

  it('clones a builtin kit and confirms deletion of a custom kit', async () => {
    const user = userEvent.setup();
    renderWithProviders(<KitsPage />, { initialEntries: ['/kits'], routePath: '/kits' });

    expect(await screen.findByText('OA 统一下发通知套件')).toBeInTheDocument();

    const cards = screen.getAllByRole('article');
    // Builtin kit: open action menu and clone
    await user.click(within(cards[0]!).getByRole('button', { name: zhCN['common.more'] }));
    await user.click(await screen.findByRole('menuitem', { name: zhCN['kits.card.cloneCustom'] }));
    await waitFor(() => {
      expect(mockKitsApi.cloneDrillKit).toHaveBeenCalledWith('kit-builtin-1', { locale: 'zh-CN' });
    });

    // Custom kit: open action menu and delete via confirmation dialog
    await user.click(within(cards[1]!).getByRole('button', { name: zhCN['common.more'] }));
    await user.click(await screen.findByRole('menuitem', { name: zhCN['common.delete'] }));
    expect(await screen.findByText(zhCN['common.confirmDeleteTitle'])).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: zhCN['common.delete'] }));
    await waitFor(() => {
      expect(mockKitsApi.deleteDrillKit).toHaveBeenCalledWith('kit-custom-1');
    });
  });

  it('skips router stub entry pages in card preview and surfaces channel badges on cards', async () => {
    const routerKit: DrillKit = {
      ...builtinBundleKit,
      id: 'kit-router-1',
      name: '二维码双端分流套件',
      channel: 'qr',
      page_count: 3,
      scenario: {
        name: '分流流程',
        entry_page_path: '/router',
        pages: [
          { path: '/router', title: '分流页', page_type: 'static', html_content: '<p>正在根据终端类型自动分流视图…</p>', config_json: '{}', sort_order: 0, transitions: [] },
          { path: '/desktop', title: '桌面登录页', page_type: 'form', html_content: '<main><form><input name="email"/><button>提交</button></form></main>', config_json: '{}', sort_order: 1, transitions: [] },
        ],
      },
    };
    mockKitsApi.listDrillKits.mockResolvedValue({
      items: [routerKit],
      counts: { total: 1, builtin: 1, custom: 0, bundle: 1, email: 0, scenario: 0 },
    });

    renderWithProviders(<KitsPage />, { initialEntries: ['/kits'], routePath: '/kits' });

    const card = await screen.findByRole('article');
    expect(within(card).getByText('二维码双端分流套件')).toBeInTheDocument();
    expect(within(card).getByText(zhCN['kits.channel.qr'])).toBeInTheDocument();
    // Auto-skips the /router stub and shows /desktop in the browser bar with the router page pill
    expect(within(card).getByText('/desktop')).toBeInTheDocument();
    expect(within(card).getByText('3 页 · 含分流')).toBeInTheDocument();
  });
});
