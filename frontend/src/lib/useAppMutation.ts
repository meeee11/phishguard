import { useMutation, useQueryClient, type QueryClient, type QueryKey, type UseMutationOptions } from '@tanstack/react-query';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';

export interface FieldErrorSink {
  clearAll: () => void;
  setFromError: (err: unknown) => unknown;
}

export function invalidateQueryKeys(qc: QueryClient, ...keys: readonly QueryKey[]): void {
  for (const queryKey of keys) void qc.invalidateQueries({ queryKey });
}

export interface AppMutationOptions<TData = unknown, TVars = void, TContext = unknown> {
  mutationFn: (vars: TVars) => Promise<TData>;
  invalidate?: readonly QueryKey[];
  successToast?: string | ((data: TData, vars: TVars) => string | null | undefined);
  errorFallback?: string;
  suppressErrorToast?: boolean;
  fieldErrors?: FieldErrorSink;
  onMutate?: UseMutationOptions<TData, Error, TVars, TContext>['onMutate'];
  onSuccess?: (data: TData, vars: TVars) => void;
  onError?: (err: Error, vars: TVars, ctx: TContext | undefined) => void;
  onSettled?: () => void;
}

export function useAppMutation<TData = unknown, TVars = void, TContext = unknown>(
  options: AppMutationOptions<TData, TVars, TContext>,
) {
  const qc = useQueryClient();
  return useMutation<TData, Error, TVars, TContext>({
    mutationFn: options.mutationFn,
    onMutate: options.onMutate,
    onSuccess: (data, vars) => {
      options.fieldErrors?.clearAll();
      const msg = typeof options.successToast === 'function' ? options.successToast(data, vars) : options.successToast;
      if (msg) toast.success(msg);
      options.onSuccess?.(data, vars);
      if (options.invalidate?.length) invalidateQueryKeys(qc, ...options.invalidate);
    },
    onError: (err, vars, ctx) => {
      options.fieldErrors?.setFromError(err);
      options.onError?.(err, vars, ctx);
      if (!options.suppressErrorToast) toast.error(getErrorMessage(err, options.errorFallback));
    },
    onSettled: () => options.onSettled?.(),
  });
}
