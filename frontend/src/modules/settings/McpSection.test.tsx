import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, screen, waitFor } from '@testing-library/react';
import { setAdminPath } from '@/lib/adminPath';
import { renderWithProviders } from '@/test/renderWithProviders';
import { McpSection } from './McpSection';

const mockApi = vi.hoisted(() => ({
  getMcpSettings: vi.fn(), updateMcpSettings: vi.fn(), listMcpGroups: vi.fn(), listMcpTokens: vi.fn(),
  createMcpToken: vi.fn(), revokeMcpToken: vi.fn(), getMcpStats: vi.fn(), resetMcpStats: vi.fn(),
}));
const mockCopy = vi.hoisted(() => vi.fn<(text: string) => Promise<boolean>>());
const mockToast = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), info: vi.fn() }));
vi.mock('@/api/system', () => mockApi);
vi.mock('@/lib/clipboard', () => ({
  copyWithToast: async (text: string, okMsg: string) => {
    const ok = await mockCopy(text);
    if (ok) mockToast.success(okMsg);
    return ok;
  },
  useCopyFeedback: () => ({
    copiedKey: null as string | null,
    setCopiedKey: vi.fn(),
    copy: async (text: string, okMsg: string) => {
      const ok = await mockCopy(text);
      if (ok) mockToast.success(okMsg);
    },
  }),
}));
vi.mock('sonner', () => ({ toast: mockToast }));

describe('McpSection smoke', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    window.localStorage.clear();
    setAdminPath('/manage-demo');
    mockCopy.mockResolvedValue(true);
    mockApi.getMcpSettings.mockResolvedValue({ enabled: false, allow_sending: false, groups: ['dashboard'] });
    mockApi.listMcpGroups.mockResolvedValue({
      groups: ['dashboard', 'campaigns', 'ops', 'audit'],
      details: [
        { id: 'dashboard', tool_count: 3, read_count: 3, write_count: 0 }, { id: 'campaigns', tool_count: 37, read_count: 19, write_count: 18 },
        { id: 'ops', tool_count: 3, read_count: 3, write_count: 0 }, { id: 'audit', tool_count: 4, read_count: 4, write_count: 0 },
      ],
    });
    mockApi.listMcpTokens.mockResolvedValue({ data: [{ id: 'tok98765zzzz0000', name: 'ops-ro', read_only: true, created_at: 1700000000000, last_used_at: null, revoked_at: null }], total: 1, page: 1, page_size: 1 });
    mockApi.updateMcpSettings.mockResolvedValue({ enabled: false, allow_sending: false, groups: ['dashboard', 'campaigns', 'ops', 'audit'] });
    mockApi.createMcpToken.mockResolvedValue({ id: '99887766aabbccdd', name: 'claude-desktop', read_only: true, created_at: 1700000001000, last_used_at: null, revoked_at: null, token: 'ft_live_secret_once_token' });
    mockApi.getMcpStats.mockResolvedValue({
      summary: { total_calls: 15, success_calls: 14, error_calls: 1, active_tools: 1, last_called_at: 1700001000000 },
      tools: [{ tool_name: 'campaigns_list', group: 'campaigns', call_count: 15, success_count: 14, error_count: 1, avg_duration_ms: 18, last_called_at: 1700001000000 }],
      groups: [{ group: 'campaigns', call_count: 15, success_count: 14, error_count: 1, last_called_at: 1700001000000 }],
      tokens: [],
    });
  });

  it('saves group preset, displays tool stats, and creates + copies one-time MCP token', async () => {
    renderWithProviders(<McpSection />, { initialEntries: ['/settings?tab=mcp'] });
    expect(await screen.findByText(`${window.location.origin}/manage-demo/mcp?mode=compact`)).toBeInTheDocument();
    expect(screen.getByText('campaigns_list')).toBeInTheDocument();
    const saveBtn = screen.getByRole('button', { name: '保存 MCP 配置' });
    expect(saveBtn).toBeDisabled();
    fireEvent.click(screen.getByRole('button', { name: '标准模式' }));
    expect(screen.getByText(`${window.location.origin}/manage-demo/mcp`)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '精简发现模式' }));
    expect(screen.getByText(`${window.location.origin}/manage-demo/mcp?mode=compact`)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '监控复盘预设' }));
    expect(screen.getByText('工具分组 +3 / -0')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '放弃修改' }));
    expect(saveBtn).toBeDisabled();
    expect(mockToast.info).toHaveBeenCalledWith('已取消修改并还原为已保存配置');
    fireEvent.click(screen.getByRole('button', { name: '监控复盘预设' }));
    fireEvent.click(saveBtn);
    await waitFor(() => expect(mockApi.updateMcpSettings).toHaveBeenCalledWith({ enabled: false, allow_sending: false, groups: ['dashboard', 'campaigns', 'ops', 'audit'] }));
    expect(await screen.findByText('刚刚已保存')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '生成令牌' }));
    fireEvent.change(screen.getByPlaceholderText('如：Claude Desktop 只读查询'), { target: { value: 'claude-desktop' } });
    fireEvent.click(screen.getByRole('button', { name: '生成' }));
    expect(await screen.findByText('ft_live_secret_once_token')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '复制含此令牌的完整配置' }));
    await waitFor(() => expect(mockCopy).toHaveBeenCalledWith(expect.stringContaining('Bearer ft_live_secret_once_token')));
  });
});
