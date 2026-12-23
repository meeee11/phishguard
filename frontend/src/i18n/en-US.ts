import { core } from './chunks/en-US/core';
import { scenarios } from './chunks/en-US/scenarios';
import { campaign } from './chunks/en-US/campaign';
import { settings } from './chunks/en-US/settings';
import { sites } from './chunks/en-US/sites';
import { audience } from './chunks/en-US/audience';
import { content } from './chunks/en-US/content';
import { smtp } from './chunks/en-US/smtp';
import { redteam } from './chunks/en-US/redteam';

export const enUS = {
  ...core,
  ...scenarios,
  ...campaign,
  ...settings,
  ...sites,
  ...audience,
  ...content,
  ...smtp,
  ...redteam,
} as const;
