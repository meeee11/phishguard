import { useState, type ReactNode } from 'react';
import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { ScenarioEditorPage } from './ScenarioEditorPage';
import { composeScenarioPreviewHtml, countTransitionAdvanced, isPageTargetAction, newTransitionDraft } from './scenarioFlowUtils';

vi.mock('@xyflow/react', () => ({
  ReactFlow: ({ children, nodes, edges, onNodesChange, onNodeDragStop }: {
    children?: ReactNode;
    nodes?: Array<{ id: string; position: { x: number; y: number } }>;
    edges?: Array<{ id: string; data?: { parallelIndex?: number; parallelCount?: number; labelText?: string } }>;
    onNodesChange?: (c: Array<{ id: string; type: 'position'; position: { x: number; y: number } }>) => void;
    onNodeDragStop?: (e: unknown, n: { id: string; position: { x: number; y: number } }) => void;
  }) => (
    <div data-testid="react-flow-mock">
      {nodes?.map(n => <div key={n.id} data-testid={`flow-node-${n.id}`}>{`${n.position.x},${n.position.y}`}</div>)}
      {edges?.map(e => <div key={e.id} data-testid={`flow-edge-${e.id}`}>{`${e.data?.parallelIndex ?? 0}/${e.data?.parallelCount ?? 1}:${e.data?.labelText ?? ''}`}</div>)}
      {nodes?.[0] && onNodeDragStop && (
        <button type="button" data-testid="simulate-drag" onClick={() => {
          const pos = { x: 420, y: 260 };
          onNodesChange?.([{ id: nodes[0]!.id, type: 'position', position: pos }]);
          onNodeDragStop({}, { id: nodes[0]!.id, position: pos });
        }}>Drag</button>
      )}
      {children}
    </div>
  ),
  Background: () => null, BaseEdge: () => null, Controls: () => null, Handle: () => null, MiniMap: () => null,
  EdgeLabelRenderer: ({ children }: { children?: ReactNode }) => <>{children}</>,
  getBezierPath: () => ['M 0 0 L 100 0', 50, 0],
  Position: { Left: 'left', Right: 'right', Top: 'top', Bottom: 'bottom' }, MarkerType: { ArrowClosed: 'arrowclosed' },
  useNodesState: <T extends { id: string; position: { x: number; y: number } }>(initial: T[]) => {
    const [nodes, setNodes] = useState<T[]>(initial);
    const onChange = (cs: Array<{ id: string; type: string; position?: { x: number; y: number } }>) =>
      setNodes(prev => prev.map(n => { const ch = cs.find(c => c.id === n.id && c.type === 'position' && c.position); return ch?.position ? { ...n, position: ch.position } : n; }));
    return [nodes, setNodes, onChange] as const;
  },
  useEdgesState: <T,>(initial: T[]) => { const [edges, setEdges] = useState<T[]>(initial); return [edges, setEdges, vi.fn()] as const; },
}));

vi.mock('@/api/content', () => ({
  getScenario: vi.fn(), updateScenario: vi.fn(), validateScenario: vi.fn(),
  publishScenario: vi.fn(), updateScenarioLayout: vi.fn(), renderScenarioSandbox: vi.fn(), exportScenario: vi.fn(),
  createScenarioPage: vi.fn(), deleteScenarioPage: vi.fn(), reorderScenarioPages: vi.fn(),
  createScenarioTransition: vi.fn(), updateScenarioTransition: vi.fn(), deleteScenarioTransition: vi.fn(),
}));
vi.mock('@/api/infra', () => ({ listSites: vi.fn() }));

import { createScenarioPage, getScenario, publishScenario, updateScenario, updateScenarioLayout, validateScenario } from '@/api/content';
import { listSites } from '@/api/infra';

const BASE_SCENARIO = {
  id: 'sc-1', name: 'Enterprise SSO Drill', description: 'Two-step capture', layout_html: '', theme_css: '',
  entry_page_id: '', access_policy: 'visited_or_current', completion_path: '', status: 'draft',
  created_at: 1700000000000, updated_at: 1700000000000,
};
const BASE_PAGE = {
  id: 'page-1', scenario_id: 'sc-1', path: '/login', title: 'Login', page_type: 'form', html_content: '',
  config_json: '', track_behaviors: '', require_token: 1, sort_order: 0, status: 'active',
  created_at: 1700000000000, updated_at: 1700000000000,
};
const renderEditor = () => renderWithProviders(<ScenarioEditorPage />, { initialEntries: ['/scenarios/sc-1'], routePath: '/scenarios/:id' });

describe('ScenarioEditorPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.clear();
    vi.mocked(getScenario).mockResolvedValue({ scenario: BASE_SCENARIO, pages: [] });
    vi.mocked(listSites).mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    vi.mocked(validateScenario).mockResolvedValue({ scenario_id: 'sc-1', valid: false, error_count: 1, issues: [{ level: 'error', code: 'no_entry', message: 'missing entry' }], page_count: 0, trans_count: 0 });
    vi.mocked(createScenarioPage).mockResolvedValue({ ...BASE_PAGE, title: 'SSO <Login>' });
    vi.mocked(updateScenario).mockResolvedValue({ ...BASE_SCENARIO, entry_page_id: 'page-1' });
    vi.mocked(updateScenarioLayout).mockResolvedValue({ ok: true });
    vi.mocked(publishScenario).mockResolvedValue({ scenario_id: 'sc-1', published_version: 2, draft_dirty: false, editable_while_running: true });
  });

  it('validates flow, escapes starter HTML on first page create, and auto-assigns entry page', async () => {
    const user = userEvent.setup();
    renderEditor();
    await user.click(await screen.findByRole('button', { name: '校验流程' }));
    expect(await screen.findByText('校验发现 1 个问题')).toBeInTheDocument();
    await user.click(screen.getAllByRole('button', { name: '添加页面' })[0]!);
    await user.type(await screen.findByPlaceholderText('如：企业邮箱登录'), 'SSO <Login>');
    await user.click(screen.getByRole('button', { name: '新建' }));
    await waitFor(() => expect(createScenarioPage).toHaveBeenCalledTimes(1));
    expect(vi.mocked(createScenarioPage).mock.calls[0]?.[1]?.html_content).toContain('&lt;Login&gt;');
    await waitFor(() => expect(updateScenario).toHaveBeenCalledWith('sc-1', { entry_page_id: 'page-1' }));
  });

  it('renders graph edges, supports drag undo/redo, and publishes snapshot while running', async () => {
    const user = userEvent.setup();
    vi.mocked(getScenario).mockResolvedValue({
      scenario: { ...BASE_SCENARIO, entry_page_id: 'page-1', status: 'active', config: { published_version: 1, draft_dirty: true, canvas_layout: { 'page-1': { x: 180, y: 120 } } } },
      pages: [{ ...BASE_PAGE, transitions: [{ id: 'tr-fb', scenario_id: 'sc-1', from_page_id: 'page-1', trigger_type: 'form_submit', trigger_config: '{}', conditions_json: JSON.stringify({ logic: 'and', rules: [{ field: '$flow.page_submit_count', op: 'eq', value: '1' }] }), priority: 20, action_type: 'feedback', action_config: JSON.stringify({ feedback_mode: 'inline', message: 'Retry' }), status: 'active', created_at: 1700000000000, updated_at: 1700000000000 }] }],
      bound_running_sites: ['Prod Portal'], editable_while_running: true,
    });
    renderEditor();
    expect(await screen.findByTestId('flow-node-page-1')).toHaveTextContent('180,120');
    expect(screen.getByTestId('flow-edge-tr-fb')).toHaveTextContent('表单提交 · 页内反馈 · 有条件');
    await user.click(screen.getByTestId('simulate-drag'));
    await user.click(screen.getByRole('button', { name: '撤销' }));
    expect(screen.getByTestId('flow-node-page-1')).toHaveTextContent('180,120');
    await user.click(screen.getByRole('button', { name: '重做' }));
    expect(screen.getByTestId('flow-node-page-1')).toHaveTextContent('420,260');
    await user.click(screen.getAllByRole('button', { name: '发布快照' })[0]!);
    await waitFor(() => expect(publishScenario).toHaveBeenCalledWith('sc-1'));
  });

  it('composes scenario layout/theme preview HTML and recognizes page target actions', () => {
    expect([isPageTargetAction('navigate'), isPageTargetAction('landing'), isPageTargetAction('end_flow'), isPageTargetAction('redirect')]).toEqual([true, true, true, false]);
    const html = composeScenarioPreviewHtml(
      { name: 'Q4', layout_html: '<html><head><title>{{.page.Title}}</title></head><body>{{.content}}</body></html>', theme_css: 'body{color:navy}' },
      { title: 'Sign In', path: '/login', html_content: '<p>{{.target.DisplayName}}</p>' },
    );
    expect(html).toContain('<style>body{color:navy}</style></head>');
    expect(html).toContain('<p>Alice Zhang</p>');
  });

  it('treats default transition priority 10 and 0 as non-custom in countTransitionAdvanced', () => {
    const fresh = newTransitionDraft('page-1', '/done', 'page-2');
    expect(countTransitionAdvanced(fresh)).toBe(0);
    expect(countTransitionAdvanced({ ...fresh, priority: 0 })).toBe(0);
    expect(countTransitionAdvanced({ ...fresh, priority: 25 })).toBe(1);
    expect(countTransitionAdvanced({ ...fresh, priority: 10, delay_ms: 500 })).toBe(1);
  });
});
