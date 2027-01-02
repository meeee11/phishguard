import { createContext, useContext, useEffect, useId, useSyncExternalStore } from 'react';
import type { ResourceKind } from '@/api/builder';
import type { ScenarioAISiblingPage, SpamCheckResponse } from '@/api/content';
import { loadI18nChunks } from '@/i18n';

export type EmailAiMode = 'generate' | 'refine' | 'polish' | 'fix';
export type GlobalAiTab = 'context' | 'scenario-gen' | 'chat';

export interface EmailAiContextData {
  kind: 'email';
  id: string;
  title: string;
  subject: string;
  htmlBody: string;
  textBody: string;
  spamIssues: SpamCheckResponse['issues'];
  onApplyHtml: (nextHtml: string) => void;
  onCandidateChange: (candidateHtml: string | null) => void;
}

export interface ScenarioPageAiContextData {
  kind: 'scenario-page';
  id: string;
  title: string;
  path: string;
  pageType: string;
  htmlContent: string;
  submitPolicy: string;
  hasInlineFeedback: boolean;
  expectedActions: string[];
  scenarioName: string;
  themeCss: string;
  siblingPages: ScenarioAISiblingPage[];
  qualityIssues: string[];
  disabled: boolean;
  onApplyHtml: (nextHtml: string) => void;
  onCandidateChange: (candidateHtml: string | null) => void;
}

export interface BuilderAiContextData {
  kind: 'builder';
  id: string;
  resourceKind: ResourceKind;
  resourceName: string;
  current?: unknown;
  onAdopt: (draft: unknown) => void;
  onSelectKind?: (kind: ResourceKind) => void;
}

export interface ScenariosListAiContextData {
  kind: 'scenarios-list';
  id: string;
  onCreated: (scenarioId: string, name: string, pageCount: number) => void;
}

export type AiAssistantContext =
  | EmailAiContextData
  | ScenarioPageAiContextData
  | BuilderAiContextData
  | ScenariosListAiContextData;

export interface AiOpenIntent {
  seq: number;
  mode?: EmailAiMode;
  autoRun?: boolean;
  panelTab?: GlobalAiTab;
  builderKind?: ResourceKind;
}

export interface AiLlmPreference {
  configId: string;
  model: string;
}

interface ContextEntry {
  regId: string;
  priority: number;
  data: AiAssistantContext;
}

/**
 * External subscribable registry for active editor AI contexts.
 * Keeping context updates outside React state in GlobalAiProvider prevents
 * keystrokes inside editors from re-rendering AppShell and the whole route tree;
 * only GlobalAiPanel (when mounted) subscribes via useActiveAiContext().
 */
export class AiContextRegistry {
  private entries: ContextEntry[] = [];
  private snapshot: AiAssistantContext | null = null;
  private listeners = new Set<() => void>();

  upsert(regId: string, priority: number, data: AiAssistantContext | null): void {
    if (!data) {
      const idx = this.entries.findIndex(item => item.regId === regId);
      if (idx === -1) return;
      this.entries.splice(idx, 1);
    } else {
      const idx = this.entries.findIndex(item => item.regId === regId);
      if (idx === -1) this.entries.push({ regId, priority, data });
      else this.entries[idx] = { regId, priority, data };
    }
    this.recompute();
  }

  private recompute(): void {
    let best: ContextEntry | null = null;
    for (let i = 0; i < this.entries.length; i++) {
      const e = this.entries[i]!;
      if (!best || e.priority >= best.priority) best = e;
    }
    const next = best ? best.data : null;
    if (next === this.snapshot) return;
    this.snapshot = next;
    for (const fn of this.listeners) fn();
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  getSnapshot = (): AiAssistantContext | null => this.snapshot;
  getKindSnapshot = (): AiAssistantContext['kind'] | null => this.snapshot?.kind ?? null;
}

export interface GlobalAiState {
  open: boolean;
  setOpen: (open: boolean) => void;
  toggle: () => void;
  openWith: (intent?: Omit<AiOpenIntent, 'seq'>) => void;
  intent: AiOpenIntent | null;
  consumeIntent: (seq: number) => void;
  contextRegistry: AiContextRegistry;
  llmPref: AiLlmPreference;
  setLlmPref: (patch: Partial<AiLlmPreference>) => void;
  activeHostId: string | null;
  upsertContext: (regId: string, priority: number, data: AiAssistantContext | null) => void;
  registerHost: (hostId: string, priority: number) => () => void;
}

export const GlobalAiContext = createContext<GlobalAiState | null>(null);

export const LLM_PREF_KEY = 'pg:ai:llm-pref';

export function readLlmPref(): AiLlmPreference {
  try {
    const raw = window.localStorage.getItem(LLM_PREF_KEY);
    if (!raw) return { configId: '', model: '' };
    const parsed = JSON.parse(raw) as Partial<AiLlmPreference>;
    return {
      configId: typeof parsed.configId === 'string' ? parsed.configId : '',
      model: typeof parsed.model === 'string' ? parsed.model : '',
    };
  } catch {
    return { configId: '', model: '' };
  }
}

export const loadGlobalAiPanel = () =>
  Promise.all([
    import('./GlobalAiPanel'),
    loadI18nChunks('content', 'scenarios', 'redteam'),
  ]).then(([m]) => ({ default: m.GlobalAiPanel }));

export function useGlobalAi(): GlobalAiState {
  const ctx = useContext(GlobalAiContext);
  if (!ctx) throw new Error('useGlobalAi must be used within GlobalAiProvider');
  return ctx;
}

export function useActiveAiContext(): AiAssistantContext | null {
  const { contextRegistry } = useGlobalAi();
  return useSyncExternalStore(contextRegistry.subscribe, contextRegistry.getSnapshot, contextRegistry.getSnapshot);
}

export function useActiveAiContextKind(): AiAssistantContext['kind'] | null {
  const { contextRegistry } = useGlobalAi();
  return useSyncExternalStore(contextRegistry.subscribe, contextRegistry.getKindSnapshot, contextRegistry.getKindSnapshot);
}

export function useRegisterAiContext(data: AiAssistantContext | null, priority = 1) {
  const { upsertContext } = useGlobalAi();
  const regId = useId();
  useEffect(() => {
    upsertContext(regId, priority, data);
  }, [upsertContext, regId, priority, data]);
  useEffect(() => () => upsertContext(regId, priority, null), [upsertContext, regId, priority]);
}

export function useGlobalAiDockHost(hostId: string, priority: number, active = true): boolean {
  const { registerHost, activeHostId } = useGlobalAi();
  useEffect(() => {
    if (!active) return undefined;
    return registerHost(hostId, priority);
  }, [registerHost, hostId, priority, active]);
  return active && activeHostId === hostId;
}
