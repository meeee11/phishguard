import { createContext, lazy, Suspense, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react';

const LazyConfirmDialog = lazy(() => import('./ConfirmDialog').then(m => ({ default: m.ConfirmDialog })));

export interface ConfirmOptions {
  title: string; description?: ReactNode; confirmLabel?: string; cancelLabel?: string; danger?: boolean;
}
interface ConfirmContextValue { confirm: (options: ConfirmOptions) => Promise<boolean> }
interface PendingConfirm { options: ConfirmOptions; resolve: (result: boolean) => void }

const ConfirmContext = createContext<ConfirmContextValue>({ confirm: () => Promise.resolve(false) });

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [active, setActive] = useState<PendingConfirm | null>(null);
  const queueRef = useRef<PendingConfirm[]>([]);
  const activeRef = useRef<PendingConfirm | null>(null);

  const confirm = useCallback((options: ConfirmOptions) => new Promise<boolean>(resolve => {
    const entry: PendingConfirm = { options, resolve };
    if (!activeRef.current) { activeRef.current = entry; setActive(entry); }
    else queueRef.current.push(entry);
  }), []);

  const settle = useCallback((result: boolean) => {
    activeRef.current?.resolve(result);
    const next = queueRef.current.shift() ?? null;
    activeRef.current = next;
    setActive(next);
  }, []);

  const ctxValue = useMemo(() => ({ confirm }), [confirm]);
  return (
    <ConfirmContext.Provider value={ctxValue}>
      {children}
      {active && <Suspense fallback={null}><LazyConfirmDialog options={active.options} onSettle={settle} /></Suspense>}
    </ConfirmContext.Provider>
  );
}

// eslint-disable-next-line react-refresh/only-export-components
export const useConfirm = (): ConfirmContextValue => useContext(ConfirmContext);
