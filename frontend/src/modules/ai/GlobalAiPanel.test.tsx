import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { streamCopilotChat } from '@/api/system';

type CopilotStreamEvent = ReturnType<typeof streamCopilotChat> extends AsyncGenerator<infer E> ? E : never;
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { GlobalAiPanel } from './GlobalAiPanel';
import { LLM_PREF_KEY, useGlobalAi, useGlobalAiDockHost } from './globalAiStore';

const mockSystemApi = vi.hoisted(() => ({
  listLlmConfigs: vi.fn(),
  streamCopilotChat: vi.fn(),
  executeCopilotAction: vi.fn(),
}));

vi.mock('@/api/system', () => mockSystemApi);

function OpenPanelHarness() {
  const { open, setOpen } = useGlobalAi();
  const isOwner = useGlobalAiDockHost('test-host', 1, true);
  return (
    <div>
      <button type="button" onClick={() => setOpen(true)}>open-ai</button>
      {open && isOwner && <GlobalAiPanel />}
    </div>
  );
}

async function* yieldEvents(events: CopilotStreamEvent[]): AsyncGenerator<CopilotStreamEvent> {
  for (const ev of events) {
    await Promise.resolve();
    yield ev;
  }
}

describe('GlobalAiPanel', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.removeItem(LLM_PREF_KEY);
    mockSystemApi.listLlmConfigs.mockResolvedValue({
      data: [{ id: 'cfg-1', name: 'DeepSeek Prod', model: 'deepseek-chat', provider: 'deepseek', api_format: 'openai', api_base: 'https://api.deepseek.com/v1', status: 'active' }],
      total: 1, page: 1, page_size: 100,
    });
  });

  it('defaults to global Copilot chat, persists model preference, renders tool steps & approval cards, and executes upon approval', async () => {
    const user = userEvent.setup();
    mockSystemApi.streamCopilotChat
      .mockReturnValueOnce(
        yieldEvents([
          { type: 'tool_start', tool_call_id: 'call_r1', tool: 'drill_overview' },
          { type: 'tool_result', tool_call_id: 'call_r1', tool: 'drill_overview', ok: true, summary: 'ok' },
          {
            type: 'pending_action',
            action_id: 'act_tpl_1',
            tool_call_id: 'call_w1',
            tool: 'templates_create',
            args: { name: 'VPN 证书升级', subject: '请及时更新企业 VPN 证书' },
            target_route: '/templates',
          },
          { type: 'assistant', content: '已为你准备好邮件模板草案，点击下方按钮即可创建。' },
          {
            type: 'history',
            messages: [
              { role: 'user', content: '新建 VPN 邮件模板' },
              {
                role: 'assistant',
                content: '已为你准备好邮件模板草案，点击下方按钮即可创建。',
                tool_calls: [{ id: 'call_w1', name: 'templates_create', arguments: '{}' }],
              },
            ],
          },
        ]),
      )
      .mockReturnValueOnce(
        yieldEvents([
          { type: 'assistant', content: '模板「VPN 证书升级」已创建完成。' },
          { type: 'history', messages: [] },
        ]),
      );

    mockSystemApi.executeCopilotAction.mockResolvedValue({
      ok: true,
      tool: 'templates_create',
      tool_call_id: 'call_w1',
      result_text: '{"id":"tpl-1","name":"VPN 证书升级"}',
      resource: { kind: 'template', id: 'tpl-1', name: 'VPN 证书升级', route: '/templates' },
    });

    renderWithProviders(<OpenPanelHarness />, { initialEntries: ['/dashboard'] });
    await user.click(screen.getByRole('button', { name: 'open-ai' }));

    expect(await screen.findByText(zhCN['ai.global.ctxGlobal'])).toBeInTheDocument();
    expect(screen.getByText(zhCN['ai.global.chat.welcomeTitle'])).toBeInTheDocument();

    // Persist global model override
    await user.click(await screen.findByRole('button', { name: zhCN['ai.global.modelSettings'] }));
    const modelInput = screen.getByPlaceholderText(zhCN['llm.overrideModelPlaceholder']);
    await user.type(modelInput, 'deepseek-reasoner');
    expect(JSON.parse(window.localStorage.getItem(LLM_PREF_KEY) || '{}')).toMatchObject({ model: 'deepseek-reasoner' });

    // Send agent task
    await user.type(screen.getByPlaceholderText(zhCN['ai.global.chat.placeholder']), '新建 VPN 邮件模板');
    await user.click(screen.getByRole('button', { name: zhCN['ai.global.chat.send'] }));

    // Verify auto read step & pending approval card appeared
    expect(await screen.findByText('读取平台演练概况')).toBeInTheDocument();
    expect(await screen.findByText('新建邮件模板')).toBeInTheDocument();
    expect(screen.getByText('VPN 证书升级')).toBeInTheDocument();

    await waitFor(() => {
      expect(mockSystemApi.streamCopilotChat).toHaveBeenCalledWith(
        expect.objectContaining({
          current_path: '/dashboard',
          model: 'deepseek-reasoner',
        }),
        expect.any(AbortSignal),
      );
    });

    // Click Approve & Execute -> calls executeCopilotAction -> resumes agent loop -> shows jump button & final confirmation
    await user.click(screen.getByRole('button', { name: zhCN['ai.global.chat.approveRun'] }));

    await waitFor(() => {
      expect(mockSystemApi.executeCopilotAction).toHaveBeenCalledWith('act_tpl_1', 'approve');
    });
    expect(await screen.findByText('模板「VPN 证书升级」已创建完成。')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /前往查看.*VPN 证书升级/ })).toBeInTheDocument();
  });

  it('shows a clear setup prompt and disables chat input when no active LLM model is configured', async () => {
    const user = userEvent.setup();
    mockSystemApi.listLlmConfigs.mockResolvedValueOnce({ data: [], total: 0, page: 1, page_size: 100 });

    const { router } = renderWithProviders(<OpenPanelHarness />, { initialEntries: ['/dashboard'] });
    await user.click(screen.getByRole('button', { name: 'open-ai' }));

    expect(await screen.findByText(zhCN['ai.global.noModelTitle'])).toBeInTheDocument();
    expect(screen.getByText(zhCN['ai.global.noModelDesc'])).toBeInTheDocument();
    expect(screen.getByPlaceholderText(zhCN['ai.global.noModelPlaceholder'])).toBeDisabled();
    expect(screen.getByRole('button', { name: zhCN['ai.global.chat.send'] })).toBeDisabled();

    await user.click(screen.getByRole('button', { name: zhCN['ai.global.goConfigModel'] }));
    expect(router.state.location.pathname).toBe('/settings');
    expect(router.state.location.search).toBe('?tab=llm');
  });

  it('distinguishes disabled-only LLM profiles from empty configuration', async () => {
    const user = userEvent.setup();
    mockSystemApi.listLlmConfigs.mockResolvedValueOnce({
      data: [{ id: 'cfg-off', name: 'DeepSeek Off', model: 'deepseek-chat', provider: 'deepseek', api_format: 'openai', api_base: 'https://api.deepseek.com/v1', status: 'disabled' }],
      total: 1, page: 1, page_size: 100,
    });

    renderWithProviders(<OpenPanelHarness />, { initialEntries: ['/dashboard'] });
    await user.click(screen.getByRole('button', { name: 'open-ai' }));

    expect(await screen.findByText(zhCN['ai.global.noActiveModelTitle'])).toBeInTheDocument();
    expect(screen.getByText(zhCN['ai.global.noActiveModelDesc'])).toBeInTheDocument();
  });
});
