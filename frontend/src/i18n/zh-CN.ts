import { core } from './chunks/zh-CN/core';
import { scenarios } from './chunks/zh-CN/scenarios';
import { campaign } from './chunks/zh-CN/campaign';
import { settings } from './chunks/zh-CN/settings';
import { sites } from './chunks/zh-CN/sites';
import { audience } from './chunks/zh-CN/audience';
import { content } from './chunks/zh-CN/content';
import { smtp } from './chunks/zh-CN/smtp';
import { redteam } from './chunks/zh-CN/redteam';

export const zhCN = {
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

export type TranslationKey = keyof typeof zhCN;
