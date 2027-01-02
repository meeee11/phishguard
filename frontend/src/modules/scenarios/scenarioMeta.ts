import type { TranslationKey } from '@/i18n';

export type ScenarioTFn = (key: TranslationKey, params?: Record<string, string | number>) => string;

export const ACCESS_POLICY_KEY: Record<string, TranslationKey> = {
  visited_or_current: 'scenarios.policy.visitedOrCurrent',
  current_only: 'scenarios.policy.currentOnly',
  open: 'scenarios.policy.open',
};

export const STATUS_KEY: Record<string, TranslationKey> = {
  active: 'scenarios.status.active',
  draft: 'scenarios.status.draft',
  archived: 'scenarios.status.archived',
};

export const labelOf = (t: ScenarioTFn, map: Record<string, TranslationKey>, key: string) =>
  (map[key] ? t(map[key]) : key);

export const selectOpts = (t: ScenarioTFn, keys: readonly string[], map: Record<string, TranslationKey>) =>
  keys.map(value => ({ value, label: labelOf(t, map, value) }));

export const statusTone = (s: string): 'success' | 'warning' | 'neutral' =>
  (s === 'active' ? 'success' : s === 'draft' ? 'warning' : 'neutral');
