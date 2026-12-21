import { useEffect, useMemo, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import { toast } from 'sonner';
import { listAttachments } from '@/api/content';
import { listPostProcessSteps, type StepConfig, type StepDefinitionMeta } from '@/api/exetools';
import { queryKeys } from '@/api/queryKeys';
import { useConfirm } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { generateUUID } from '@/lib/uuid';

export type StepTextLookup = (key: string) => string | undefined;
export type StepMetaMap = Record<string, StepDefinitionMeta>;
export interface ParamProp {
  type?: string; title?: string; description?: string; format?: string; default?: unknown;
  items?: { type?: string; format?: string };
}

export const REQUIRED_PLACEHOLDERS: ReadonlyArray<readonly [string, TranslationKey]> = [
  ['{{SERVER_IP}}', 'exetools.protocolFieldIp'],
  ['{{SERVER_PORT}}', 'exetools.protocolFieldPort'],
  ['{{PAYLOAD_ID}}', 'exetools.protocolFieldPayloadId'],
  ['{{TARGET_LABEL}}', 'exetools.protocolFieldTargetLabel'],
];
export const REQUIRED_TOKENS = REQUIRED_PLACEHOLDERS.map(([tok]) => tok);

export const INJECT_POINTS: ReadonlyArray<readonly [string, TranslationKey]> = [
  ['{{STEP_GLOBALS}}', 'exetools.injectGlobals'],
  ['{{STEP_FUNCTIONS}}', 'exetools.injectFunctions'],
  ['{{STEP_INIT}}', 'exetools.injectInit'],
  ['{{STEP_COLLECT}}', 'exetools.injectCollect'],
  ['{{STEP_JSON_FIELDS}}', 'exetools.injectJsonFields'],
  ['{{STEP_AFTER_REPORT}}', 'exetools.injectAfterReport'],
  ['{{STEP_CLEANUP}}', 'exetools.injectCleanup'],
];

export const missingPlaceholders = (code: string) => REQUIRED_TOKENS.filter(tok => !code.includes(tok));

export function parseSteps(raw: string | null | undefined): StepConfig[] {
  const trimmed = raw?.trim();
  if (!trimmed || trimmed === 'null' || trimmed === 'undefined') return [];
  let parsed: unknown;
  try { parsed = JSON.parse(trimmed); } catch { return []; }
  if (!Array.isArray(parsed)) return [];
  return parsed.flatMap(item => {
    if (!item || typeof item !== 'object') return [];
    const rec = item as Record<string, unknown>;
    if (typeof rec.step !== 'string') return [];
    const step: StepConfig = { step: rec.step, _key: typeof rec._key === 'string' && rec._key ? rec._key : generateUUID() };
    if (rec.params && typeof rec.params === 'object') step.params = rec.params as Record<string, unknown>;
    return [step];
  });
}

export function schemaProperties(meta: StepDefinitionMeta | undefined): Record<string, ParamProp> {
  const props = (meta?.params as { properties?: unknown } | undefined)?.properties;
  return props && typeof props === 'object' ? (props as Record<string, ParamProp>) : {};
}

export function newStep(name: string, meta: StepDefinitionMeta | undefined): StepConfig {
  const defaults: Record<string, unknown> = {};
  for (const [k, prop] of Object.entries(schemaProperties(meta))) if (prop.default !== undefined) defaults[k] = prop.default;
  return { step: name, params: Object.keys(defaults).length > 0 ? defaults : undefined, _key: generateUUID() };
}

export const stepLabel = (name: string, metas: StepMetaMap, t: StepTextLookup) =>
  t(`exetools.step.${name}.label`) || (metas[name]?.label ?? name);
export const stepDescription = (name: string, metas: StepMetaMap, t: StepTextLookup) =>
  t(`exetools.step.${name}.description`) || (metas[name]?.description ?? '');
export const paramText = (
  stepName: string, propKey: string, prop: ParamProp | undefined, field: 'title' | 'description', t: StepTextLookup,
): string =>
  t(`exetools.schema.${stepName}.${propKey}.${field}`)
  || (typeof prop?.[field] === 'string' && prop[field] ? prop[field] : field === 'title' ? propKey : '');

export function missingStepMarkers(steps: StepConfig[], metas: StepMetaMap, templateCode: string): string[] {
  const missing = new Set<string>();
  for (const s of steps) for (const m of metas[s.step]?.requires ?? []) if (!templateCode.includes(m)) missing.add(m);
  return [...missing];
}

export const copyWithToast = (text: string, message: string) => {
  void copyToClipboard(text).then(ok => { if (ok) toast.success(message); });
};

export function useStepMetas() {
  const query = useQuery({ queryKey: queryKeys.exetools.steps, queryFn: listPostProcessSteps, staleTime: Infinity });
  const metas = useMemo<StepMetaMap>(() => Object.fromEntries((query.data?.steps ?? []).map(m => [m.name, m])), [query.data]);
  const stepNames = useMemo(() => (query.data?.steps ?? []).map(s => s.name), [query.data]);
  return { query, metas, stepNames };
}

export function useAllAttachmentOptions() {
  return useQuery({
    queryKey: queryKeys.attachments.allOptions,
    queryFn: async () => {
      const items = await fetchAllPages((p, ps) => listAttachments(p, ps, ''), { pageSize: 100, maxPages: 5 });
      const byId = new Map<string, (typeof items)[number]>();
      for (const item of items) if (!byId.has(item.id)) byId.set(item.id, item);
      return [...byId.values()];
    },
    staleTime: 2 * 60_000,
  });
}

export function useCtrlSave(enabled: boolean, onSave: () => void) {
  const fnRef = useRef(onSave);
  useEffect(() => { fnRef.current = onSave; });
  useEffect(() => {
    if (!enabled) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || document.querySelector('[role="dialog"]')) return;
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 's') { e.preventDefault(); fnRef.current(); }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [enabled]);
}

export function useConfirmDiscard(dirty: boolean, prefix: 'tpl' | 'pp') {
  const { t } = useT();
  const { confirm } = useConfirm();
  return () =>
    dirty
      ? confirm({
          title: t(`exetools.${prefix}.discardTitle`), description: t(`exetools.${prefix}.discardMessage`),
          confirmLabel: t(`exetools.${prefix}.discardConfirm`), danger: true,
        })
      : Promise.resolve(true);
}
