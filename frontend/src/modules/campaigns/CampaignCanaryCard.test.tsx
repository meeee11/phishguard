import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Campaign } from '@/api/generated';
import type { CanaryStatus } from '@/api/campaigns';
import { renderWithProviders } from '@/test/renderWithProviders';
import { parseCanaryRecipients } from './campaignHelpers';
import { CampaignCanaryCard } from './CampaignCanaryCard';

vi.mock('@/api/campaigns', () => ({
  getCampaignCanary: vi.fn(),
  sendCampaignCanary: vi.fn(),
  clearCampaignCanary: vi.fn(),
}));

import { clearCampaignCanary, getCampaignCanary, sendCampaignCanary } from '@/api/campaigns';

const baseCampaign = (over: Partial<Campaign> = {}): Campaign => ({
  id: 'cmp-1', code: 'PG-2026-001', name: 'Q4 Drill', org_name: 'HQ', org_unit_id: '', status: 'draft',
  smtp_account_id: 'smtp-1', smtp_pool_id: '', email_template_id: 'tpl-1', site_service_id: 'site-1',
  build_recipe_id: '',
  notes: '', track_pixel: 1, redact_passwords: 0, send_batch_size: 20, send_interval_seconds: 60,
  send_per_email_interval_seconds: 0, send_per_email_interval_max_seconds: 0, batch_schedule: '',
  scheduled_at: 0, schedule_version: 1,
  created_at: 1700000000000, updated_at: 1700000000000, archived_at: 0, archive_size: 0, target_count: 50,
  ...over,
});

const emptyCanaryStatus = (over: Partial<CanaryStatus> = {}): CanaryStatus => ({
  campaign_id: 'cmp-1',
  site_running: true,
  tracking_base_url: 'https://sso.canary.test',
  track_pixel_enabled: true,
  has_form_pages: true,
  has_callback_rules: false,
  link_verified: false,
  full_chain_verified: false,
  summary: { total: 0, sent: 0, failed: 0, opened: 0, clicked: 0, qr_scanned: 0, visited: 0, downloaded: 0, submitted: 0, callback_captured: 0 },
  stages: { delivered: false, opened: false, clicked: false, visited: false, completed: false },
  targets: [],
  events: [],
  ...over,
});

describe('parseCanaryRecipients', () => {
  it('parses plain emails, named emails, deduplicates case-insensitively, and flags invalid entries', () => {
    const res = parseCanaryRecipients('qa1@corp.test, QA1@corp.test\n安全测试 <qa2@corp.test>; not-an-email');
    expect(res.recipients).toEqual([
      { email: 'qa1@corp.test' },
      { email: 'qa2@corp.test', display_name: '安全测试' },
    ]);
    expect(res.invalid).toEqual(['not-an-email']);
  });
});

describe('CampaignCanaryCard', () => {
  beforeEach(() => {
    vi.clearAllMocks();
  });

  it('sends canary emails and renders live telemetry', async () => {
    const user = userEvent.setup();
    vi.mocked(getCampaignCanary).mockResolvedValue(emptyCanaryStatus());
    const sentStatus = emptyCanaryStatus({
      summary: { total: 2, sent: 2, failed: 0, opened: 0, clicked: 0, qr_scanned: 0, visited: 0, downloaded: 0, submitted: 0, callback_captured: 0 },
      stages: { delivered: true, opened: false, clicked: false, visited: false, completed: false },
      targets: [
        {
          id: 'canary_1', campaign_id: 'cmp-1', email: 'qa1@corp.test', display_name: 'QA 1',
          smtp_account_id: 'smtp-1', smtp_account_name: 'Relay', send_status: 'sent', send_error: '',
          sent_at: 1700000001000, opened_at: null, clicked_at: null, qr_scanned_at: null,
          visited_at: null, downloaded_at: null, submitted_at: null, callback_at: null,
          last_event_type: 'email_sent', last_event_at: 1700000001000, last_ip: '',
          created_at: 1700000001000, updated_at: 1700000001000,
        },
      ],
    });
    vi.mocked(sendCampaignCanary).mockResolvedValue({
      status: sentStatus, attempted: 2, sent: 2, failed: 0,
      dkim_signed: true, inline_qr_count: 0, attachment_count: 0, skipped_target_build: false,
      tracking_base_url: 'https://sso.canary.test',
    });

    renderWithProviders(<CampaignCanaryCard campaign={baseCampaign()} precheckReady />);

    const textarea = await screen.findByPlaceholderText(/qa1@company\.com/);
    await user.type(textarea, 'qa1@corp.test\nqa2@corp.test');
    const sendBtn = screen.getByRole('button', { name: '发送先导试跑 (2)' });
    expect(sendBtn).toBeEnabled();
    await user.click(sendBtn);

    await waitFor(() => {
      expect(sendCampaignCanary).toHaveBeenCalledWith('cmp-1', {
        recipients: [{ email: 'qa1@corp.test' }, { email: 'qa2@corp.test' }],
        reset_previous: false,
      });
    });
    expect(await screen.findByText('qa1@corp.test')).toBeInTheDocument();
  });

  it('shows verified launch CTA and triggers official launch when precheck is ready', async () => {
    const user = userEvent.setup();
    const onLaunchOfficial = vi.fn();
    vi.mocked(getCampaignCanary).mockResolvedValue(emptyCanaryStatus({
      link_verified: true,
      full_chain_verified: true,
      summary: { total: 1, sent: 1, failed: 0, opened: 1, clicked: 1, qr_scanned: 0, visited: 1, downloaded: 0, submitted: 1, callback_captured: 0 },
      stages: { delivered: true, opened: true, clicked: true, visited: true, completed: true },
      targets: [
        {
          id: 'canary_1', campaign_id: 'cmp-1', email: 'qa1@corp.test', display_name: 'QA 1',
          smtp_account_id: 'smtp-1', smtp_account_name: 'Relay', send_status: 'sent', send_error: '',
          sent_at: 1700000001000, opened_at: 1700000002000, clicked_at: 1700000003000, qr_scanned_at: null,
          visited_at: 1700000004000, downloaded_at: null, submitted_at: 1700000005000, callback_at: null,
          last_event_type: 'form_submitted', last_event_at: 1700000005000, last_ip: '10.0.0.5',
          created_at: 1700000001000, updated_at: 1700000005000,
        },
      ],
    }));
    vi.mocked(clearCampaignCanary).mockResolvedValue({ cleared: 1 });

    renderWithProviders(
      <CampaignCanaryCard campaign={baseCampaign()} precheckReady onLaunchOfficial={onLaunchOfficial} />,
    );

    expect(await screen.findByText('全链路已验证')).toBeInTheDocument();
    const launchBtn = screen.getByRole('button', { name: '试跑通过 · 立即正式投递' });
    await user.click(launchBtn);
    expect(onLaunchOfficial).toHaveBeenCalledTimes(1);

    // One-click fill last test emails & CopyButton on tracking endpoint
    expect(screen.getByRole('button', { name: '复制地址' })).toBeInTheDocument();
    const fillBtn = screen.getByRole('button', { name: '填入上次测试邮箱 (1)' });
    await user.click(fillBtn);
    expect(screen.getByPlaceholderText(/qa1@company\.com/)).toHaveValue('QA 1 <qa1@corp.test>');
  });
});
