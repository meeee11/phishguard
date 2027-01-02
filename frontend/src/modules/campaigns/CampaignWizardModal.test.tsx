import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { zhCN } from '@/i18n/zh-CN';
import { renderWithProviders } from '@/test/renderWithProviders';
import { CampaignWizardModal } from './CampaignWizardModal';

const mockCreateCampaign = vi.hoisted(() => vi.fn());
const mockListOrgUnits = vi.hoisted(() => vi.fn());
const mockListEmailTemplates = vi.hoisted(() => vi.fn());
const mockListSites = vi.hoisted(() => vi.fn());
const mockListSmtpAccounts = vi.hoisted(() => vi.fn());
const mockListSmtpPools = vi.hoisted(() => vi.fn());

vi.mock('@/api/campaigns', () => ({ createCampaign: mockCreateCampaign }));
vi.mock('@/api/audience', () => ({
  listOrgUnits: mockListOrgUnits,
  listRosters: vi.fn().mockResolvedValue({ data: [], total: 0, page: 1, page_size: 20 }),
  getRoster: vi.fn().mockResolvedValue({ roster: {}, versions: [] }),
  listPeople: vi.fn().mockResolvedValue({ data: [], total: 0, page: 1, page_size: 20 }),
  resolvePeopleByAddresses: vi.fn().mockResolvedValue({ matched: {}, unmatched: [] }),
}));
vi.mock('@/api/content', () => ({ listEmailTemplates: mockListEmailTemplates }));
vi.mock('@/api/builder', () => ({ listRecipes: vi.fn().mockResolvedValue({ data: [], total: 0, page: 1, page_size: 50 }) }));
vi.mock('@/api/infra', () => ({
  listSites: mockListSites,
  listSmtpAccounts: mockListSmtpAccounts,
  listSmtpPools: mockListSmtpPools,
}));

describe('CampaignWizardModal', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockListOrgUnits.mockResolvedValue({ units: [] });
    mockListEmailTemplates.mockResolvedValue({
      data: [{ id: 'tpl-1', name: '密码重置通知', subject: '请及时修改密码', status: 'active' }],
      total: 1, page: 1, page_size: 100,
    });
    mockListSites.mockResolvedValue({
      data: [{ id: 'site-1', name: 'SSO 门户', status: 'running', bind_addr: '0.0.0.0', port: 8080, public_url: 'https://sso.example.test' }],
      total: 1, page: 1, page_size: 100,
    });
    mockListSmtpAccounts.mockResolvedValue({
      data: [{ id: 'smtp-def', name: '主发信账号', from_address: 'notice@example.test', mode: 'relay', is_default: 1 }],
      total: 1, page: 1, page_size: 100,
    });
    mockListSmtpPools.mockResolvedValue([]);
    mockCreateCampaign.mockResolvedValue({ id: 'cmp-new-1', name: 'Q1 安全意识演练' });
  });

  it('validates step 1, auto-picks default SMTP, collects targets, and creates campaign', async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();

    renderWithProviders(<CampaignWizardModal open onOpenChange={onOpenChange} />);

    // Step 0: Next button disabled when name is empty
    const nextBtn = screen.getByRole('button', { name: zhCN['common.nextStep'] });
    expect(nextBtn).toBeDisabled();

    await user.type(screen.getByPlaceholderText(zhCN['campaign.wizard.namePlaceholder']), '  Q1 安全意识演练  ');
    expect(nextBtn).toBeEnabled();

    // Advance to Step 1 (Resources)
    await user.click(nextBtn);
    await waitFor(() => {
      expect(mockListSmtpAccounts).toHaveBeenCalled();
    });

    // Advance to Step 2 (Targets)
    await user.click(screen.getByRole('button', { name: zhCN['common.nextStep'] }));

    // Review card shows auto-selected default SMTP account
    expect(await screen.findByText('主发信账号')).toBeInTheDocument();

    // Enter target emails with duplicate and an invalid entry, verify live warning
    const emailBox = screen.getByRole('textbox');
    await user.type(emailBox, 'alice@example.com\nbob@example.com\nalice@example.com\nnot-an-email');
    expect(screen.getByText('1 条格式异常')).toBeInTheDocument();
    expect(screen.getByText('已识别 2 个去重邮箱')).toBeInTheDocument();

    // Fix invalid entry and submit campaign creation
    await user.clear(emailBox);
    await user.type(emailBox, 'alice@example.com\nbob@example.com\nalice@example.com');
    expect(screen.getByText('2 个目标')).toBeInTheDocument();

    // Submit campaign creation
    await user.click(screen.getByRole('button', { name: zhCN['common.create'] }));
    await waitFor(() => {
      expect(mockCreateCampaign).toHaveBeenCalledWith(expect.objectContaining({
        name: 'Q1 安全意识演练',
        smtp_account_id: 'smtp-def',
        smtp_pool_id: '',
        track_pixel: 1,
        targets: ['alice@example.com', 'bob@example.com'],
      }));
    });
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });
});
