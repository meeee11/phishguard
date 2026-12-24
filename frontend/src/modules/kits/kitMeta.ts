import type { DrillKitKind, ScenarioPageSnapshot, ScenarioSnapshot } from '@/api/kits';
import type { BadgeTone } from '@/design-system';
import type { TranslationKey } from '@/i18n';
import { composeHtmlDocument } from '@/lib/htmlUtils';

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

const ROUTER_PATH_RE = /(^|\/)(router|redirect|dispatch|split|gate)(\/|$)/i;

function isStubPreviewPage(page: ScenarioPageSnapshot): boolean {
  if (page.page_type === 'redirect' || page.page_type === 'delay') return true;
  if (ROUTER_PATH_RE.test(page.path || '')) return true;
  const html = page.html_content || '';
  if (/<(form|input|button|table|svg|img)\b/i.test(html)) return false;
  const plainText = html.replace(/<style[\s\S]*?<\/style>/gi, '').replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim();
  return plainText.length < 90;
}

export function pickScenarioPreviewPage(scenario?: ScenarioSnapshot | null): {
  page: ScenarioPageSnapshot | null;
  index: number;
  skippedStub: boolean;
} {
  const pages = scenario?.pages ?? [];
  if (pages.length === 0) return { page: null, index: 0, skippedStub: false };
  const ep = scenario?.entry_page_path;
  const entryIdx = ep ? pages.findIndex(p => p.path === ep) : 0;
  const safeEntryIdx = entryIdx >= 0 ? entryIdx : 0;
  const entryPage = pages[safeEntryIdx]!;
  if (pages.length === 1 || !isStubPreviewPage(entryPage)) {
    return { page: entryPage, index: safeEntryIdx, skippedStub: false };
  }
  const formIdx = pages.findIndex((p, i) => i !== safeEntryIdx && p.page_type === 'form' && !isStubPreviewPage(p));
  if (formIdx >= 0) return { page: pages[formIdx]!, index: formIdx, skippedStub: true };
  const richIdx = pages.findIndex((p, i) => i !== safeEntryIdx && !isStubPreviewPage(p));
  if (richIdx >= 0) return { page: pages[richIdx]!, index: richIdx, skippedStub: true };
  return { page: entryPage, index: safeEntryIdx, skippedStub: false };
}

export function composeKitScenarioPagePreview(
  pageHtml: string, themeCss: string, layoutHtml: string, originalAccent: string, nextAccent: string,
): string {
  const css = applyPreviewAccent(themeCss || '', originalAccent, nextAccent);
  const rawPage = applyPreviewAccent(pageHtml || '', originalAccent, nextAccent);
  const layout = layoutHtml ? applyPreviewAccent(layoutHtml, originalAccent, nextAccent) : '';
  const doc = composeHtmlDocument(rawPage, { layoutHtml: layout, themeCss: css, wrapDocument: true });
  return SCENARIO_SAMPLES.reduce((acc, [k, v]) => acc.replaceAll(k, v), doc);
}
