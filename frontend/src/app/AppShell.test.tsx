import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { AppShell } from './AppShell';

vi.mock('@/modules/auth/AuthContext', () => ({ useAuth: () => ({ user: { id: 'u1', username: 'admin' }, logout: vi.fn() }) }));
vi.mock('@/lib/sse', () => ({ useLiveInvalidation: vi.fn(), reconnectSseNow: vi.fn() }));
vi.mock('@/api/system', () => ({
  getUnreadNotificationCount: vi.fn().mockResolvedValue({ count: 0 }),
  listNotifications: vi.fn().mockResolvedValue({ data: [], total: 0, page: 1, page_size: 6 }),
  markAllNotificationsRead: vi.fn().mockResolvedValue({ ok: true }),
  markNotificationRead: vi.fn().mockResolvedValue({ ok: true }),
}));
vi.mock('./AppearanceMenu', () => ({ AppearanceMenu: () => null }));
vi.mock('./CommandMenu', () => ({ CommandMenu: () => null }));
vi.mock('./routeLoaders', () => ({ prefetchRoute: vi.fn() }));

import { prefetchRoute } from './routeLoaders';

describe('AppShell', () => {
  beforeEach(() => { window.localStorage.clear(); vi.clearAllMocks(); });

  it('prefetches route chunks on sidebar link hover and keyboard focus', async () => {
    const user = userEvent.setup();
    renderWithProviders(<AppShell />, { initialEntries: ['/dashboard'], routePath: '/dashboard' });
    await user.hover(screen.getByRole('link', { name: '演练活动' }));
    expect(prefetchRoute).toHaveBeenCalledWith('/campaigns');
    screen.getByRole('link', { name: '审计与拦截' }).focus();
    expect(prefetchRoute).toHaveBeenCalledWith('/audit');
  });

  it('toggles desktop sidebar collapse and persists state in localStorage', async () => {
    const user = userEvent.setup();
    const { unmount } = renderWithProviders(<AppShell />, { initialEntries: ['/campaigns'], routePath: '/campaigns' });
    const collapseBtn = screen.getByRole('button', { name: '收起侧边栏' });
    expect(collapseBtn).toHaveAttribute('aria-expanded', 'true');
    await user.click(collapseBtn);
    expect(screen.getByRole('button', { name: '展开侧边栏' })).toHaveAttribute('aria-expanded', 'false');
    expect(window.localStorage.getItem('pg:sidebar-collapsed')).toBe('1');
    unmount();
    renderWithProviders(<AppShell />, { initialEntries: ['/campaigns'], routePath: '/campaigns' });
    expect(screen.getByRole('button', { name: '展开侧边栏' })).toHaveAttribute('aria-expanded', 'false');
  });

  it('opens legal & AGPL-3.0 notice modal from the sidebar footer', async () => {
    const user = userEvent.setup();
    renderWithProviders(<AppShell />, { initialEntries: ['/dashboard'], routePath: '/dashboard' });
    await user.click(screen.getByRole('button', { name: /免责声明与许可/ }));
    expect(await screen.findByText('授权演练专用 · 严禁未授权使用')).toBeInTheDocument();
  });

  it('persists collapsible redteam sidebar group state across remounts', async () => {
    const user = userEvent.setup();
    const { unmount } = renderWithProviders(<AppShell />, { initialEntries: ['/dashboard'], routePath: '/dashboard' });
    const groupBtn = screen.getByRole('button', { name: '载荷与反连' });
    expect(groupBtn).toHaveAttribute('aria-expanded', 'true');
    await user.click(groupBtn);
    expect(groupBtn).toHaveAttribute('aria-expanded', 'false');
    expect(window.localStorage.getItem('pg:redteam-open')).toBe('0');
    unmount();
    renderWithProviders(<AppShell />, { initialEntries: ['/dashboard'], routePath: '/dashboard' });
    expect(screen.getByRole('button', { name: '载荷与反连' })).toHaveAttribute('aria-expanded', 'false');
  });
});
