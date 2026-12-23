import { useEffect, useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, ChevronDown, ChevronRight, Cloud, Copy, Download, ExternalLink, KeyRound, Play, ServerCog, Settings2, Square } from 'lucide-react';
import { toast } from 'sonner';
import type { SiteService } from '@/api/generated';
import { createSiteTunnelPreviewLink, getSiteTunnelStatus, installCloudflaredBinary, startSiteTunnel, stopSiteTunnel } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, Card, CardContent, Field, Segmented, Switch } from '@/design-system';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { formatBytes } from '@/lib/format';
import { buildReverseProxySnippet, toastErr } from './siteShared';
import { ProtocolSegmented, SecretTokenInput, UrlActions } from './siteUi';

type TunnelMode = 'quick' | 'named';
type ProxySnippetKind = 'nginx' | 'caddy';

export function SiteTunnelCard({ site, onPreviewLink, onEditSite }: {
  site: SiteService; onPreviewLink: (link: { url: string; expiresAt?: string }) => void; onEditSite?: () => void;
}) {
  const siteId = site.id;
  const siteRunning = site.status === 'running';
  const ingress = site.config?.ingress;
  const hasSavedToken = Boolean(site.has_cf_tunnel_token);
  const configuredAutoStart = Boolean(ingress?.tunnel_auto_start) && (ingress?.tunnel_mode === 'quick_tunnel' || ingress?.tunnel_mode === 'named_tunnel');

  const { t } = useT();
  const qc = useQueryClient();
  const wasDownloadingRef = useRef(false);

  const [tunnelMode, setTunnelMode] = useState<TunnelMode>(() => (ingress?.tunnel_mode === 'named_tunnel' ? 'named' : 'quick'));
  const [protocol, setProtocol] = useState<'http2' | 'quic'>(() => (ingress?.tunnel_protocol === 'quic' ? 'quic' : 'http2'));
  const [syncPublicUrl, setSyncPublicUrl] = useState(() => Boolean(ingress?.tunnel_sync_public_url));
  const [tunnelToken, setTunnelToken] = useState('');
  const [showToken, setShowToken] = useState(false);
  const [proxyOpen, setProxyOpen] = useState(false);
  const [proxyKind, setProxyKind] = useState<ProxySnippetKind>('nginx');

  useEffect(() => {
    setTunnelMode(ingress?.tunnel_mode === 'named_tunnel' ? 'named' : 'quick');
    setProtocol(ingress?.tunnel_protocol === 'quic' ? 'quic' : 'http2');
    setSyncPublicUrl(Boolean(ingress?.tunnel_sync_public_url));
    setTunnelToken(''); setShowToken(false);
  }, [siteId, ingress?.tunnel_mode, ingress?.tunnel_protocol, ingress?.tunnel_sync_public_url]);

  const tunnelQuery = useQuery({
    queryKey: queryKeys.sites.tunnel(siteId), queryFn: () => getSiteTunnelStatus(siteId), enabled: Boolean(siteId),
    refetchInterval: q => (q.state.data?.downloading || q.state.data?.state === 'starting' ? 1000 : false),
  });
  const status = tunnelQuery.data;

  useEffect(() => {
    if (!status) return;
    if (wasDownloadingRef.current && !status.downloading) {
      if (status.download_error) toast.error(status.download_error);
      else if (status.binary_available) toast.success(t('sites.tunnel.downloadComplete'));
    }
    wasDownloadingRef.current = status.downloading;
  }, [status, t]);

  const installMutation = useMutation({
    mutationFn: () => installCloudflaredBinary(),
    onSuccess: next => { qc.setQueryData(queryKeys.sites.tunnel(siteId), { ...next, site_id: siteId }); wasDownloadingRef.current = true; toast.info(t('sites.tunnel.downloadStarted')); },
    onError: toastErr,
  });

  const startMutation = useMutation({
    mutationFn: () =>
      tunnelMode === 'named'
        ? startSiteTunnel(siteId, { mode: 'named', protocol, ...(tunnelToken.trim() ? { tunnel_token: tunnelToken.trim() } : {}) })
        : startSiteTunnel(siteId, { mode: 'quick', protocol, sync_public_url: syncPublicUrl }),
    onSuccess: next => {
      setTunnelToken(''); setShowToken(false);
      qc.setQueryData(queryKeys.sites.tunnel(siteId), next);
      void qc.invalidateQueries({ queryKey: queryKeys.sites.all });
      toast.success(t('sites.tunnel.startedToast'));
    },
    onError: err => { void qc.invalidateQueries({ queryKey: queryKeys.sites.tunnel(siteId) }); toastErr(err); },
  });

  const stopMutation = useMutation({
    mutationFn: () => stopSiteTunnel(siteId),
    onSuccess: next => { qc.setQueryData(queryKeys.sites.tunnel(siteId), next); void qc.invalidateQueries({ queryKey: queryKeys.sites.all }); toast.success(t('sites.tunnel.stoppedToast')); },
    onError: toastErr,
  });

  const previewMutation = useMutation({
    mutationFn: () => createSiteTunnelPreviewLink(siteId),
    onSuccess: res => { onPreviewLink({ url: res.url, expiresAt: res.expires_at }); void copyWithToast(res.url, t('sites.tunnel.previewCopiedToast'), t('common.copyFailed')); },
    onError: toastErr,
  });

  const proxySnippet = useMemo(() => (proxyOpen ? buildReverseProxySnippet(site, proxyKind) : ''), [proxyOpen, site, proxyKind]);
  if (!status) return null;

  const isRunning = status.state === 'running';
  const isStarting = status.state === 'starting' || startMutation.isPending;
  const isError = status.state === 'error';
  const isRunningNamed = status.mode === 'named';
  const canStart = siteRunning && !isStarting && (tunnelMode === 'quick' || hasSavedToken || tunnelToken.trim().length > 0);
  const downloadPct = status.downloading && status.total_bytes && status.total_bytes > 0
    ? Math.min(100, Math.round(((status.downloaded_bytes ?? 0) / status.total_bytes) * 100)) : null;

  const badge = status.downloading
    ? { tone: 'info' as const, label: t('sites.tunnel.downloading'), pulse: true }
    : isRunning ? { tone: 'success' as const, label: t('sites.tunnel.stateRunning'), pulse: true }
      : isStarting ? { tone: 'info' as const, label: t('sites.tunnel.stateStarting'), pulse: true }
        : isError ? { tone: 'danger' as const, label: t('sites.tunnel.stateError'), pulse: false }
          : { tone: 'neutral' as const, label: t('sites.tunnel.stateStopped'), pulse: false };

  return (
    <Card className="mb-5">
      <CardContent className="space-y-3 py-3.5 text-xs">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <Cloud className="h-4 w-4 shrink-0 text-brand" />
              <span className="text-sm font-semibold text-ink">{t('sites.tunnel.title')}</span>
              <Badge size="sm" tone={badge.tone} dot pulse={badge.pulse}>{badge.label}</Badge>
              {isRunning && <Badge size="sm" tone={isRunningNamed ? 'brand' : 'info'}>{t(isRunningNamed ? 'sites.tunnel.modeNamedBadge' : 'sites.tunnel.modeQuickBadge')}</Badge>}
              {hasSavedToken && <Badge size="sm" tone="success"><KeyRound className="h-3 w-3" />{t('sites.tunnel.tokenSavedBadge')}</Badge>}
              {configuredAutoStart && <Badge size="sm" tone="neutral">{t('sites.tunnel.autoStartBadge')}</Badge>}
              {status.binary_available ? (
                <Badge size="sm" tone="neutral">{t('sites.tunnel.binaryReady', { source: t(status.binary_source === 'system' ? 'sites.tunnel.sourceSystem' : 'sites.tunnel.sourceManaged') })}</Badge>
              ) : <Badge size="sm" tone="warning">{t('sites.tunnel.binaryMissing')}</Badge>}
            </div>
            <p className="text-[11px] leading-relaxed text-ink-muted">{t('sites.tunnel.desc')}</p>
          </div>

          <div className="flex shrink-0 flex-wrap items-center gap-2">
            {onEditSite && <Button size="sm" variant="secondary" onClick={onEditSite}><Settings2 className="h-3.5 w-3.5" />{t('sites.tunnel.configureBtn')}</Button>}
            {!status.binary_available ? (
              status.download_supported && (
                <Button size="sm" variant="primary" disabled={status.downloading || installMutation.isPending} loading={status.downloading || installMutation.isPending} onClick={() => installMutation.mutate()}>
                  <Download className="h-3.5 w-3.5" />{t('sites.tunnel.installBtn')}
                </Button>
              )
            ) : isRunning ? (
              <>
                {status.public_url && <Button size="sm" variant="secondary" loading={previewMutation.isPending} onClick={() => previewMutation.mutate()}><ExternalLink className="h-3.5 w-3.5" />{t('sites.tunnel.previewBtn')}</Button>}
                <Button size="sm" variant="secondary" loading={stopMutation.isPending} onClick={() => stopMutation.mutate()}><Square className="h-3.5 w-3.5" />{t('sites.tunnel.stopBtn')}</Button>
              </>
            ) : (
              <Button size="sm" variant="primary" disabled={!canStart} loading={isStarting} onClick={() => startMutation.mutate()}>
                <Play className="h-3.5 w-3.5" />{t(tunnelMode === 'named' ? 'sites.tunnel.startNamedBtn' : 'sites.tunnel.startBtn')}
              </Button>
            )}
          </div>
        </div>

        {status.downloading && (
          <div className="space-y-1.5 rounded-lg border border-brand-border bg-brand-soft/35 p-2.5">
            <div className="flex items-center justify-between gap-2 font-medium text-brand-ink">
              <span>{t('sites.tunnel.downloading')}</span>
              <span className="font-mono tnum">{formatBytes(status.downloaded_bytes ?? 0)}{status.total_bytes ? ` / ${formatBytes(status.total_bytes)} (${downloadPct ?? 0}%)` : ''}</span>
            </div>
            <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted">
              <div className="h-full rounded-full bg-brand transition-[width] duration-300" style={{ width: `${downloadPct ?? 25}%` }} />
            </div>
          </div>
        )}

        {!status.binary_available && !status.download_supported && <div className="text-[11px] text-warning-ink">{t('sites.tunnel.manualInstallHint')}</div>}
        {status.download_error && !status.downloading && <Alert tone="danger" title={t('common.loadFailed')}>{status.download_error}</Alert>}
        {isError && status.error && <Alert tone="danger" title={t('sites.tunnel.stateError')}>{status.error}</Alert>}

        {status.binary_available && !isRunning && (
          <div className="space-y-2.5 border-t border-border/70 pt-2.5">
            {siteRunning ? (
              <>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Segmented<TunnelMode> size="sm" value={tunnelMode} onChange={setTunnelMode} options={[{ value: 'quick', label: t('sites.tunnel.modeQuick') }, { value: 'named', label: t('sites.tunnel.modeNamed') }]} />
                  <ProtocolSegmented value={protocol} onChange={setProtocol} />
                </div>
                {tunnelMode === 'quick' ? (
                  <Switch checked={syncPublicUrl} disabled={isStarting} onCheckedChange={setSyncPublicUrl} label={t('sites.tunnel.syncPublicUrl')} className="text-xs text-ink-secondary" />
                ) : (
                  <Field label={t('sites.tunnel.tokenLabel')} hint={t(hasSavedToken ? 'sites.tunnel.tokenSavedHint' : 'sites.tunnel.tokenHint')}>
                    <SecretTokenInput value={tunnelToken} disabled={isStarting} placeholder={t(hasSavedToken ? 'sites.tunnel.tokenOverridePlaceholder' : 'sites.tunnel.tokenPlaceholder')} show={showToken} onToggleShow={() => setShowToken(p => !p)} onChange={setTunnelToken} />
                  </Field>
                )}
              </>
            ) : <span className="text-[11px] text-ink-muted">{t('sites.tunnel.needsRunning')}</span>}
          </div>
        )}

        {isRunning && status.public_url && (
          <div className="space-y-2 border-t border-border/70 pt-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-success-border/60 bg-success-soft/25 px-3 py-2">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <code className="truncate font-mono text-xs font-semibold text-ink">{status.public_url}</code>
                {status.synced_public_url && <Badge size="sm" tone="warning">{t('sites.tunnel.syncedBadge')}</Badge>}
              </div>
              <UrlActions url={status.public_url} />
            </div>
            {!isRunningNamed && <div className="flex items-start gap-1.5 text-[11px] text-warning-ink"><AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" /><span>{t('sites.tunnel.disclaimer')}</span></div>}
          </div>
        )}

        {isRunning && !status.public_url && <div className="border-t border-border/70 pt-2.5"><Alert tone="success">{t('sites.tunnel.namedRunningHint')}</Alert></div>}

        <div className="border-t border-border/70 pt-2.5">
          <button type="button" aria-expanded={proxyOpen} onClick={() => setProxyOpen(p => !p)} className="flex w-full items-center justify-between gap-2 rounded-md py-1 text-left text-xs font-medium text-ink-secondary transition-colors hover:text-ink">
            <span className="inline-flex items-center gap-1.5"><ServerCog className="h-3.5 w-3.5 text-brand" />{t('sites.tunnel.proxyGenToggle')}</span>
            {proxyOpen ? <ChevronDown className="h-3.5 w-3.5 text-ink-muted" /> : <ChevronRight className="h-3.5 w-3.5 text-ink-muted" />}
          </button>
          {proxyOpen && (
            <div className="mt-2.5 space-y-2 rounded-lg border border-border bg-surface-muted/35 p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <Segmented<ProxySnippetKind> size="sm" value={proxyKind} onChange={setProxyKind} options={[{ value: 'nginx', label: 'Nginx' }, { value: 'caddy', label: 'Caddy' }]} />
                <Button size="xs" variant="secondary" onClick={() => void copyWithToast(proxySnippet, t('common.copied'), t('common.copyFailed'))}><Copy className="h-3 w-3" />{t('sites.tunnel.proxyCopySnippet')}</Button>
              </div>
              <p className="text-[11px] leading-relaxed text-ink-muted">{t('sites.tunnel.proxyGenDesc')}</p>
              <pre className="overflow-x-auto rounded-md border border-border bg-surface p-2.5 font-mono text-[11px] leading-relaxed text-ink">{proxySnippet}</pre>
            </div>
          )}
        </div>
      </CardContent>
    </Card>
  );
}
