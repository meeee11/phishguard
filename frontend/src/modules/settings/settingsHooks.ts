import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQueryClient, type QueryKey, type UseMutationOptions } from '@tanstack/react-query';
import { toast } from 'sonner';
import { getErrorMessage, triggerBlobDownload } from '@/api/client';
export { triggerBlobDownload };
import { useConfirm, type ConfirmOptions } from '@/design-system';
import { useT } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { useUnsavedChangesGuard } from '@/lib/useUnsavedChangesGuard';

export const parsePosInt = (raw: string, fallback: number) => {
  const n = parseInt(raw, 10);
  return Number.isFinite(n) && n >= 1 ? n : fallback;
};

export function useSettingsUnsavedGuard(dirty: boolean) {
  const { t } = useT();
  useUnsavedChangesGuard({
    dirty, blockSearchChange: true,
    title: t('common.unsavedCloseTitle'), description: t('common.unsavedCloseDesc'), confirmLabel: t('common.discardChanges'),
  });
}

export function useConfirmAction() {
  const { confirm } = useConfirm();
  return useCallback((opts: ConfirmOptions, action: () => void | Promise<void>) => {
    void confirm(opts).then(ok => { if (ok) void action(); });
  }, [confirm]);
}

export function useSyncedDraft<TData, TDraft>(
  data: TData | undefined,
  toDraft: (data: TData) => TDraft,
  signature: (draft: TDraft) => string = JSON.stringify,
) {
  const [draft, setDraft] = useState<TDraft | null>(null);
  const [savedDraft, setSavedDraft] = useState<TDraft | null>(null);
  const [syncedSig, setSyncedSig] = useState('');
  const serverDraft = useMemo(() => (data !== undefined ? toDraft(data) : null), [data, toDraft]);
  const serverSig = useMemo(() => (serverDraft !== null ? signature(serverDraft) : ''), [serverDraft, signature]);
  const draftSig = useMemo(() => (draft !== null ? signature(draft) : ''), [draft, signature]);
  const dirty = Boolean(draft !== null && syncedSig && draftSig !== syncedSig);

  useEffect(() => {
    if (serverDraft === null || !serverSig || serverSig === syncedSig || (dirty && syncedSig !== '')) return;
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

export function useFormSaveShortcut(enabled: boolean, onSave: () => void) {
  const saveRef = useRef(onSave);
  useEffect(() => { saveRef.current = onSave; }, [onSave]);
  useEffect(() => {
    if (!enabled) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        saveRef.current();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [enabled]);
}

interface FieldErrorSink { clearAll: () => void; setFromError: (err: unknown) => unknown; }

export function useSettingsMutation<TData = unknown, TVars = void, TContext = unknown>(options: {
  mutationFn: (vars: TVars) => Promise<TData>;
  invalidate?: readonly QueryKey[];
  successToast?: string | ((data: TData, vars: TVars) => string | null | undefined);
  fieldErrors?: FieldErrorSink;
  suppressErrorToast?: boolean;
  onMutate?: UseMutationOptions<TData, Error, TVars, TContext>['onMutate'];
  onSuccess?: (data: TData, vars: TVars) => void;
  onError?: (err: Error, vars: TVars, ctx: TContext | undefined) => void;
  onSettled?: () => void;
}) {
  const qc = useQueryClient();
  return useMutation<TData, Error, TVars, TContext>({
    mutationFn: options.mutationFn,
    onMutate: options.onMutate,
    onSuccess: (data, vars) => {
      options.fieldErrors?.clearAll();
      options.onSuccess?.(data, vars);
      const msg = typeof options.successToast === 'function' ? options.successToast(data, vars) : options.successToast;
      if (msg) toast.success(msg);
      options.invalidate?.forEach(queryKey => void qc.invalidateQueries({ queryKey }));
    },
    onError: (err, vars, ctx) => {
      options.fieldErrors?.setFromError(err);
      options.onError?.(err, vars, ctx);
      if (!options.suppressErrorToast) toast.error(getErrorMessage(err));
    },
    onSettled: () => options.onSettled?.(),
  });
}

export function useCopyFeedback() {
  const { t } = useT();
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const timerRef = useRef<number | null>(null);
  useEffect(() => () => { if (timerRef.current !== null) window.clearTimeout(timerRef.current); }, []);
  const copy = useCallback(async (text: string, successMsg: string, key?: string) => {
    if (!(await copyToClipboard(text))) { toast.error(t('common.copyFailed')); return; }
    toast.success(successMsg);
    if (!key) return;
    setCopiedKey(key);
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => setCopiedKey(prev => (prev === key ? null : prev)), 2000);
  }, [t]);
  return { copiedKey, setCopiedKey, copy };
}
