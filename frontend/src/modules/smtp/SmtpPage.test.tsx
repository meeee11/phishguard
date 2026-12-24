import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { SMTPAccountResponse, SmtpPool } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { SmtpPage } from './SmtpPage';

vi.mock('@/api/infra', () => ({
  listSmtpAccounts: vi.fn(), getSmtpAccount: vi.fn(), getSmtpStats: vi.fn(), createSmtpAccount: vi.fn(), updateSmtpAccount: vi.fn(),
  deleteSmtpAccount: vi.fn(), batchDeleteSmtpAccounts: vi.fn(), testSmtpAccount: vi.fn(), checkSmtpAccountDns: vi.fn(),
  listSmtpPools: vi.fn(), createSmtpPool: vi.fn(), updateSmtpPool: vi.fn(), deleteSmtpPool: vi.fn(), testSmtpPool: vi.fn(), setSmtpDefault: vi.fn(), clearSmtpDefault: vi.fn(),
}));
vi.mock('@/lib/clipboard', () => ({
  copyWithToast: vi.fn().mockResolvedValue(true),
  useCopyFeedback: () => ({ copiedKey: null, setCopiedKey: vi.fn(), copy: vi.fn().mockResolvedValue(undefined) }),
}));
vi.mock('@/api/audience', () => ({ listOrgUnits: vi.fn() }));

import { listOrgUnits } from '@/api/audience';
import { createSmtpAccount, createSmtpPool, getSmtpAccount, getSmtpStats, listSmtpAccounts, listSmtpPools, testSmtpAccount, testSmtpPool, updateSmtpAccount } from '@/api/infra';

const ACCT: SMTPAccountResponse = {
  id: 'acc-1', name: 'Corporate Relay', host: 'smtp.corp.local', port: 587, username: 'mailer@corp.local', from_name: 'IT Security',
  from_address: 'security@corp.local', tls_mode: 'starttls', mode: 'relay', ehlo_name: '', status: 'active', is_default: true,
  last_test_at: 1700000000000, last_test_ok: true, dkim_enabled: true, dkim_domain: 'corp.local', dkim_selector: 'drill2026', dkim_key_set: true,
  dkim_dns_record: 'v=DKIM1; k=ed25519; p=AAAA1111', custom_headers: { 'X-PHISH-DRILL': 'old-token' }, warmup_enabled: false,
  warmup_start_cap: 0, warmup_daily_step: 0, warmup_started_at: null, min_interval_sec: 0, daily_cap: 0, hourly_cap: 0, effective_daily_cap: 0, sent_count: 42, failed_count: 0, created_at: 1700000000000, updated_at: 1700000000000,
};
const POOL: SmtpPool = {
  id: 'pool-1', name: 'Primary Pool', strategy: 'round_robin', notes: '', routes: [], created_at: 1700000000000, updated_at: 1700000000000,
  members: [{ smtp_account_id: 'acc-1', priority: 1, weight: 1, daily_cap: 100, hourly_cap: 0, min_interval_sec: 0, account_name: 'Corporate Relay' }],
};

describe('SmtpPage', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getSmtpStats).mockResolvedValue({ accounts: 1, healthy: 1, sent_total: 42, sent_month: 12 });
    vi.mocked(listSmtpAccounts).mockResolvedValue({ data: [ACCT], total: 1, page: 1, page_size: 20 });
    vi.mocked(listSmtpPools).mockResolvedValue([POOL, { ...POOL, id: 'pool-2', name: 'Backup Pool', members: [] }]);
    vi.mocked(listOrgUnits).mockResolvedValue({ units: [] });
    vi.mocked(getSmtpAccount).mockResolvedValue(ACCT);
    vi.mocked(createSmtpAccount).mockResolvedValue({ ...ACCT, id: 'acc-163', name: '163 Drill', host: 'smtp.163.com', port: 465, tls_mode: 'tls', from_address: 'drill@163.com', username: 'drill@163.com' });
    vi.mocked(updateSmtpAccount).mockResolvedValue(ACCT);
    vi.mocked(testSmtpAccount).mockResolvedValue({ success: true, message: 'OK' });
    vi.mocked(createSmtpPool).mockResolvedValue({ ...POOL, id: 'pool-3', name: 'Drill Pool' });
    vi.mocked(testSmtpPool).mockResolvedValue({ pool_id: 'pool-1', total: 1, succeeded: 1, failed: 0, results: [{ smtp_account_id: 'acc-1', name: 'Corporate Relay', success: true, message: 'ok', latency_ms: 42 }] });
  });

  it('renders accounts tab with pool count, test-send modal, and DKIM edit modal', async () => {
    const user = userEvent.setup();
    renderWithProviders(<SmtpPage />, { initialEntries: ['/smtp'] });
    expect(await screen.findByText('Corporate Relay')).toBeInTheDocument();
    await waitFor(() => expect(listSmtpPools).toHaveBeenCalledTimes(1));
    expect(screen.getByRole('tab', { name: /发送池\s*2/ })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '测试' }));
    await user.type(await screen.findByPlaceholderText('admin@company.com'), '  tester@corp.local  ');
    await user.click(screen.getByRole('button', { name: '发送测试邮件' }));
    await waitFor(() => expect(testSmtpAccount).toHaveBeenCalledWith('acc-1', 'tester@corp.local'));
    await user.click(screen.getByText('关闭'));
    await user.click(screen.getByRole('button', { name: '编辑' }));
    expect(await screen.findByTestId('dkim-dns-txt-value')).toHaveTextContent('v=DKIM1; k=ed25519; p=AAAA1111');
    expect(screen.getByText('发信频控与单号上限')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => expect(updateSmtpAccount).toHaveBeenCalledWith('acc-1', expect.objectContaining({
      dkim_enabled: true, min_interval_sec: 0, daily_cap: 0, hourly_cap: 0,
    })));
  });

  it('creates an SMTP pool and runs pool batch test after recipient prompt', async () => {
    const user = userEvent.setup();
    renderWithProviders(<SmtpPage />, { initialEntries: ['/smtp?tab=pools'] });
    expect(await screen.findByText('Primary Pool')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '新建发送池' }));
    await user.type(await screen.findByPlaceholderText('主发信轮询池'), 'Drill Pool');
    await user.click(screen.getByRole('button', { name: '添加成员' }));
    expect(screen.getByText('发件池并发预估')).toBeInTheDocument();
    expect(screen.getByText(/绝不跨账号代发/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: '保存' }));
    await waitFor(() => expect(createSmtpPool).toHaveBeenCalledWith(expect.objectContaining({
      name: 'Drill Pool',
      members: [expect.objectContaining({ smtp_account_id: 'acc-1', daily_cap: 0, hourly_cap: 0, min_interval_sec: 0 })],
    })));
    await user.click((await screen.findAllByRole('button', { name: '批量测试成员' }))[0]!);
    expect(testSmtpPool).not.toHaveBeenCalled();
    await user.type(await screen.findByPlaceholderText('ops@example.com'), 'probe@corp.local');
    await user.click(screen.getByRole('button', { name: '开始测试' }));
    await waitFor(() => expect(testSmtpPool).toHaveBeenCalledWith('pool-1', 'probe@corp.local'));
    expect(await screen.findByText('共 1 个成员：成功 1，失败 0')).toBeInTheDocument();
  });

  it('shows QQ/163 preset quota reference, fills SMTP fields on click, requires host in relay mode, and supports Save & Test', async () => {
    const user = userEvent.setup();
    renderWithProviders(<SmtpPage />, { initialEntries: ['/smtp'] });
    expect(await screen.findByText('Corporate Relay')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: '新建发信账号' }));
    expect(await screen.findByText('smtp.qq.com:465')).toBeInTheDocument();
    expect(screen.getByText('约 40 封/天')).toBeInTheDocument();
    expect(screen.getByText('smtp.163.com:465')).toBeInTheDocument();
    expect(screen.getByText('约 300 封/天')).toBeInTheDocument();

    await user.type(screen.getByPlaceholderText('如：IT 通知发信通道'), '163 Drill');
    await user.type(screen.getByPlaceholderText('notice@company.com'), 'drill@163.com');
    // Host is required in relay mode
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '保存并测试' })).toBeDisabled();

    // Auto-detected 163 quick-fill chip appears and fills host/port/TLS/username
    await user.click(screen.getByRole('button', { name: '填入 163 邮箱' }));
    expect(screen.getByDisplayValue('smtp.163.com')).toBeInTheDocument();
    expect(screen.getByDisplayValue('465')).toBeInTheDocument();
    expect(screen.getByLabelText('认证用户名')).toHaveValue('drill@163.com');

    const saveAndTestBtn = screen.getByRole('button', { name: '保存并测试' });
    expect(saveAndTestBtn).toBeEnabled();
    await user.click(saveAndTestBtn);
    await waitFor(() => expect(createSmtpAccount).toHaveBeenCalledWith(expect.objectContaining({
      name: '163 Drill',
      host: 'smtp.163.com',
      port: 465,
      tls_mode: 'tls',
      from_address: 'drill@163.com',
      username: 'drill@163.com',
    })));
    // Transitions directly into test modal for the newly saved account
    expect(await screen.findByText('测试发信：163 Drill')).toBeInTheDocument();
  });
});
