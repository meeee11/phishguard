import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { renderWithProviders } from '@/test/renderWithProviders';
import { NotificationsWebhooksSection } from './IntegrationsSection';

vi.mock('@/api/system', () => ({
  getNotificationSettings: vi.fn(),
  updateNotificationSettings: vi.fn(),
  getNotificationWebhooks: vi.fn(),
  updateNotificationWebhooks: vi.fn(),
  testNotificationWebhook: vi.fn(),
}));

import {
  getNotificationSettings, getNotificationWebhooks, updateNotificationWebhooks,
} from '@/api/system';

const DEFAULT_5 = [
  'file_downloaded', 'credential_submitted', 'campaign_completed', 'campaign_auto_paused', 'form_submit_abuse',
];

describe('NotificationsWebhooksSection', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(getNotificationSettings).mockResolvedValue({ credential_alert_once: true });
    vi.mocked(getNotificationWebhooks).mockResolvedValue({
      feishu: { enabled: true, url: 'https://open.feishu.cn/open-apis/bot/v2/hook/abc', secret_set: false, events: DEFAULT_5 },
      wecom: { enabled: false, url: '', secret_set: false, events: DEFAULT_5 },
      dingtalk: { enabled: false, url: '', secret_set: false, events: DEFAULT_5 },
      webhook: { enabled: false, url: '', secret_set: false, events: DEFAULT_5 },
    });
    vi.mocked(updateNotificationWebhooks).mockImplementation(req => Promise.resolve({
      feishu: { enabled: req.feishu.enabled, url: req.feishu.url, secret_set: false, events: req.feishu.events ?? DEFAULT_5 },
      wecom: { enabled: req.wecom.enabled, url: req.wecom.url, secret_set: false, events: req.wecom.events ?? DEFAULT_5 },
      dingtalk: { enabled: req.dingtalk.enabled, url: req.dingtalk.url, secret_set: false, events: req.dingtalk.events ?? DEFAULT_5 },
      webhook: { enabled: req.webhook.enabled, url: req.webhook.url, secret_set: false, events: req.webhook.events ?? DEFAULT_5 },
    }));
  });

  it('supports toggling link_clicked, applying presets, and preventing saving an enabled channel with 0 events', async () => {
    const user = userEvent.setup();
    renderWithProviders(<NotificationsWebhooksSection />, { initialEntries: ['/settings?tab=notifications'] });

    const clickCheckbox = await screen.findByRole('checkbox', { name: '点击链接' });
    expect(clickCheckbox).toHaveAttribute('aria-checked', 'false');

    // Toggle link_clicked ON -> all 6 events selected -> save
    await user.click(clickCheckbox);
    expect(clickCheckbox).toHaveAttribute('aria-checked', 'true');
    const saveBtn = screen.getByRole('button', { name: '保存' });
    expect(saveBtn).toBeEnabled();
    await user.click(saveBtn);

    await waitFor(() => expect(updateNotificationWebhooks).toHaveBeenCalledTimes(1));
    expect(vi.mocked(updateNotificationWebhooks).mock.calls[0]?.[0]?.feishu.events).toContain('link_clicked');

    // Switch to "演练命中" preset (3 events: link_clicked, file_downloaded, credential_submitted)
    await user.click(screen.getByRole('button', { name: '演练命中' }));
    expect(screen.getByRole('checkbox', { name: '点击链接' })).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByRole('checkbox', { name: '演练完成' })).toHaveAttribute('aria-checked', 'false');

    // Unchecking all 3 remaining events blocks saving with inline alert
    await user.click(screen.getByRole('checkbox', { name: '点击链接' }));
    await user.click(screen.getByRole('checkbox', { name: '附件下载' }));
    await user.click(screen.getByRole('checkbox', { name: '凭据提交' }));
    expect(screen.getByRole('alert')).toHaveTextContent('启用推送时请至少选择 1 类推送事件');
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled();
  });
});
