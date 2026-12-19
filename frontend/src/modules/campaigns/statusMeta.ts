import type { BadgeTone } from '@/design-system';
import type { TranslationKey } from '@/i18n';

const CAMPAIGN_TONES: Record<string, BadgeTone> = {
  running: 'success', scheduled: 'info', paused: 'warning', completed: 'brand', cancelled: 'danger',
};
const CAMPAIGN_KEYS: Record<string, TranslationKey> = {
  draft: 'campaign.status.draft', scheduled: 'campaign.status.scheduled', running: 'campaign.status.running',
  paused: 'campaign.status.paused', completed: 'campaign.status.completed', cancelled: 'campaign.status.cancelled',
  archived: 'campaign.status.archived',
};
const SEND_TONES: Record<string, BadgeTone> = { sent: 'success', failed: 'danger', claimed: 'info' };
const SEND_KEYS: Record<string, TranslationKey> = {
  sent: 'campaign.sendStatus.sent', failed: 'campaign.sendStatus.failed', claimed: 'campaign.sendStatus.claimed',
};

export const campaignStatusTone = (status: string): BadgeTone => CAMPAIGN_TONES[status] ?? 'neutral';
export const campaignStatusKey = (status: string): TranslationKey => CAMPAIGN_KEYS[status] ?? 'campaign.status.draft';
export const sendStatusTone = (status: string): BadgeTone => SEND_TONES[status] ?? 'neutral';
export const sendStatusKey = (status: string): TranslationKey => SEND_KEYS[status] ?? 'campaign.sendStatus.pending';
