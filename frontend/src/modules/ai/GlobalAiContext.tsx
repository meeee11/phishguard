import { lazy, Suspense, useCallback, useMemo, useRef, useState, type ReactNode } from 'react';
import { Spinner } from '@/design-system';
import {
  AiContextRegistry, GlobalAiContext, LLM_PREF_KEY, loadGlobalAiPanel, readLlmPref,
  type AiAssistantContext, type AiLlmPreference, type AiOpenIntent, type GlobalAiState,
} from './globalAiStore';

interface HostEntry {
  hostId: string;
  priority: number;
}

const LazyGlobalAiPanel = lazy(loadGlobalAiPanel);

export function GlobalAiPanelView({ embedded = false }: { embedded?: boolean }) {
  return (
    <Suspense
      fallback={(
        <div className="flex h-full min-h-[240px] items-center justify-center p-6">
          <Spinner size={22} />
        </div>
      )}
    >
      <LazyGlobalAiPanel embedded={embedded} />
    </Suspense>
  );
}

export function GlobalAiProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const [intent, setIntent] = useState<AiOpenIntent | null>(null);
  const [hosts, setHosts] = useState<HostEntry[]>([]);
  const [llmPref, setLlmPrefState] = useState<AiLlmPreference>(readLlmPref);
  const intentSeqRef = useRef(0);
  const [contextRegistry] = useState(() => new AiContextRegistry());

  const toggle = useCallback(() => setOpen(prev => !prev), []);

  const openWith = useCallback((next?: Omit<AiOpenIntent, 'seq'>) => {
    setOpen(true);
    if (next && Object.keys(next).length > 0) {
      intentSeqRef.current += 1;
      setIntent({ ...next, seq: intentSeqRef.current });
    }
  }, []);

  const consumeIntent = useCallback((seq: number) => {
    setIntent(prev => (prev && prev.seq === seq ? null : prev));
  }, []);

  const setLlmPref = useCallback((patch: Partial<AiLlmPreference>) => {
    setLlmPrefState(prev => {
      const next = { ...prev, ...patch };
      try { window.localStorage.setItem(LLM_PREF_KEY, JSON.stringify(next)); } catch { /* ignore */ }
      return next;
    });
  }, []);

  const upsertContext = useCallback((regId: string, priority: number, data: AiAssistantContext | null) => {
    contextRegistry.upsert(regId, priority, data);
  }, [contextRegistry]);

  const registerHost = useCallback((hostId: string, priority: number) => {
    setHosts(prev => [...prev.filter(h => h.hostId !== hostId), { hostId, priority }]);
    return () => {
      setHosts(prev => prev.filter(h => h.hostId !== hostId));
    };
  }, []);

  const activeHostId = useMemo(() => {
    if (hosts.length === 0) return null;
    let best = hosts[0]!;
    for (let i = 1; i < hosts.length; i++) {
      if (hosts[i]!.priority >= best.priority) best = hosts[i]!;
    }
    return best.hostId;
  }, [hosts]);

  const value = useMemo<GlobalAiState>(() => ({
    open, setOpen, toggle, openWith, intent, consumeIntent,
    contextRegistry, llmPref, setLlmPref, activeHostId, upsertContext, registerHost,
  }), [open, toggle, openWith, intent, consumeIntent, contextRegistry, llmPref, setLlmPref, activeHostId, upsertContext, registerHost]);

  return (
    <GlobalAiContext.Provider value={value}>
      {children}
      {open && activeHostId === null && (
        <div className="fixed inset-y-0 right-0 z-50 w-full max-w-[460px] shadow-2xl">
          <GlobalAiPanelView />
        </div>
      )}
    </GlobalAiContext.Provider>
  );
}
