import { fireEvent, screen, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ScenarioListPage } from './ScenarioListPage';
import { renderWithProviders } from '@/test/renderWithProviders';

const mockApi = vi.hoisted(() => ({
  listScenarioCatalog: vi.fn(),
  getScenarioStats: vi.fn(),
  getScenario: vi.fn(),
  listScenarioBlueprints: vi.fn(),
  createScenario: vi.fn(),
  createScenarioFromBlueprint: vi.fn(),
  duplicateScenario: vi.fn(),
  deleteScenario: vi.fn(),
  batchDeleteScenarios: vi.fn(),
  exportScenario: vi.fn(),
  importScenario: vi.fn(),
}));

vi.mock('@/api/content', () => mockApi);
vi.mock('@/app/routeLoaders', () => ({ prefetchRoute: vi.fn() }));

const sc1 = {
  id: 'sc-1',
  name: '统一身份认证演练',
  description: '登录页 + 二次验证',
  layout_html: '',
  theme_css: 'body{font-family:sans-serif;}',
  entry_page_id: 'pg-1',
  entry_path: '/login',
  access_policy: 'visited_or_current',
  completion_path: '/done',
  status: 'active',
  page_count: 2,
  transition_count: 1,
  created_at: 1700000000000,
  updated_at: 1700001000000,
};

const sc1Detail = {
  scenario: sc1,
  pages: [
    { id: 'pg-1', scenario_id: 'sc-1', path: '/login', title: '账号登录', page_type: 'form', html_content: '<main><h1>统一登录</h1></main>', config_json: '{}', track_behaviors: '[]', require_token: 1, sort_order: 0, status: 'active', created_at: 1700000000000, updated_at: 1700000000000 },
    { id: 'pg-2', scenario_id: 'sc-1', path: '/mfa', title: '安全校验', page_type: 'form', html_content: '<main><h1>输入动态口令</h1></main>', config_json: '{}', track_behaviors: '[]', require_token: 1, sort_order: 1, status: 'active', created_at: 1700000000000, updated_at: 1700000000000 },
  ],
};

describe('ScenarioListPage split live preview & gallery view', () => {
  beforeEach(() => {
    window.localStorage.clear();
    vi.clearAllMocks();
    mockApi.getScenarioStats.mockResolvedValue({ total: 1, active: 1, draft: 0, archived: 0, pages: 2, transitions: 1, last_updated_at: 1700001000000 });
    mockApi.listScenarioCatalog.mockResolvedValue({ data: [sc1], total: 1, page: 1, page_size: 20 });
    mockApi.getScenario.mockResolvedValue(sc1Detail);
    mockApi.listScenarioBlueprints.mockResolvedValue({ blueprints: [] });
  });

  it('renders sticky side live preview with multi-page switcher, collapses/expands, and toggles gallery view', async () => {
    renderWithProviders(<ScenarioListPage />);

    const aside = await screen.findByLabelText('场景实时预览');
    expect(aside).toHaveTextContent('预览 · 统一身份认证演练');
    const frame = await within(aside).findByTitle('邮件内容预览');
    expect(frame).toHaveAttribute('sandbox', '');
    expect(frame.getAttribute('srcdoc')).toContain('统一登录');

    // Switch to second page (/mfa) inside the live side preview
    fireEvent.click(within(aside).getByRole('button', { name: '/mfa' }));
    expect(within(aside).getByTitle('邮件内容预览').getAttribute('srcdoc')).toContain('输入动态口令');

    // Collapse & expand side preview
    fireEvent.click(within(aside).getByRole('button', { name: '收起预览' }));
    expect(screen.queryByLabelText('场景实时预览')).toBeNull();
    expect(window.localStorage.getItem('pg:scenarios:preview-open')).toBe('0');
    fireEvent.click(screen.getByRole('button', { name: '显示预览' }));
    expect(screen.getByLabelText('场景实时预览')).toBeInTheDocument();

    // Switch to Gallery view
    fireEvent.click(screen.getByRole('radio', { name: '画廊视图' }));
    expect(screen.queryByRole('table')).toBeNull();
    const cardFrame = await screen.findByTitle('统一身份认证演练 · 场景实时预览');
    expect(cardFrame).toHaveAttribute('sandbox', '');
    expect(cardFrame.getAttribute('srcdoc')).toContain('统一登录');
    expect(window.localStorage.getItem('pg:scenarios:view')).toBe('gallery');
  });

  it('renders gallery cards directly from entry_html without N+1 getScenario requests', async () => {
    window.localStorage.setItem('pg:scenarios:view', 'gallery');
    mockApi.listScenarioCatalog.mockResolvedValue({
      data: [{ ...sc1, entry_html: '<main><h1>内联入口预览</h1></main>' }],
      total: 1, page: 1, page_size: 20,
    });
    renderWithProviders(<ScenarioListPage />);

    const cardFrame = await screen.findByTitle('统一身份认证演练 · 场景实时预览');
    expect(cardFrame.getAttribute('srcdoc')).toContain('内联入口预览');
    expect(mockApi.listScenarioCatalog).toHaveBeenCalledWith(1, 20, '', '', true);
    expect(mockApi.getScenario).not.toHaveBeenCalled();
  });
});
