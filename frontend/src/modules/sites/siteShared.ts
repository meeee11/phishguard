import { useMemo } from 'react';
import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { getErrorMessage } from '@/api/client';
import { listScenarios } from '@/api/content';
import type { SiteConfig, SiteService } from '@/api/generated';
import { deleteSite, getSiteDeletionImpact, updateSite } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import type { ConfirmOptions } from '@/design-system';
import { useT, type I18nContextValue, type TranslationKey } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { safeHttpUrl } from '@/lib/format';
import { useUnsavedChangesGuard } from '@/lib/useUnsavedChangesGuard';

export type SiteT = I18nContextValue['t'];
export type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>;

export const toastErr = (err: unknown) => { toast.error(getErrorMessage(err)); };

export function copyWithToast(text: string, t: SiteT, okKey: TranslationKey = 'common.copied') {
  void copyToClipboard(text).then(ok => (ok ? toast.success(t(okKey)) : toast.error(t('common.copyFailed'))));
}

export function formatSiteAddr(site: SiteService, withScheme = false): string {
  if (withScheme) {
    return site.public_url || (site.serving_mode === 'domain'
      ? `${site.scheme}://${(site.hostnames ?? []).join(', ') || '—'}`
      : `${site.scheme}://${site.bind_addr}:${site.port}`);
  }
  return site.serving_mode === 'domain'
    ? (site.hostnames ?? []).join(', ') || site.public_url || site.name
    : `${site.bind_addr}:${site.port}`;
}

export function resolveSiteUrl(site: SiteService): string {
  if (site.public_url) return safeHttpUrl(site.public_url);
  if (site.serving_mode === 'domain') {
    const first = (site.hostnames ?? [])[0];
    return first ? safeHttpUrl(`${site.scheme}://${first}`) : '';
  }
  const host = site.bind_addr === '0.0.0.0' || !site.bind_addr ? '127.0.0.1' : site.bind_addr;
  return safeHttpUrl(`${site.scheme}://${host}:${site.port}`);
}

export function confirmStartSite(site: SiteService, confirm: ConfirmFn, t: SiteT) {
  return confirm({
    title: t('sites.startConfirmTitle'),
    description: t('sites.startConfirmDesc', { name: site.name, addr: formatSiteAddr(site) }),
    confirmLabel: t('sites.start'),
  });
}

export async function confirmAndDelete(opts: {
  confirm: ConfirmFn; qc: QueryClient; t: SiteT; title?: string; description: string;
  queryKey: readonly unknown[]; run: () => Promise<unknown>; onDeleted?: () => void;
}) {
  const ok = await opts.confirm({ title: opts.title ?? opts.t('common.confirmDeleteTitle'), description: opts.description, confirmLabel: opts.t('common.delete'), danger: true });
  if (!ok) return;
  try {
    await opts.run();
    toast.success(opts.t('common.deleted'));
    void opts.qc.invalidateQueries({ queryKey: opts.queryKey });
    opts.onDeleted?.();
  } catch (err) {
    toastErr(err);
  }
}

export async function confirmAndDeleteSite(site: SiteService, confirm: ConfirmFn, qc: QueryClient, t: SiteT, onDeleted?: () => void) {
  let description = t('sites.deleteConfirm', { name: site.name });
  try {
    const imp = await getSiteDeletionImpact(site.id);
    description = t('sites.deleteImpact', { logs: imp.visit_logs, assets: imp.assets, campaigns: imp.campaigns_bound });
  } catch { /* fallback */ }
  await confirmAndDelete({ confirm, qc, t, description, queryKey: queryKeys.sites.all, run: () => deleteSite(site.id), onDeleted });
}

export const formatClientIp = (ip?: string, xff?: string) => ({
  display: xff?.split(',')[0]?.trim() || ip || '—',
  title: xff ? `socket: ${ip || '—'} / XFF: ${xff}` : ip,
});

export function httpStatusTone(code: number, split4xx = false) {
  if (split4xx) return code >= 200 && code < 300 ? 'success' : code >= 300 && code < 400 ? 'info' : code >= 400 && code < 500 ? 'warning' : 'danger';
  return code >= 400 ? 'danger' : code >= 300 ? 'warning' : 'success';
}

export function useScenarioOptions(enabled = true, withDesc = true) {
  const q = useQuery({ queryKey: queryKeys.scenarios.picker(), queryFn: () => listScenarios(1, 100), enabled, staleTime: 60_000 });
  return useMemo(
    () => (q.data?.data ?? []).map(sc => ({ value: sc.id, label: sc.name, ...(withDesc ? { description: sc.description || undefined } : {}) })),
    [q.data, withDesc],
  );
}

export function useUnsavedSiteGuard(dirty: boolean) {
  const { t } = useT();
  useUnsavedChangesGuard({ dirty, blockSearchChange: true, title: t('common.unsavedCloseTitle'), description: t('common.unsavedCloseDesc'), confirmLabel: t('common.discardChanges') });
}

export function useSiteConfigMutation(
  site: SiteService,
  successKey: TranslationKey,
  extraKey?: readonly unknown[],
  onSaved?: (updated: SiteService) => void,
) {
  const { t } = useT();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (patch: Partial<SiteConfig>) => updateSite(site.id, { config: { ...(site.config ?? {}), ...patch } }),
    onSuccess: updated => {
      qc.setQueryData(queryKeys.sites.detail(site.id), updated);
      if (extraKey) void qc.invalidateQueries({ queryKey: extraKey });
      void qc.invalidateQueries({ queryKey: queryKeys.sites.all });
      onSaved?.(updated);
      toast.success(t(successKey));
    },
    onError: toastErr,
  });
}

export function buildReverseProxySnippet(site: SiteService, kind: 'nginx' | 'caddy'): string {
  let host = (site.hostnames ?? []).find(h => h.trim())?.trim() || 'portal.example.com';
  if (site.public_url) { try { host = new URL(site.public_url).hostname || host; } catch { /* fallback */ } }
  const upHost = site.bind_addr && site.bind_addr !== '0.0.0.0' && site.bind_addr !== '::' ? site.bind_addr : '127.0.0.1';
  const tls = site.scheme === 'https';
  const port = site.serving_mode === 'domain' ? (tls ? 443 : 80) : site.port || 8080;
  const upstream = `${tls ? 'https' : 'http'}://${upHost}:${port}`;
  if (kind === 'caddy') {
    const tlsBlock = tls ? '\n    transport http {\n      tls_insecure_skip_verify\n    }' : '';
    return `${host} {\n  reverse_proxy ${upstream} {\n    header_up Host {http.request.host}\n    header_up X-Real-IP {remote_host}\n    header_up X-Forwarded-For {remote_host}\n    header_up X-Forwarded-Proto {scheme}${tlsBlock}\n  }\n}`;
  }
  const tlsLines = tls ? '\n    proxy_ssl_server_name on;\n    proxy_ssl_verify off;' : '';
  return `server {\n  listen 443 ssl http2;\n  server_name ${host};\n\n  ssl_certificate     /etc/nginx/certs/${host}.crt;\n  ssl_certificate_key /etc/nginx/certs/${host}.key;\n\n  location / {\n    proxy_pass ${upstream};\n    proxy_http_version 1.1;\n    proxy_set_header Host $host;\n    proxy_set_header X-Real-IP $remote_addr;\n    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n    proxy_set_header X-Forwarded-Proto $scheme;${tlsLines}\n  }\n}`;
}
