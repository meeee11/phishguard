import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

export function useSyncedDraft<TData, TDraft>(
  data: TData | undefined,
  toDraft: (data: TData) => TDraft,
  signature: (draft: TDraft) => string = JSON.stringify,
) {
  const [draft, setDraft] = useState<TDraft | null>(null);
  const [savedDraft, setSavedDraft] = useState<TDraft | null>(null);
  const [syncedSig, setSyncedSig] = useState<string | null>(null);
  const serverDraft = useMemo(() => (data !== undefined ? toDraft(data) : null), [data, toDraft]);
  const serverSig = useMemo(() => (serverDraft !== null ? signature(serverDraft) : null), [serverDraft, signature]);
  const draftSig = useMemo(() => (draft !== null ? signature(draft) : null), [draft, signature]);
  const dirty = Boolean(draft !== null && syncedSig !== null && draftSig !== syncedSig);

  useEffect(() => {
    if (serverDraft === null || serverSig === null || serverSig === syncedSig || (dirty && syncedSig !== null)) return;
    setSyncedSig(serverSig);
    setSavedDraft(serverDraft);
    setDraft(serverDraft);
  }, [serverDraft, serverSig, syncedSig, dirty]);

  const syncFrom = useCallback((nextData: TData) => {
    const next = toDraft(nextData);
    setSyncedSig(signature(next));
    setSavedDraft(next);
    setDraft(next);
  }, [toDraft, signature]);

  const reset = useCallback(() => {
    const target = savedDraft ?? serverDraft;
    if (target === null) return;
    setDraft(target);
    setSyncedSig(signature(target));
  }, [savedDraft, serverDraft, signature]);

  return { draft, setDraft, savedDraft: savedDraft ?? serverDraft, dirty, syncFrom, reset };
}

export function useSavedFeedback() {
  const [savedAt, setSavedAt] = useState<number | null>(null);
  const [justSaved, setJustSaved] = useState(false);
  const timerRef = useRef<number | null>(null);
  useEffect(() => () => { if (timerRef.current !== null) window.clearTimeout(timerRef.current); }, []);
  const markSaved = useCallback(() => {
    setSavedAt(Date.now());
    setJustSaved(true);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setJustSaved(false), 4000);
  }, []);
  return { savedAt, justSaved, markSaved };
}
