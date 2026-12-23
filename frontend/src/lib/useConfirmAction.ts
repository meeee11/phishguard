import { useCallback } from 'react';
import { useQueryClient, type QueryClient, type QueryKey } from '@tanstack/react-query';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { useConfirm, type ConfirmOptions } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { invalidateQueryKeys } from './useAppMutation';

export function useConfirmAction() {
  const { confirm } = useConfirm();
  return useCallback((opts: ConfirmOptions, action: () => unknown) => {
    void (async () => { if (await confirm(opts)) await action(); })();
  }, [confirm]);
}

export interface ConfirmDeleteParams {
  title?: string;
  description: string;
  confirmLabel?: string;
  run: () => Promise<unknown>;
  invalidate?: readonly QueryKey[];
  onDeleted?: () => void;
}

export async function runConfirmedDelete(
  confirm: (opts: ConfirmOptions) => Promise<boolean>,
  qc: QueryClient,
  t: (key: TranslationKey) => string,
  opts: ConfirmDeleteParams,
): Promise<boolean> {
  const ok = await confirm({
    title: opts.title ?? t('common.confirmDeleteTitle'),
    description: opts.description,
    confirmLabel: opts.confirmLabel ?? t('common.delete'),
    danger: true,
  });
  if (!ok) return false;
  try {
    await opts.run();
    toast.success(t('common.deleted'));
    if (opts.invalidate?.length) invalidateQueryKeys(qc, ...opts.invalidate);
    opts.onDeleted?.();
    return true;
  } catch (err) {
    toast.error(getErrorMessage(err));
    return false;
  }
}

export function useConfirmDelete() {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  return useCallback(
    (opts: ConfirmDeleteParams) => runConfirmedDelete(confirm, qc, t, opts),
    [confirm, qc, t],
  );
}
