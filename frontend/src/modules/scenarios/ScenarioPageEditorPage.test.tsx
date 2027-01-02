import { forwardRef, useImperativeHandle } from 'react';
import { Route, Routes } from 'react-router-dom';
import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { ScenarioPageEditorPage } from './ScenarioPageEditorPage';

vi.mock('@/design-system/CodeEditorInner', () => ({
  default: forwardRef(function CodeEditorStub(
    { value, onChange, readOnly }: { value: string; onChange: (v: string) => void; readOnly?: boolean },
    ref: React.Ref<{ insertAtCursor: (text: string) => void }>,
  ) {
    useImperativeHandle(ref, () => ({
      insertAtCursor: (text: string) => { if (!readOnly) onChange(`${value}${text}`); },
    }), [value, onChange, readOnly]);
    return <textarea aria-label="page-html-editor" value={value} readOnly={readOnly} onChange={e => onChange(e.target.value)} />;
  }),
}));

const mockContentApi = vi.hoisted(() => ({
  getScenario: vi.fn(),
  updateScenarioPage: vi.fn(),
  deleteScenarioPage: vi.fn(),
  publishScenario: vi.fn(),
  generateScenarioPageAiStream: vi.fn(),
}));
const mockInfraApi = vi.hoisted(() => ({
  listSites: vi.fn(),
}));
const mockSystemApi = vi.hoisted(() => ({
  listLlmConfigs: vi.fn(),
}));

vi.mock('@/api/content', () => mockContentApi);
vi.mock('@/api/infra', () => mockInfraApi);
vi.mock('@/api/system', () => mockSystemApi);
vi.mock('./ScenarioSandboxModal', () => ({ ScenarioSandboxModal: () => null }));

const sampleScenario = {
  scenario: {
    id: 'sc-1',
    name: 'VPN 安全核验',
    description: '',
    entry_page_path: '/login',
    access_policy: 'visited_or_current',
    theme_css: '',
    layout_html: '',
    config: { published_version: 1, draft_dirty: false },
    created_at: 1700000000000,
    updated_at: 1700000000000,
  },
  pages: [
    {
      id: 'pg-1',
      scenario_id: 'sc-1',
      title: '登录核验页',
      path: '/login',
      page_type: 'form',
      sort_order: 0,
      require_token: 1,
      html_content: '<form><input name="email" /><button type="submit">确认</button></form>',
      config_json: '{}',
      track_behaviors: '',
      transitions: [],
      created_at: 1700000000000,
      updated_at: 1700000000000,
    },
  ],
};

function renderPageEditor() {
  return renderWithProviders(
    <Routes>
      <Route path="/scenarios/:id/pages/:pid" element={<ScenarioPageEditorPage />} />
    </Routes>,
    { initialEntries: ['/scenarios/sc-1/pages/pg-1'] },
  );
}

describe('ScenarioPageEditorPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockContentApi.getScenario.mockResolvedValue(sampleScenario);
    mockInfraApi.listSites.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    mockSystemApi.listLlmConfigs.mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
  });

  it('consolidates editor into 2 tabs, toggles snippet bar, and folds page tracking into Policy & Tracking', async () => {
    const user = userEvent.setup();
    renderPageEditor();

    const tabs = await screen.findAllByRole('tab');
    expect(tabs).toHaveLength(2);
    expect(screen.getByRole('tab', { name: zhCN['scenarios.pageEditor.tabContent'] })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('tab', { name: zhCN['scenarios.pageEditor.tabPolicy'] })).toBeInTheDocument();

    // Single-line snippet toolbar switches between template variables and tracking snippets
    expect(screen.getByRole('button', { name: '{{.target.DisplayName}}' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: `+ ${zhCN['scenarios.tracking.snippetErrorSlot']}` })).not.toBeInTheDocument();
    await user.click(screen.getByRole('radio', { name: zhCN['scenarios.tracking.insertSnippet'].replace(/[:：]\s*$/, '') }));
    expect(screen.getByRole('button', { name: `+ ${zhCN['scenarios.tracking.snippetErrorSlot']}` })).toBeInTheDocument();

    // Clicking the tracking summary chip jumps to Policy & Tracking and auto-expands tracking disclosure
    await user.click(screen.getByRole('button', { name: zhCN['scenarios.tracking.inheritSiteBadge'] }));
    expect(screen.getByRole('tab', { name: zhCN['scenarios.pageEditor.tabPolicy'] })).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByText(zhCN['scenarios.tracking.title'])).toBeInTheDocument();
  });

  it('uses unified AI studio panel (collapsed by default) to stream, accept, and undo HTML', async () => {
    const user = userEvent.setup();
    async function* fakeStream() {
      await Promise.resolve();
      yield '<form><input name="email" /><button type="submit">AI 确认</button></form>';
    }
    mockContentApi.generateScenarioPageAiStream.mockReturnValue(fakeStream());

    renderPageEditor();

    const editor = await screen.findByLabelText('page-html-editor');
    expect(screen.queryByPlaceholderText(zhCN['scenarios.ai.promptPlaceholderGenerate'])).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: zhCN['scenarios.ai.pageStudioToggle'] }));
    await user.type(await screen.findByPlaceholderText(zhCN['scenarios.ai.promptPlaceholderGenerate']), '内网安全确认页');
    await user.click(screen.getByRole('button', { name: zhCN['scenarios.ai.runGenerate'] }));

    expect(await screen.findByText(zhCN['scenarios.ai.stagedReadyBanner'])).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: zhCN['scenarios.ai.acceptCandidate'] }));
    expect(editor).toHaveValue('<form><input name="email" /><button type="submit">AI 确认</button></form>');

    await user.click(screen.getByRole('button', { name: zhCN['templates.aiUndo'] }));
    expect(editor).toHaveValue(sampleScenario.pages[0]!.html_content);
  });
});
