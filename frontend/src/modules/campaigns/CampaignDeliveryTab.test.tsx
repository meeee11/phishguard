import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Campaign, SMTPAccountResponse } from '@/api/generated';
import { renderWithProviders } from '@/test/renderWithProviders';
import { CampaignDeliveryTab } from './CampaignDeliveryTab';

vi.mock('@/api/campaigns', () => ({
  getCampaignPrecheck: vi.fn(),
  listCampaignTargets: vi.fn(),
  retryFailedTargets: vi.fn(),
  sendCampaignEmails: vi.fn(),
  updateCampaign: vi.fn(),
}));
vi.mock('@/api/audience', () => ({ listOrgUnits: vi.fn() }));
vi.mock('@/api/infra', () => ({ listSmtpAccounts: vi.fn(), listSmtpPools: vi.fn() }));
vi.mock('./CampaignCanaryCard', () => ({ CampaignCanaryCard: () => <div data-testid="canary-card" /> }));
vi.mock('./CampaignTestSendModal', () => ({ CampaignTestSendModal: () => null }));

import { listOrgUnits } from '@/api/audience';
import { getCampaignPrecheck, listCampaignTargets, updateCampaign } from '@/api/campaigns';
import { listSmtpAccounts, listSmtpPools } from '@/api/infra';

const ACCT_MAIN: SMTPAccountResponse = {
  id: 'smtp-main', name: 'Main Relay', host: 'smtp.corp.local', port: 587, username: '', from_name: 'IT',
  from_address: 'it@corp.local', tls_mode: 'starttls', mode: 'relay', ehlo_name: '', status: 'active', is_default: true,
  last_test_at: 1700000000000, last_test_ok: true, dkim_enabled: false, dkim_domain: '', dkim_selector: '', dkim_key_set: false,
  dkim_dns_record: '', custom_headers: {}, min_interval_sec: 15, daily_cap: 100, hourly_cap: 20,
  sent_count: 0, failed_count: 0, created_at: 1700000000000, updated_at: 1700000000000,
};

const ACCT_FIN: SMTPAccountResponse = {
  ...ACCT_MAIN, id: 'smtp-fin', name: 'Finance Mailbox', from_address: 'fin@corp.local', is_default: false,
  min_interval_sec: 0, daily_cap: 50, hourly_cap: 0,
};

const BASE_CAMPAIGN: Campaign = {
  id: 'cmp-1', code: 'PG-2026-001', name: 'Dept Drill', org_name: '', org_unit_id: '', status: 'draft',
  smtp_account_id: 'smtp-main', smtp_pool_id: '', email_template_id: 'tpl-1', build_recipe_id: '', site_service_id: 'site-1',
  notes: '', track_pixel: 1, redact_passwords: 0, send_batch_size: 20, send_interval_seconds: 60,
  send_per_email_interval_seconds: 5, send_per_email_interval_max_seconds: 10, batch_schedule: '',
  scheduled_at: 0, schedule_version: 1, sender_routes: [],
  created_at: 1700000000000, updated_at: 1700000000000, archived_at: 0, archive_size: 0, target_count: 10,
};

describe('CampaignDeliveryTab', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getCampaignPrecheck).mockResolvedValue({ ready: true, blockers: 0, warnings: 0, items: [] });
    vi.mocked(listCampaignTargets).mockResolvedValue({ data: [], total: 0, page: 1, page_size: 100 });
    vi.mocked(listOrgUnits).mockResolvedValue({
      units: [
        { id: 'org-fin', parent_id: '', kind: 'department', name: '财务部', path: '/org-fin', name_path: '财务部', depth: 0, code: 'FIN', industry: '', notes: '', child_count: 0, member_count: 12, created_at: 1, updated_at: 1 },
        { id: 'org-rd', parent_id: '', kind: 'department', name: '研发部', path: '/org-rd', name_path: '研发部', depth: 0, code: 'RD', industry: '', notes: '', child_count: 0, member_count: 24, created_at: 1, updated_at: 1 },
      ],
    });
    vi.mocked(listSmtpAccounts).mockResolvedValue({ data: [ACCT_MAIN, ACCT_FIN], total: 2, page: 1, page_size: 100 });
    vi.mocked(listSmtpPools).mockResolvedValue([]);
    vi.mocked(updateCampaign).mockImplementation((_id, body) => Promise.resolve({
      ...BASE_CAMPAIGN,
      sender_routes: (body.sender_routes ?? []).map(r => ({
        org_unit_id: r.org_unit_id,
        smtp_account_id: r.smtp_account_id,
      })),
      updated_at: 1700000001000,
    }));
  });

  it('displays bound SMTP account guardrails, floor hint, and saves campaign department routes', async () => {
    const user = userEvent.setup();
    renderWithProviders(<CampaignDeliveryTab campaign={BASE_CAMPAIGN} />);

    // Guardrail summary strip renders read-only caps from bound SMTP account
    expect(await screen.findByText('当前通道账号保护上限')).toBeInTheDocument();
    expect(screen.getByText(/Main Relay/)).toBeInTheDocument();
    expect(screen.getByText('100/天')).toBeInTheDocument();
    expect(screen.getByText('20/时')).toBeInTheDocument();
    expect(screen.getByText('15s/封')).toBeInTheDocument();

    // Expanding advanced throttling shows floor hint derived from bound account
    await user.click(screen.getByRole('button', { name: '高级排程与限速参数' }));
    expect(await screen.findByText(/当前默认账号安全下限为 15s/)).toBeInTheDocument();

    // Expand department sender routing editor and add a route
    await user.click(screen.getByRole('button', { name: /按部门指定发信邮箱/ }));
    await user.click(screen.getAllByRole('button', { name: '添加部门规则' })[0]!);
    expect(screen.getByText('1 条规则')).toBeInTheDocument();

    // Save schedule & routes
    await user.click(screen.getByRole('button', { name: '保存排程配置' }));
    await waitFor(() => expect(updateCampaign).toHaveBeenCalledWith('cmp-1', expect.objectContaining({
      sender_routes: [{ org_unit_id: 'org-fin', smtp_account_id: 'smtp-main' }],
    })));
  });
});
