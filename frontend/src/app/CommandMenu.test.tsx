import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { CommandMenu } from './CommandMenu';

const mocks = vi.hoisted(() => ({
  searchGlobal: vi.fn(),
}));

vi.mock('@/api/dashboard', () => ({
  searchGlobal: mocks.searchGlobal,
}));
vi.mock('@/api/system', () => ({
  markAllNotificationsRead: vi.fn().mockResolvedValue({ ok: true }),
}));
vi.mock('@/modules/auth/AuthContext', () => ({
  useAuth: () => ({ user: { id: 'u1', username: 'admin' }, logout: vi.fn().mockResolvedValue(undefined) }),
}));
vi.mock('./routeLoaders', () => ({ prefetchRoute: vi.fn() }));

describe('CommandMenu global search', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('renders builder profile search types and unknown types without crashing and navigates to matching builder tabs', async () => {
    const user = userEvent.setup();
    mocks.searchGlobal.mockResolvedValue({
      results: [
        { type: 'behavior_profile', id: 'beh-1', title: 'Stealth Cpp', subtitle: 'custom', status: 'r2' },
        { type: 'transport_profile', id: 'tr-1', title: 'Custom HTTPS', subtitle: '/api/t', status: 'r1' },
        { type: 'packaging_profile', id: 'pkg-1', title: 'ZIP Bundle', subtitle: 'zip', status: 'r3' },
        { type: 'future_unknown_type', id: 'unk-1', title: 'Mystery Item', subtitle: 'fallback', status: '' },
      ],
    });

    const onOpenChange = vi.fn();
    const { router } = renderWithProviders(
      <CommandMenu open onOpenChange={onOpenChange} />,
      { initialEntries: ['/dashboard'], routePath: '/dashboard' },
    );

    const input = screen.getByPlaceholderText('搜索功能、演练或目标…');
    await user.type(input, 'Stealth');

    expect(await screen.findByText('Stealth Cpp')).toBeInTheDocument();
    expect(screen.getByText('Custom HTTPS')).toBeInTheDocument();
    expect(screen.getByText('ZIP Bundle')).toBeInTheDocument();
    expect(screen.getByText('Mystery Item')).toBeInTheDocument();
    expect(screen.getByText('源码模板')).toBeInTheDocument();
    expect(screen.getByText('回连方式')).toBeInTheDocument();
    expect(screen.getByText('打包方式')).toBeInTheDocument();
    expect(screen.getByText('future_unknown_type')).toBeInTheDocument();

    await user.click(screen.getByText('ZIP Bundle'));
    await waitFor(() => {
      expect(onOpenChange).toHaveBeenCalledWith(false);
      expect(router.state.location.pathname).toBe('/builder');
      expect(router.state.location.search).toContain('tab=packaging');
      expect(router.state.location.search).toContain('id=pkg-1');
    });
  });
});
