import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { ExternalLink, Eye, FileJson, RefreshCw } from 'lucide-react';
import {
  Alert, Badge, Button, Combobox, CopyButton, EmptyState, Field, Modal, ModalFooter,
  Segmented, Select, Sheet, Skeleton, useConfirm,
} from '@/design-system';
import { getErrorMessage } from '@/api/client';
import { queryKeys } from '@/api/queryKeys';
import {
  getEvidenceQuota, getHost, getRun, listHosts, mergeHost, pinEvidence, revokeBeaconPayload,
  type BeaconHost, type Evidence,
} from '@/api/beacon';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { fetchAllPages } from '@/lib/fetchAllPages';
import { formatBytes, formatDateTime } from '@/lib/format';
import { downloadJsonFile } from '@/lib/jsonFile';
import { isHostActive, useMinuteNow } from './beaconActivity';

const EvidenceGalleryPanel = lazy(() => import('./EvidenceGalleryPanel').then(m => ({ default: m.EvidenceGalleryPanel })));
const HostObservationsPanel = lazy(() => import('./HostObservationsPanel').then(m => ({ default: m.HostObservationsPanel })));

type DetailTab = 'observations' | 'evidence' | 'payloads' | 'raw';

function HostOnlineBadge({ lastSeenAt, floorMs }: { lastSeenAt: number | null; floorMs: number }) {
  const { t } = useT();
  const nowMs = useMinuteNow(floorMs);
  const online = isHostActive(lastSeenAt, nowMs);
  return (
    <Badge size="sm" tone={online ? 'success' : 'neutral'} dot pulse={online}>
      {online ? t('beacon.statusOnline') : t('beacon.statusOffline')}
    </Badge>
  );
}

interface BeaconDetailSheetProps {
  selectedHostId: string;
  selectedRunId: string;
  hosts: BeaconHost[];
  hostsUpdatedAt: number;
  listenerNameById: Map<string, string>;
  onClose: () => void;
  onSelectRun: (runId: string) => void;
  onRefresh: () => void;
  onError: (msg: string) => void;
}

export function BeaconDetailSheet({
  selectedHostId, selectedRunId, hosts, hostsUpdatedAt, listenerNameById,
  onClose, onSelectRun, onRefresh, onError,
}: BeaconDetailSheetProps) {
  const { t } = useT();
  const { confirm } = useConfirm();
  const navigate = useNavigate();
  const qc = useQueryClient();

  const [detailTab, setDetailTab] = useState<DetailTab>('observations');
  const [busy, setBusy] = useState('');
  const [localError, setLocalError] = useState('');
  const [revoked, setRevoked] = useState<ReadonlySet<string>>(new Set());
  const [mergeOpen, setMergeOpen] = useState(false);
  const [mergeSourceId, setMergeSourceId] = useState('');
  const [mergeCandidates, setMergeCandidates] = useState<BeaconHost[]>([]);

  useEffect(() => {
    setDetailTab('observations');
    setLocalError('');
  }, [selectedHostId, selectedRunId]);

  const errText = (e: unknown): string => getErrorMessage(e, t('beacon.listenerOpFailed'));

  const runDetailQuery = useQuery({
    queryKey: queryKeys.beacon.runDetail(selectedRunId),
    queryFn: () => getRun(selectedRunId),
    enabled: Boolean(selectedRunId),
  });
  const effectiveHostId = selectedHostId || runDetailQuery.data?.run.host_id || '';
  const detailQuery = useQuery({
    queryKey: queryKeys.beacon.hostDetail(effectiveHostId),
    queryFn: () => getHost(effectiveHostId),
    enabled: Boolean(effectiveHostId),
  });
  const quotaQuery = useQuery({
    queryKey: queryKeys.beacon.evidenceQuota,
    queryFn: getEvidenceQuota,
    staleTime: 30_000,
    enabled: Boolean(selectedHostId || selectedRunId),
  });

  const selectedHost = detailQuery.data?.host ?? runDetailQuery.data?.host ?? hosts.find(h => h.id === effectiveHostId) ?? null;
  const activeRun = runDetailQuery.data?.run ?? detailQuery.data?.runs?.find(r => r.id === selectedRunId) ?? null;
  const hostRuns = useMemo(() => detailQuery.data?.runs ?? [], [detailQuery.data]);
  const scopedObservations = useMemo(
    () => (selectedRunId ? (runDetailQuery.data?.observations ?? []) : (detailQuery.data?.observations ?? [])),
    [selectedRunId, runDetailQuery.data, detailQuery.data],
  );
  const scopedEvidence = useMemo(
    () => (selectedRunId ? (runDetailQuery.data?.evidence ?? []) : (detailQuery.data?.evidence ?? [])),
    [selectedRunId, runDetailQuery.data, detailQuery.data],
  );
  const displayHost = useMemo<BeaconHost | null>(() => {
    if (selectedHost) return selectedHost;
    if (!activeRun) return null;
    return {
      id: activeRun.host_id || activeRun.id,
      fingerprint: '',
      hostname: activeRun.hostname || 'Unknown',
      username: activeRun.username || '',
      domain: activeRun.domain || '',
      os_version: activeRun.os_version || '',
      mac_addresses: '',
      internal_ips: '',
      public_ip: activeRun.source_ip || '',
      first_seen_at: activeRun.started_at,
      last_seen_at: activeRun.received_at,
      checkin_count: 1,
      created_at: activeRun.created_at,
      updated_at: activeRun.received_at,
    };
  }, [selectedHost, activeRun]);

  const runScopeOptions = useMemo(() => [
    { value: '', label: t('beacon.runs.scopeAll', { count: hostRuns.length }) },
    ...hostRuns.map((r, idx) => {
      const labelTarget = r.target_label || r.artifact_filename || r.session_id.slice(0, 8);
      const counts = `${t('beacon.runs.obsCount', { count: r.observation_count ?? 0 })} / ${t('beacon.runs.evCount', { count: r.evidence_count ?? 0 })}`;
      return {
        value: r.id,
        label: `#${hostRuns.length - idx} · ${formatDateTime(r.received_at, true)} · ${labelTarget} (${counts})`,
      };
    }),
  ], [hostRuns, t]);

  const revoke = async (payloadId: string) => {
    const ok = await confirm({
      title: t('beacon.revoke.confirmTitle'),
      description: t('beacon.revoke.confirmDesc', { payloadId }),
      confirmLabel: t('beacon.revoke.confirmBtn'),
      danger: true,
    });
    if (!ok) return;
    setBusy(`rev:${payloadId}`);
    setLocalError('');
    try {
      await revokeBeaconPayload(payloadId);
      setRevoked(prev => new Set(prev).add(payloadId));
      toast.success(t('beacon.revoke.done'));
      void qc.invalidateQueries({ queryKey: queryKeys.beacon.hostDetail(effectiveHostId) });
      void qc.invalidateQueries({ queryKey: queryKeys.beacon.all });
      void qc.invalidateQueries({ queryKey: queryKeys.builder.payloadsAll });
    } catch (e) {
      const msg = errText(e);
      setLocalError(msg);
      onError(msg);
      toast.error(msg);
    } finally {
      setBusy('');
    }
  };

  const exportDetailJson = () => {
    if (selectedRunId && runDetailQuery.data) {
      downloadJsonFile(runDetailQuery.data, `run-${runDetailQuery.data.run.session_id || runDetailQuery.data.run.id}.json`);
      return;
    }
    if (!detailQuery.data) return;
    downloadJsonFile(detailQuery.data, `host-${detailQuery.data.host.hostname || detailQuery.data.host.id}.json`);
  };

  const openMerge = async () => {
    if (!effectiveHostId) return;
    setMergeSourceId('');
    setLocalError('');
    try {
      const all = await fetchAllPages((p, ps) => listHosts(p, ps, '', '', ''), { pageSize: 100 });
      setMergeCandidates(all.filter(h => h.id !== effectiveHostId));
      setMergeOpen(true);
    } catch (e) {
      const msg = errText(e);
      setLocalError(msg);
      onError(msg);
      toast.error(msg);
    }
  };

  const submitMerge = async () => {
    if (!effectiveHostId || !mergeSourceId) return;
    setBusy('merge-host');
    setLocalError('');
    try {
      await mergeHost(effectiveHostId, mergeSourceId);
      toast.success(t('beacon.mergeHostDone'));
      setMergeOpen(false);
      setMergeSourceId('');
      onRefresh();
    } catch (e) {
      const msg = errText(e);
      setLocalError(msg);
      onError(msg);
      toast.error(msg);
    } finally {
      setBusy('');
    }
  };

  const toggleEvidencePin = async (ev: Evidence) => {
    try {
      await pinEvidence(ev.id, !ev.pinned);
      if (effectiveHostId) void detailQuery.refetch();
      if (selectedRunId) void runDetailQuery.refetch();
      void quotaQuery.refetch();
    } catch (e) {
      const msg = errText(e);
      setLocalError(msg);
      onError(msg);
      toast.error(msg);
    }
  };

  return (
    <>
      <Sheet
        open={Boolean(selectedHostId || selectedRunId)}
        onOpenChange={open => { if (!open) onClose(); }}
        width="xl"
        expandable
        title={selectedHost ? (
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{selectedHost.hostname || selectedHost.id}</span>
            <HostOnlineBadge lastSeenAt={selectedHost.last_seen_at} floorMs={hostsUpdatedAt} />
            <Badge size="sm" tone="neutral">{t('beacon.checkins', { count: selectedHost.checkin_count })}</Badge>
            {activeRun && (
              <Badge size="sm" tone="brand" className="font-mono">
                {t('beacon.runs.session')} {activeRun.session_id.slice(0, 8)}
              </Badge>
            )}
          </span>
        ) : activeRun ? (
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{activeRun.hostname || t('beacon.runs.detailTitle')}</span>
            <Badge size="sm" tone="brand" className="font-mono">
              {t('beacon.runs.session')} {activeRun.session_id}
            </Badge>
          </span>
        ) : t('beacon.hostsDetail')}
        description={selectedHost ? (
          <span className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs">
            <span className="inline-flex items-center gap-1">
              <span>{t('beacon.fingerprint')}:</span>
              <code className="inline-block rounded bg-surface-muted px-1.5 py-0.5 font-mono leading-tight text-ink">{selectedHost.fingerprint}</code>
              <CopyButton text={selectedHost.fingerprint} className="h-5 w-5" />
            </span>
            <span>· {t('beacon.hostsFirstSeen')}: {formatDateTime(selectedHost.first_seen_at)}</span>
            <span>· {t('beacon.colLastSeen')}: {formatDateTime(selectedHost.last_seen_at)}</span>
          </span>
        ) : activeRun ? (
          <span className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-xs">
            <span className="inline-flex items-center gap-1">
              <span>{t('beacon.hostsPayloadId')}:</span>
              <code className="inline-block rounded bg-surface-muted px-1.5 py-0.5 font-mono leading-tight text-ink">{activeRun.payload_id}</code>
              <CopyButton text={activeRun.payload_id} className="h-5 w-5" />
            </span>
            <span>· {activeRun.source_ip || '—'}</span>
            <span>· {formatDateTime(activeRun.received_at, true)}</span>
          </span>
        ) : undefined}
      >
        <div className="space-y-4">
          {(hostRuns.length > 0 || Boolean(selectedRunId)) && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface-muted/30 px-3 py-2 text-xs">
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                <span className="shrink-0 font-medium text-ink-secondary">{t('beacon.runs.scopeLabel')}</span>
                {hostRuns.length > 0 && (
                  <Select
                    size="sm"
                    ariaLabel={t('beacon.runs.scopeLabel')}
                    className="min-w-[260px] max-w-full flex-1 sm:max-w-[440px]"
                    value={selectedRunId}
                    onValueChange={onSelectRun}
                    options={runScopeOptions}
                    allowEmpty
                  />
                )}
                {selectedRunId && activeRun && (
                  <span className="inline-flex flex-wrap items-center gap-1.5 text-[11px] text-brand-ink">
                    <span>{t('beacon.runs.scopeBanner', { session: activeRun.session_id.slice(0, 12) })}</span>
                    {activeRun.target_label && <Badge size="sm" tone="brand">{activeRun.target_label}</Badge>}
                    {activeRun.source_ip && <span className="font-mono text-ink-muted">{activeRun.source_ip}</span>}
                  </span>
                )}
              </div>
              {selectedRunId && effectiveHostId && (
                <Button size="xs" variant="ghost" onClick={() => onSelectRun('')}>
                  {t('beacon.runs.scopeReset')}
                </Button>
              )}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
            <Segmented<DetailTab>
              size="sm"
              value={detailTab}
              onChange={setDetailTab}
              options={[
                { value: 'observations', label: t('beacon.drawer.tabObservations'), count: scopedObservations.length },
                { value: 'evidence', label: t('beacon.drawer.tabShots'), count: scopedEvidence.length },
                ...(effectiveHostId ? [{ value: 'payloads' as const, label: t('beacon.drawer.tabPayloads'), count: detailQuery.data?.links?.length ?? 0 }] : []),
                { value: 'raw', label: t('beacon.drawer.tabRaw') },
              ]}
            />
            <div className="flex items-center gap-1.5">
              {effectiveHostId && (
                <Button size="xs" variant="secondary" onClick={() => void openMerge()}>
                  {t('beacon.mergeHost')}
                </Button>
              )}
              <Button size="xs" variant="secondary" disabled={selectedRunId ? !runDetailQuery.data : !detailQuery.data} onClick={exportDetailJson}>
                <FileJson className="h-3.5 w-3.5" />{selectedRunId ? t('beacon.runs.exportJson') : t('beacon.exportJson')}
              </Button>
              <Button
                size="xs"
                variant="secondary"
                loading={detailQuery.isFetching || runDetailQuery.isFetching}
                onClick={() => {
                  if (effectiveHostId) void detailQuery.refetch();
                  if (selectedRunId) void runDetailQuery.refetch();
                }}
              >
                {!(detailQuery.isFetching || runDetailQuery.isFetching) && <RefreshCw className="h-3.5 w-3.5" />}
                {t('beacon.live.refresh')}
              </Button>
            </div>
          </div>

          {((selectedRunId && runDetailQuery.isLoading) || (!selectedRunId && detailQuery.isLoading)) && (
            <p className="text-xs text-ink-muted">{t('common.loading')}</p>
          )}
          {(selectedRunId ? runDetailQuery.error : detailQuery.error) && (
            <Alert
              tone="danger"
              title={t('beacon.detailLoadFailed')}
              action={(
                <Button
                  size="xs"
                  variant="secondary"
                  onClick={() => {
                    if (selectedRunId) void runDetailQuery.refetch();
                    else void detailQuery.refetch();
                  }}
                >
                  {t('common.retry')}
                </Button>
              )}
            >
              {errText(selectedRunId ? runDetailQuery.error : detailQuery.error)}
            </Alert>
          )}

          {displayHost && detailTab === 'observations' && (
            <Suspense fallback={<Skeleton className="h-48 w-full rounded-xl" />}>
              <HostObservationsPanel
                host={displayHost}
                observations={scopedObservations}
              />
            </Suspense>
          )}

          {detailTab === 'evidence' && (
            <div className="space-y-3">
              {quotaQuery.data && (() => {
                const capBytes = quotaQuery.data.max_bytes || 2 * 1024 * 1024 * 1024;
                const pct = Math.min(100, Math.round((quotaQuery.data.bytes / capBytes) * 100));
                return (
                  <div className="space-y-1.5 rounded-xl border border-border bg-surface-muted/25 px-3.5 py-2.5 text-xs">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-medium text-ink">
                        {t('beacon.evidence.quota', {
                          files: quotaQuery.data.files,
                          pinned: quotaQuery.data.pinned_files,
                          bytes: formatBytes(quotaQuery.data.bytes),
                        })}
                      </span>
                      <span className="font-mono text-[11px] text-ink-muted tnum">{pct}% / {formatBytes(capBytes)}</span>
                    </div>
                    <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted">
                      <div
                        className={cn(
                          'h-full rounded-full transition-all',
                          pct >= 85 ? 'bg-danger' : pct >= 60 ? 'bg-warning' : 'bg-brand',
                        )}
                        style={{ width: `${Math.max(quotaQuery.data.bytes > 0 ? 2 : 0, pct)}%` }}
                      />
                    </div>
                    {quotaQuery.data.max_pinned_global_files && (
                      <p className="font-mono text-[11px] text-ink-muted tnum">
                        {t('beacon.evidence.pinnedDetail', {
                          bytes: formatBytes(quotaQuery.data.pinned_bytes ?? 0),
                          maxFiles: quotaQuery.data.max_pinned_global_files,
                          maxBytes: formatBytes(quotaQuery.data.max_pinned_global_bytes ?? 0),
                          campaignFiles: quotaQuery.data.max_pinned_per_campaign_files ?? 50,
                          campaignBytes: formatBytes(quotaQuery.data.max_pinned_per_campaign_bytes ?? 0),
                        })}
                      </p>
                    )}
                  </div>
                );
              })()}
              <Suspense fallback={<Skeleton className="h-48 w-full rounded-xl" />}>
                <EvidenceGalleryPanel
                  evidence={scopedEvidence}
                  onTogglePin={ev => void toggleEvidencePin(ev)}
                />
              </Suspense>
            </div>
          )}

          {detailTab === 'payloads' && (
            <div className="space-y-5">
              <div className="space-y-2.5">
                <h4 className="text-xs font-semibold text-ink">
                  {t('beacon.payloads.title', { count: detailQuery.data?.links?.length ?? 0 })}
                </h4>
                {detailQuery.data?.links?.length ? (
                  <div className="space-y-2">
                    {detailQuery.data.links.map(link => {
                      const isRevoked = revoked.has(link.payload_id) || link.payload_status === 'revoked' || link.payload_status === 'expired';
                      return (
                        <div key={link.payload_id} className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2.5 text-xs shadow-xs">
                          <div className="min-w-0 space-y-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-mono font-medium text-ink">{link.payload_id}</span>
                              <CopyButton text={link.payload_id} className="h-5 w-5" />
                              <span className="text-ink-muted">{link.target_label || link.target_id || t('beacon.payloads.manual')}</span>
                              {link.campaign_id && (
                                <Button size="xs" variant="ghost" onClick={() => void navigate(`/campaigns/${link.campaign_id}`)}>
                                  <ExternalLink className="h-3 w-3" />{t('beacon.drawer.goCampaign')}
                                </Button>
                              )}
                              {link.payload_status && (
                                <Badge size="sm" tone={link.payload_status === 'active' ? 'success' : 'danger'} dot>{link.payload_status}</Badge>
                              )}
                              <Badge size="sm" tone="neutral">{t('beacon.checkins', { count: link.checkin_count })}</Badge>
                            </div>
                            <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-[11px] text-ink-muted tnum">
                              <span>{t('beacon.hostsFirstSeen')}: {formatDateTime(link.first_seen_at)}</span>
                              <span>{t('beacon.colLastSeen')}: {formatDateTime(link.last_seen_at)}</span>
                            </div>
                          </div>
                          <Button size="xs" variant="dangerOutline" disabled={isRevoked} loading={busy === `rev:${link.payload_id}`} onClick={() => void revoke(link.payload_id)}>
                            {isRevoked ? t('beacon.revoke.revoked') : t('beacon.revoke.action')}
                          </Button>
                        </div>
                      );
                    })}
                  </div>
                ) : <EmptyState title={t('beacon.payloads.empty')} />}
              </div>

              <div className="space-y-2.5">
                <h4 className="text-xs font-semibold text-ink">
                  {t('beacon.runs.title', { count: detailQuery.data?.runs?.length ?? 0 })}
                </h4>
                {detailQuery.data?.runs?.length ? (
                  <div className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-surface text-xs">
                    {detailQuery.data.runs.map(r => {
                      const listenerLabel = r.listener_id ? (listenerNameById.get(r.listener_id) ?? r.listener_id) : '';
                      const showStarted = Boolean(r.started_at && r.started_at !== r.received_at);
                      const isSelectedRun = r.id === selectedRunId;
                      return (
                        <div
                          key={r.id}
                          className={cn(
                            'flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-ink-secondary',
                            isSelectedRun && 'bg-brand-soft/30',
                          )}
                        >
                          <div className="min-w-0 space-y-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="font-mono font-medium text-ink">{t('beacon.runs.session')} {r.session_id}</span>
                              {r.target_label && <Badge size="sm" tone="brand">{r.target_label}</Badge>}
                              {r.client_version && (
                                <Badge size="sm" tone="neutral">{t('beacon.runs.clientVersion', { version: r.client_version })}</Badge>
                              )}
                              {listenerLabel && (
                                <Badge size="sm" tone="info">{listenerLabel}</Badge>
                              )}
                              {typeof r.observation_count === 'number' && (
                                <Badge size="sm" tone="neutral">{t('beacon.runs.obsCount', { count: r.observation_count })}</Badge>
                              )}
                              {(r.evidence_count ?? 0) > 0 && (
                                <Badge size="sm" tone="brand">{t('beacon.runs.evCount', { count: r.evidence_count ?? 0 })}</Badge>
                              )}
                            </div>
                            {r.payload_id && (
                              <div className="flex items-center gap-1 font-mono text-[11px] text-ink-muted">
                                <span title={r.payload_id}>{t('beacon.hostsPayloadId')}: {r.payload_id.slice(0, 16)}…</span>
                                <CopyButton text={r.payload_id} className="h-4 w-4" />
                              </div>
                            )}
                          </div>
                          <div className="flex items-center gap-2.5">
                            <div className="text-right font-mono text-[11px] text-ink-muted tnum">
                              <div>{r.source_ip || '—'} · {formatDateTime(r.received_at, true)}</div>
                              {showStarted && (
                                <div className="mt-0.5 text-[10px]">
                                  {t('beacon.runs.startedAt', { time: formatDateTime(r.started_at, true) })}
                                </div>
                              )}
                            </div>
                            <Button
                              size="xs"
                              variant={isSelectedRun ? 'primary' : 'secondary'}
                              onClick={() => {
                                onSelectRun(r.id);
                                setDetailTab('observations');
                              }}
                            >
                              <Eye className="h-3 w-3" />
                              {t('beacon.runs.inspect')}
                            </Button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                ) : <p className="text-xs text-ink-muted">{t('beacon.runs.empty')}</p>}
              </div>
            </div>
          )}

          {detailTab === 'raw' && (selectedRunId ? runDetailQuery.data : detailQuery.data) && (() => {
            const rawJson = JSON.stringify(selectedRunId ? runDetailQuery.data : detailQuery.data, null, 2);
            return (
              <div className="space-y-2">
                <div className="flex justify-end">
                  <CopyButton text={rawJson} label={t('beacon.drawer.copyRaw')} />
                </div>
                <pre className="max-h-[65vh] overflow-auto rounded-xl border border-border bg-surface-muted/40 p-3.5 font-mono text-[11px] text-ink-secondary">
                  {rawJson}
                </pre>
              </div>
            );
          })()}
        </div>
      </Sheet>

      <Modal
        open={mergeOpen}
        onOpenChange={setMergeOpen}
        size="md"
        title={t('beacon.mergeHostTitle')}
        description={t('beacon.mergeHostDesc')}
        footer={(
          <ModalFooter
            onCancel={() => setMergeOpen(false)}
            onConfirm={() => void submitMerge()}
            confirmLabel={t('beacon.mergeHost')}
            confirmDisabled={!mergeSourceId}
            confirmLoading={busy === 'merge-host'}
          />
        )}
      >
        <div className="space-y-3">
          {localError && <Alert tone="danger" title={localError} />}
          <Field label={t('beacon.mergeHostSource')}>
            <Combobox
              value={mergeSourceId}
              onValueChange={setMergeSourceId}
              options={mergeCandidates.map(h => ({
                value: h.id,
                label: h.hostname || h.id,
                description: `${[h.domain, h.username].filter(Boolean).join('\\') || h.public_ip || ''} · ${h.fingerprint.slice(0, 20)}`,
                badge: `${h.checkin_count}`,
                keywords: [h.hostname, h.username, h.domain, h.public_ip, h.internal_ips, h.fingerprint].filter(Boolean),
              }))}
              placeholder={t('beacon.mergeHostSource')}
              searchPlaceholder={t('beacon.hostsSearch')}
            />
          </Field>
        </div>
      </Modal>
    </>
  );
}
