import { useEffect, useRef, useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import type { SMTPAccountResponse } from '@/api/generated';
import { createSmtpAccount, updateSmtpAccount } from '@/api/infra';
import { useConfirm } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { headersMapToRows, rowsToHeadersMap } from './customHeaders';

export const POOL_STRATEGY_KEY: Record<string, TranslationKey> = {
  round_robin: 'smtp.strategy.roundRobin',
  failover: 'smtp.strategy.failover',
  weighted: 'smtp.strategy.weighted',
};

export const parsePort = (raw: string): number => {
  const p = Number.parseInt(raw, 10);
  return Number.isInteger(p) ? p : 0;
};

export const domainFromEmail = (email: string): string => {
  const at = email.lastIndexOf('@');
  return at < 0 ? '' : email.slice(at + 1).trim().toLowerCase();
};

export type AcctErrKey =
  | 'name' | 'from_address' | 'from_name' | 'host' | 'port' | 'username'
  | 'password' | 'ehlo_name' | 'dkim_domain' | 'dkim_selector' | 'dkim_private_key' | 'custom_headers'
  | 'min_interval_sec' | 'daily_cap' | 'hourly_cap';

export function initAccountForm(editing: SMTPAccountResponse | null, clone: SMTPAccountResponse | null) {
  const s = editing ?? clone;
  return {
    name: editing ? editing.name : clone ? `${clone.name} (Copy)` : '',
    mode: s?.mode === 'direct_mx' ? 'direct_mx' : 'relay',
    host: s?.host ?? '', portInput: String(s?.port || 587), tlsMode: s?.tls_mode || 'starttls',
    username: s?.username ?? '', password: '',
    fromName: s?.from_name ?? '', fromAddr: s?.from_address ?? '', ehlo: s?.ehlo_name ?? '',
    status: s?.status === 'disabled' ? 'disabled' : 'active',
    dkimEnabled: Boolean(s?.dkim_enabled), dkimDomain: s?.dkim_domain ?? '', dkimSelector: s?.dkim_selector ?? '',
    dkimPrivateKey: '', clearDkimKey: false,
    warmupEnabled: Boolean(s?.warmup_enabled), warmupStartCap: s?.warmup_start_cap || 20,
    warmupDailyStep: s?.warmup_daily_step || 20, resetWarmup: false,
    minIntervalSec: s?.min_interval_sec ?? 0,
    dailyCap: s?.daily_cap ?? 0,
    hourlyCap: s?.hourly_cap ?? 0,
    headerRows: headersMapToRows(s?.custom_headers),
  };
}

export type AccountForm = ReturnType<typeof initAccountForm>;

export const accountFormSig = (f: AccountForm): string =>
  JSON.stringify({ ...f, portInput: parsePort(f.portInput), headerRows: rowsToHeadersMap(f.headerRows) });

export function submitAccountForm(editing: SMTPAccountResponse | null, f: AccountForm) {
  const mx = f.mode === 'direct_mx', port = parsePort(f.portInput) || 587, key = f.dkimPrivateKey.trim();
  const hdrs = rowsToHeadersMap(f.headerRows);
  const startCap = Math.max(1, Number(f.warmupStartCap) || 20), step = Math.max(0, Number(f.warmupDailyStep) || 0);
  const minIntervalSec = Math.max(0, Number(f.minIntervalSec) || 0);
  const dailyCap = Math.max(0, Number(f.dailyCap) || 0);
  const hourlyCap = Math.max(0, Number(f.hourlyCap) || 0);
  const base = {
    name: f.name.trim(), mode: f.mode, tls_mode: mx ? 'starttls' : f.tlsMode,
    from_name: f.fromName.trim(), from_address: f.fromAddr.trim(), ehlo_name: f.ehlo.trim(), dkim_enabled: f.dkimEnabled,
  };
  if (editing) {
    return updateSmtpAccount(editing.id, {
      ...base, expected_revision: editing.updated_at ?? 0, status: f.status,
      host: mx ? undefined : f.host.trim(), port: mx ? undefined : port,
      username: mx ? undefined : f.username.trim(), password: mx || !f.password ? undefined : f.password,
      dkim_domain: f.dkimDomain.trim(), dkim_selector: f.dkimSelector.trim(),
      dkim_private_key: f.clearDkimKey ? undefined : key || undefined, clear_dkim_key: f.clearDkimKey,
      custom_headers: hdrs, warmup_enabled: f.warmupEnabled,
      warmup_start_cap: f.warmupEnabled ? startCap : 0, warmup_daily_step: f.warmupEnabled ? step : 0,
      reset_warmup: f.resetWarmup || undefined,
      min_interval_sec: minIntervalSec, daily_cap: dailyCap, hourly_cap: hourlyCap,
    });
  }
  return createSmtpAccount({
    ...base, status: 'active',
    host: mx ? '' : f.host.trim(), port: mx ? 0 : port,
    username: mx ? '' : f.username.trim(), password: mx ? '' : f.password,
    dkim_domain: f.dkimDomain.trim() || undefined, dkim_selector: f.dkimSelector.trim() || undefined,
    dkim_private_key: key || undefined, custom_headers: Object.keys(hdrs).length > 0 ? hdrs : undefined,
    warmup_enabled: f.warmupEnabled || undefined,
    warmup_start_cap: f.warmupEnabled ? startCap : undefined, warmup_daily_step: f.warmupEnabled ? step : undefined,
    min_interval_sec: minIntervalSec || undefined, daily_cap: dailyCap || undefined, hourly_cap: hourlyCap || undefined,
  });
}

export function useConfirmDelete() {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  return async (description: string, run: () => Promise<void>, queryKey: string[]) => {
    if (!(await confirm({ title: t('common.confirmDeleteTitle'), description, danger: true }))) return;
    try { await run(); toast.success(t('common.deleted')); void qc.invalidateQueries({ queryKey }); }
    catch (err) { toast.error(getErrorMessage(err)); }
  };
}

export function useGuardedProbe<TArg, TRes>(
  activeId: string | null,
  fn: (id: string, arg: TArg) => Promise<TRes>,
  opts?: { autoArg?: TArg; onSuccess?: (data: TRes) => void; onError?: (err: unknown) => void; onReset?: () => void },
) {
  const [result, setResult] = useState<TRes | null>(null);
  const [error, setError] = useState<string | null>(null);
  const activeRef = useRef<string | null>(null);
  const seqRef = useRef(0);

  const mutation = useMutation({
    mutationFn: async ({ id, arg, seq }: { id: string; arg: TArg; seq: number }) => ({ id, seq, data: await fn(id, arg) }),
    onSuccess: ({ id, seq, data }) => {
      if (activeRef.current !== id || seqRef.current !== seq) return;
      setError(null); setResult(data); opts?.onSuccess?.(data);
    },
    onError: (err, vars) => {
      if (activeRef.current !== vars.id || seqRef.current !== vars.seq) return;
      setError(getErrorMessage(err)); opts?.onError?.(err);
    },
  });

  const run = (id: string, arg: TArg) => {
    seqRef.current += 1; setResult(null); setError(null);
    mutation.mutate({ id, arg, seq: seqRef.current });
  };

  useEffect(() => {
    activeRef.current = activeId;
    if (activeId && opts && 'autoArg' in opts) run(activeId, opts.autoArg as TArg);
    else { seqRef.current += 1; setResult(null); setError(null); opts?.onReset?.(); mutation.reset(); }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeId]);

  return { result, error, isPending: mutation.isPending, run };
}
