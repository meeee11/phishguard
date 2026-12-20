import type { DrillKitKind } from '@/api/kits';
import type { BadgeTone } from '@/design-system';
import type { TranslationKey } from '@/i18n';

/* eslint-disable no-restricted-syntax */
export const DEFAULT_KIT_ACCENT = '#2563eb';
export const KIT_ACCENT_SWATCHES = ['#2563eb', '#4f46e5', '#059669', '#0d9488', '#d97706', '#0f172a'] as const;
/* eslint-enable no-restricted-syntax */

export const KIT_CATEGORIES = ['general', 'workflow', 'mobile', 'tracking', 'awareness', 'custom'] as const;
export const KIT_CHANNELS = ['link', 'qr', 'multi_link', 'attachment'] as const;
export const KIT_DIFFICULTIES = ['easy', 'medium', 'hard'] as const;

const KIND_LABELS: Record<DrillKitKind, TranslationKey> = { bundle: 'kits.kind.bundle', email: 'kits.kind.email', scenario: 'kits.kind.scenario' };
const KIND_TONES: Record<DrillKitKind, BadgeTone> = { bundle: 'brand', email: 'info', scenario: 'warning' };
const CATEGORY_LABELS: Record<string, TranslationKey> = {
  general: 'kits.category.general', workflow: 'kits.category.workflow', mobile: 'kits.category.mobile',
  tracking: 'kits.category.tracking', awareness: 'kits.category.awareness',
};
const CHANNEL_LABELS: Record<string, TranslationKey> = { qr: 'kits.channel.qr', multi_link: 'kits.channel.multi_link', attachment: 'kits.channel.attachment' };
const DIFFICULTY_LABELS: Record<string, TranslationKey> = { medium: 'kits.difficulty.medium', hard: 'kits.difficulty.hard' };

export const kitKindLabelKey = (k: DrillKitKind): TranslationKey => KIND_LABELS[k];
export const kitKindTone = (k: DrillKitKind): BadgeTone => KIND_TONES[k];
export const kitCategoryLabelKey = (c: string): TranslationKey => CATEGORY_LABELS[c] ?? 'kits.category.custom';
export const kitChannelLabelKey = (ch: string): TranslationKey => CHANNEL_LABELS[ch] ?? 'kits.channel.link';
export const kitDifficultyLabelKey = (d: string): TranslationKey => DIFFICULTY_LABELS[d] ?? 'kits.difficulty.easy';

export function applyPreviewAccent(html: string, originalAccent: string, nextAccent: string): string {
  if (!html) return html;
  let out = html.replaceAll('{{KIT_ACCENT}}', nextAccent);
  if (originalAccent && nextAccent && originalAccent.toLowerCase() !== nextAccent.toLowerCase()) {
    out = out.replaceAll(originalAccent, nextAccent);
  }
  return out;
}

const SCENARIO_SAMPLES: ReadonlyArray<[string, string]> = [
  ['{{.page.Title}}', 'Demo Preview'], ['{{.campaign.OrgName}}', 'Demo Org'],
  ['{{.target.DisplayName}}', 'Alice Zhang'], ['{{.target.Email}}', 'alice@example.test'],
  ['{{.target.OrgPath}}', 'Demo Dept'], ['{{.flow.email}}', 'alice@example.test'],
  ['{{.var.stage}}', 'demo_confirmed'],
];

export function composeKitScenarioPagePreview(
  pageHtml: string, themeCss: string, layoutHtml: string, originalAccent: string, nextAccent: string,
): string {
  const css = applyPreviewAccent(themeCss || '', originalAccent, nextAccent).replace(/<\/style/gi, '<\\/style');
  const rawPage = applyPreviewAccent(pageHtml || '', originalAccent, nextAccent);
  const contentPlaceholder = /\{\{\s*\.[cC]ontent\s*\}\}|\{\{CONTENT\}\}/;
  let doc = layoutHtml && contentPlaceholder.test(layoutHtml)
    ? applyPreviewAccent(layoutHtml, originalAccent, nextAccent).replace(contentPlaceholder, () => rawPage)
    : rawPage;
  if (!/<html[\s>]/i.test(doc)) {
    doc = `<!DOCTYPE html><html><head><meta charset="utf-8"><style>${css}</style></head><body>${doc}</body></html>`;
  } else if (css) {
    doc = /<\/head>/i.test(doc) ? doc.replace(/<\/head>/i, () => `<style>${css}</style></head>`) : `<style>${css}</style>${doc}`;
  }
  return SCENARIO_SAMPLES.reduce((acc, [k, v]) => acc.replaceAll(k, v), doc);
}
