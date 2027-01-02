import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { ApiError } from '@/api/client';
import { I18nProvider } from '@/i18n';
import { AppearanceProvider } from '@/lib/appearance';
import { LoginPage } from './LoginPage';

const loginMock = vi.fn<(u: string, p: string) => Promise<void>>();
const prefetchMock = vi.fn<() => void>();
vi.mock('@/app/routeLoaders', () => ({ prefetchAppShell: () => prefetchMock() }));
vi.mock('./AuthContext', () => ({ useAuth: () => ({ user: null, loading: false, login: loginMock, logout: vi.fn(), refresh: vi.fn() }) }));

const renderLogin = () =>
  render(
    <AppearanceProvider><I18nProvider><MemoryRouter initialEntries={['/login']}>
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route path="/dashboard" element={<div>Dashboard Target</div>} />
      </Routes>
    </MemoryRouter></I18nProvider></AppearanceProvider>,
  );

describe('LoginPage', () => {
  beforeEach(() => {
    loginMock.mockReset();
    prefetchMock.mockReset();
    window.localStorage.clear();
    window.sessionStorage.clear();
    document.documentElement.removeAttribute('data-accent');
    document.documentElement.removeAttribute('data-theme');
  });

  it('keeps legal reading separate from authorization, restores focus, and submits trimmed credentials', async () => {
    window.sessionStorage.setItem('pg_notice_accepted', '1');
    loginMock.mockResolvedValueOnce();
    renderLogin();

    const checkbox = screen.getByRole('checkbox');
    const submit = screen.getByRole('button', { name: '进入控制台' });
    expect(checkbox).not.toBeChecked();
    expect(submit).toBeDisabled();

    const readTerms = screen.getByRole('button', { name: '《使用条款》' });
    readTerms.focus();
    fireEvent.click(readTerms);
    expect(await screen.findByText('授权演练专用 · 严禁未授权使用')).toBeInTheDocument();

    const termsTab = screen.getByRole('tab', { name: '免责声明与使用条款' });
    termsTab.focus();
    fireEvent.keyDown(termsTab, { key: 'ArrowRight' });
    await waitFor(() => expect(screen.getByRole('tab', { name: '数据与隐私说明' })).toHaveFocus());
    expect(screen.getByRole('tabpanel', { name: '数据与隐私说明' })).toBeInTheDocument();
    expect(screen.getByText('纯自托管架构 · 无开发者遥测上传')).toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole('tab', { name: '开源许可 (AGPL-3.0)' }), { button: 0 });
    expect(screen.getByText('GNU Affero General Public License v3.0 (AGPL-3.0)')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '我已阅读并同意' })).not.toBeInTheDocument();

    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    await waitFor(() => expect(readTerms).toHaveFocus());
    expect(checkbox).not.toBeChecked();
    expect(submit).toBeDisabled();

    fireEvent.change(screen.getByLabelText(/用户名/), { target: { value: '  admin  ' } });
    expect(prefetchMock).toHaveBeenCalled();
    const pwd = screen.getByLabelText(/^密码/);
    fireEvent.change(pwd, { target: { value: 'secret123' } });
    fireEvent.click(screen.getByRole('button', { name: '显示密码' }));
    expect(pwd).toHaveAttribute('type', 'text');
    fireEvent.click(checkbox);
    expect(submit).toBeEnabled();
    fireEvent.click(submit);
    await waitFor(() => expect(loginMock).toHaveBeenCalledWith('admin', 'secret123'));
    expect(await screen.findByText('Dashboard Target')).toBeInTheDocument();
  });

  it('shows 429 cooldown and consumes session expired notice', async () => {
    window.sessionStorage.setItem('pg:session-expired', '1');
    loginMock.mockRejectedValueOnce(new ApiError(429, 'Too many requests', {}, 45));
    renderLogin();
    expect(screen.getByText('登录会话已过期，请重新登录。')).toBeInTheDocument();
    expect(window.sessionStorage.getItem('pg:session-expired')).toBeNull();
    fireEvent.change(screen.getByLabelText(/用户名/), { target: { value: 'admin' } });
    fireEvent.change(screen.getByLabelText(/^密码/), { target: { value: 'wrong' } });
    fireEvent.click(screen.getByRole('checkbox'));
    fireEvent.click(screen.getByRole('button', { name: '进入控制台' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('45');
  });

  it('lets users switch accent and theme from top-right appearance menu', () => {
    renderLogin();
    const trigger = screen.getByRole('button', { name: '外观设置' });
    fireEvent.click(trigger);
    expect(screen.getByRole('dialog', { name: '外观设置' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('radio', { name: '深钴蓝' }));
    expect(document.documentElement.getAttribute('data-accent')).toBe('cobalt');

    fireEvent.click(screen.getByRole('radio', { name: '深色' }));
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: '外观设置' })).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
  });
});
