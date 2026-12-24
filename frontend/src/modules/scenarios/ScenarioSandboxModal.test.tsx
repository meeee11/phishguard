import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SandboxResult } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { ScenarioSandboxModal } from './ScenarioSandboxModal';

const mockApi = vi.hoisted(() => ({
  renderScenarioSandbox: vi.fn(),
}));

vi.mock('@/api/content', () => mockApi);

const basePages = [
  { id: 'pg-1', path: '/login', title: '统一登录', page_type: 'form', is_entry: true },
  { id: 'pg-2', path: '/done', title: '宣教页', page_type: 'static', is_entry: false },
];

function makeResult(partial: Partial<SandboxResult>): SandboxResult {
  return {
    html: '<html><body><form><input name="code" /></form></body></html>',
    page_id: 'pg-1',
    page_path: '/login',
    page_title: '统一登录',
    page_type: 'form',
    variables: {},
    page_submit_count: 0,
    total_submit_count: 0,
    ended: false,
    transition_count: 1,
    pages: basePages,
    autoplay_hint: {
      action: 'form_submit',
      form_id: 'verify-form',
      field_hints: { code: '654321' },
    },
    ...partial,
  };
}

function attachFakeIframeWindow(iframe: HTMLIFrameElement) {
  const postMessage = vi.fn();
  const fakeWin = { postMessage } as unknown as Window;
  Object.defineProperty(iframe, 'contentWindow', {
    configurable: true,
    get: () => fakeWin,
  });
  return { fakeWin, postMessage };
}

describe('ScenarioSandboxModal interactive auto-play director', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('plays through form feedback retry to terminal completion and dispatches virtual cursor messages', async () => {
    mockApi.renderScenarioSandbox
      .mockResolvedValueOnce(makeResult({}))
      .mockResolvedValueOnce(makeResult({
        trigger_type: 'form_submit',
        action_type: 'feedback',
        action_message: '核验失败，请重试',
        feedback_mode: 'inline',
        clear_fields: ['code'],
        focus_field: 'code',
        page_submit_count: 1,
        total_submit_count: 1,
      }))
      .mockResolvedValueOnce(makeResult({
        page_id: 'pg-2',
        page_path: '/done',
        page_title: '宣教页',
        page_type: 'static',
        trigger_type: 'form_submit',
        action_type: 'landing',
        ended: true,
        transition_count: 0,
        autoplay_hint: { action: 'end' },
      }));

    renderWithProviders(
      <ScenarioSandboxModal open onOpenChange={vi.fn()} scenarioId="sc-1" scenarioName="身份核验演练" />,
    );

    const iframe = await screen.findByTitle<HTMLIFrameElement>('交互式场景沙盒预览');
    const { fakeWin, postMessage } = attachFakeIframeWindow(iframe);
    const playBtn = await screen.findByRole('button', { name: '自动播放' });
    expect(playBtn).toBeEnabled();

    // Switch speed to 2× before starting
    fireEvent.click(screen.getByRole('radio', { name: '2×' }));
    fireEvent.click(playBtn);

    await waitFor(() => {
      expect(postMessage).toHaveBeenCalledWith(
        expect.objectContaining({
          type: 'pg-sandbox-play-step',
          action: 'form_submit',
          formId: 'verify-form',
          speed: 2,
          onlyEmpty: false,
          fieldHints: { code: '654321' },
        }),
        '*',
      );
    });

    // Cursor notifies position & submits attempt 1 -> receives inline feedback
    act(() => {
      window.dispatchEvent(new MessageEvent('message', { source: fakeWin, data: { type: 'pg-sandbox-cursor', x: 210, y: 340 } }));
      window.dispatchEvent(new MessageEvent('message', { source: fakeWin, data: { type: 'pg-sandbox-submit', formId: 'verify-form', formData: { code: '654321' } } }));
    });

    // After feedback pause (~575ms at 2×), director dispatches retry step with onlyEmpty=true, focusField='code', and carried cursor position
    await waitFor(() => {
      expect(postMessage).toHaveBeenCalledWith(
        expect.objectContaining({
          type: 'pg-sandbox-play-step',
          onlyEmpty: true,
          focusField: 'code',
          startCursor: { x: 210, y: 340 },
        }),
        '*',
      );
    }, { timeout: 2500 });

    // Attempt 2 submits -> backend navigates to /done (remounts iframe)
    act(() => {
      window.dispatchEvent(new MessageEvent('message', { source: fakeWin, data: { type: 'pg-sandbox-submit', formId: 'verify-form', formData: { code: '882914' } } }));
    });

    // Wait for /done result, then fire iframe onLoad to trigger completion
    await waitFor(() => {
      expect(mockApi.renderScenarioSandbox).toHaveBeenCalledTimes(3);
    });
    const nextIframe = screen.getByTitle<HTMLIFrameElement>('交互式场景沙盒预览');
    fireEvent.load(nextIframe);

    expect(await screen.findByText('整套场景播放完成（共 2 步）')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '从头重播' })).toBeInTheDocument();
    // Cumulative execution history preserves all 3 hops (initial load + retry feedback + terminal landing)
    expect(screen.getByText('执行历史 (3)')).toBeInTheDocument();
    expect(screen.getByText('第 1 步')).toBeInTheDocument();
    expect(screen.getByText('第 2 步')).toBeInTheDocument();
    expect(screen.getByText('第 3 步')).toBeInTheDocument();
  });

  it('pauses immediately when user manually interacts inside iframe and stops cleanly', async () => {
    mockApi.renderScenarioSandbox.mockResolvedValue(makeResult({}));

    renderWithProviders(
      <ScenarioSandboxModal open onOpenChange={vi.fn()} scenarioId="sc-1" scenarioName="身份核验演练" />,
    );

    const iframe = await screen.findByTitle<HTMLIFrameElement>('交互式场景沙盒预览');
    const { fakeWin, postMessage } = attachFakeIframeWindow(iframe);
    fireEvent.click(await screen.findByRole('button', { name: '自动播放' }));

    await waitFor(() => {
      expect(postMessage).toHaveBeenCalledWith(expect.objectContaining({ type: 'pg-sandbox-play-step' }), '*');
    });

    // Simulate manual click/key inside iframe
    act(() => {
      window.dispatchEvent(new MessageEvent('message', { source: fakeWin, data: { type: 'pg-sandbox-play-interrupted' } }));
    });

    expect(await screen.findByText('检测到手动操作，自动播放已暂停')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '继续播放' })).toBeInTheDocument();

    // Stop returns to idle and cancels iframe actor
    fireEvent.click(screen.getByRole('button', { name: '停止播放' }));
    expect(screen.getByRole('button', { name: '自动播放' })).toBeInTheDocument();
    expect(postMessage).toHaveBeenCalledWith({ type: 'pg-sandbox-play-cancel' }, '*');
  });
});
