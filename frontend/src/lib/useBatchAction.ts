import { useCallback, useState } from 'react';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { BatchResultResponse } from '@/api/generated';
import { useT } from '@/i18n';

export interface BatchActionOptions {
  execute: (ids: string[]) => Promise<BatchResultResponse>;
  onDone?: (result: BatchResultResponse) => void;
  successMessage?: (result: BatchResultResponse) => string;
}

export function useBatchAction({ execute, onDone, successMessage }: BatchActionOptions) {
  const { t } = useT();
  const [pending, setPending] = useState(false);

  const run = useCallback(async (ids: readonly string[]): Promise<BatchResultResponse | null> => {
    if (ids.length === 0 || pending) return null;
    setPending(true);
    try {
      const result = await execute([...ids]);
      const okCount = result.succeeded?.length ?? 0;
      const failCount = result.failed?.length ?? 0;
      if (failCount === 0) toast.success(successMessage ? successMessage(result) : t('common.batchSuccess', { count: okCount }));
      else if (okCount > 0) toast.info(t('common.batchPartialDetail', { succeeded: okCount, failed: failCount, reason: result.failed[0]?.error ?? '' }));
      else toast.error(result.failed[0]?.error ?? t('common.opFailed'));
      onDone?.(result);
      return result;
    } catch (err) {
      toast.error(getErrorMessage(err));
      return null;
    } finally {
      setPending(false);
    }
  }, [execute, onDone, pending, successMessage, t]);

  return { run, pending };
}
