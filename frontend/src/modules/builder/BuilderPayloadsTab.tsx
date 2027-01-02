import { lazy, Suspense, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { ColumnDef } from '@/design-system';
import { Ban, Download, Eye, EyeOff, KeyRound, Lock, RefreshCw, ShieldCheck } from 'lucide-react';
import { toast } from 'sonner';
import {
  Alert, Badge, Button, CopyButton, DataSurface, DataTable, EmptyState, IconButton, Pagination,
  SearchInput, Segmented, Sheet, Spinner, useConfirm,
} from '@/design-system';
import { downloadEndpointFile, getErrorMessage } from '@/api/client';
import { listIssuedPayloads, type IssuedPayload } from '@/api/builder';
import { getPayloadEvidence, pinEvidence, revokeBeaconPayload, type Evidence } from '@/api/beacon';
import { queryKeys } from '@/api/queryKeys';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';
import { useDebouncedValue } from '@/lib/useDebouncedValue';

const EvidenceGalleryPanel = lazy(() =>
  import('@/modules/beacon/EvidenceGalleryPanel').then(m => ({ default: m.EvidenceGalleryPanel })),
);

type TelemetryTab = 'observations' | 'evidence' | 'runs' | 'raw';

function parseObsFields(raw: string): Array<[string, string]> {
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return [];
    return Object.entries(parsed as Record<string, unknown>)
      .filter(([, v]) => v !== null && v !== undefined && v !== '')
      .map(([k, v]) => [k, typeof v === 'string' || typeof v === 'number' || typeof v === 'boolean' ? String(v) : JSON.stringify(v)]);
  } catch {
    return [];
  }
}

interface BuilderPayloadsTabProps {
  onError: (msg: string) => void;
}

export function BuilderPayloadsTab({ onError }: BuilderPayloadsTabProps) {
  const { t } = useT();
  const qc = useQueryClient();
  const { confirm } = useConfirm();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [campaignFilter, setCampaignFilter] = useState('');
  const debouncedCampaign = useDebouncedValue(campaignFilter, 250);
  const [revokingId, setRevokingId] = useState('');
  const [downloadingId, setDownloadingId] = useState('');
  const [revealedPasswords, setRevealedPasswords] = useState<ReadonlySet<string>>(() => new Set());
  const [selectedPayload, setSelectedPayload] = useState<IssuedPayload | null>(null);
  const [telemetryTab, setTelemetryTab] = useState<TelemetryTab>('observations');

  const toggleRevealPassword = (payloadId: string) => {
    setRevealedPasswords(prev => {
      const next = new Set(prev);
      if (next.has(payloadId)) next.delete(payloadId);
      else next.add(payloadId);
      return next;
    });
  };

  const payloadsQuery = useQuery({
    queryKey: queryKeys.builder.payloads(page, pageSize, debouncedCampaign),
    queryFn: () => listIssuedPayloads(page, pageSize, debouncedCampaign.trim()),
    placeholderData: prev => prev,
  });

  const telemetryQuery = useQuery({
    queryKey: queryKeys.beacon.payloadEvidence(selectedPayload?.payload_id ?? ''),
    queryFn: () => getPayloadEvidence(selectedPayload!.payload_id),
    enabled: Boolean(selectedPayload),
  });

  const handleTogglePin = async (ev: Evidence) => {
    try {
      await pinEvidence(ev.id, !ev.pinned);
      void telemetryQuery.refetch();
      void qc.invalidateQueries({ queryKey: queryKeys.beacon.all });
    } catch (e) {
      onError(getErrorMessage(e, t('builder.opFailed')));
    }
  };

  const handleDownload = async (p: IssuedPayload) => {
    setDownloadingId(p.payload_id);
    onError('');
    try {
      await downloadEndpointFile('builderPayloadArtifact', {
        params: { payloadId: p.payload_id },
        fallbackFilename: p.artifact_filename || `${p.payload_id}.bin`,
      });
    } catch (e) {
      onError(getErrorMessage(e, t('builder.opFailed')));
    } finally {
      setDownloadingId('');
    }
  };

  const handleRevoke = async (p: IssuedPayload) => {
    const ok = await confirm({
      title: t('beacon.revoke.confirmTitle'),
      description: t('beacon.revoke.confirmDesc', { payloadId: p.payload_id }),
      confirmLabel: t('beacon.revoke.confirmBtn'),
      danger: true,
    });
    if (!ok) return;
    setRevokingId(p.payload_id);
    onError('');
    try {
      await revokeBeaconPayload(p.payload_id);
      toast.success(t('beacon.revoke.done'));
      void qc.invalidateQueries({ queryKey: queryKeys.builder.payloadsAll });
      void qc.invalidateQueries({ queryKey: queryKeys.beacon.all });
    } catch (e) {
      onError(getErrorMessage(e, t('builder.opFailed')));
    } finally {
      setRevokingId('');
    }
  };

  const columns = useMemo<ColumnDef<IssuedPayload, unknown>[]>(() => [
    {
      accessorKey: 'payload_id',
      header: t('builder.payloads.colPayload'),
      cell: ({ row: { original: p } }) => (
        <div className="flex items-center gap-1.5 font-mono text-xs text-ink">
          <span title={p.payload_id}>{p.payload_id.slice(0, 16)}…</span>
          <CopyButton text={p.payload_id} stopPropagation className="h-5 w-5" />
        </div>
      ),
    },
    {
      accessorKey: 'artifact_filename',
      header: t('builder.payloads.colArtifact'),
      cell: ({ row: { original: p } }) => (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-medium text-ink">{p.artifact_filename || '—'}</span>
          {p.output_kind && <Badge size="sm" tone="neutral">{p.output_kind}</Badge>}
        </div>
      ),
    },
    {
      accessorKey: 'artifact_password',
      header: t('builder.payloads.colPassword'),
      cell: ({ row: { original: p } }) => {
        if (!p.artifact_password) {
          return <span className="text-xs text-ink-muted">—</span>;
        }
        const revealed = revealedPasswords.has(p.payload_id);
        return (
          <div className="flex items-center gap-1 font-mono text-xs text-ink" onClick={e => e.stopPropagation()}>
            <Lock className="h-3 w-3 shrink-0 text-warning-ink" aria-hidden />
            <span className={revealed ? 'select-all text-ink' : 'tracking-wider text-ink-muted'}>
              {revealed ? p.artifact_password : '••••••••'}
            </span>
            <IconButton
              label={revealed ? t('builder.payloads.hidePassword') : t('builder.payloads.showPassword')}
              variant="ghost"
              size="iconSm"
              className="h-5 w-5"
              onClick={() => toggleRevealPassword(p.payload_id)}
            >
              {revealed ? <EyeOff className="h-3 w-3" /> : <Eye className="h-3 w-3" />}
            </IconButton>
            <CopyButton text={p.artifact_password} stopPropagation className="h-5 w-5" />
          </div>
        );
      },
    },
    {
      accessorKey: 'target_label',
      header: t('builder.payloads.colTarget'),
      cell: ({ row: { original: p } }) => (
        <span className="text-xs text-ink-secondary">
          {p.target_label || t('builder.payloads.unbound')}
        </span>
      ),
    },
    {
      accessorKey: 'key_id',
      header: t('builder.payloads.colKey'),
      cell: ({ row: { original: p } }) => (
        <span className="inline-flex items-center gap-1 font-mono text-xs text-ink-muted">
          <KeyRound className="h-3 w-3" aria-hidden />
          {p.key_id ? p.key_id.slice(0, 12) : '—'}
        </span>
      ),
    },
    {
      accessorKey: 'status',
      header: t('builder.payloads.colStatus'),
      cell: ({ row: { original: p } }) => (
        <Badge size="sm" tone={p.status === 'active' ? 'success' : 'danger'} dot>
          {p.status}
        </Badge>
      ),
    },
    {
      accessorKey: 'created_at',
      header: t('builder.payloads.colTime'),
      cell: ({ row: { original: p } }) => (
        <span className="font-mono text-xs whitespace-nowrap text-ink-muted tnum">
          {formatDateTime(p.created_at)}
        </span>
      ),
    },
    {
      id: 'actions',
      header: t('common.actions'),
      enableSorting: false,
      cell: ({ row: { original: p } }) => (
        <div className="flex items-center justify-end gap-1.5">
          <Button
            size="xs"
            variant="secondary"
            onClick={() => { setSelectedPayload(p); setTelemetryTab('observations'); }}
          >
            <Eye className="h-3 w-3" />
            {t('builder.payloads.telemetry')}
          </Button>
          {(p.source === 'manual' || !p.source) && (
            <Button
              size="xs"
              variant="secondary"
              loading={downloadingId === p.payload_id}
              onClick={() => void handleDownload(p)}
            >
              {downloadingId !== p.payload_id && <Download className="h-3 w-3" />}
              {t('builder.payloads.download')}
            </Button>
          )}
          {p.status === 'active' && (
            <Button
              size="xs"
              variant="dangerOutline"
              loading={revokingId === p.payload_id}
              onClick={() => void handleRevoke(p)}
            >
              <Ban className="h-3 w-3" />
              {t('builder.payloads.revoke')}
            </Button>
          )}
        </div>
      ),
    },
  // eslint-disable-next-line react-hooks/exhaustive-deps
  ], [downloadingId, revokingId, revealedPasswords, t]);

  return (
    <>
      <DataSurface
        toolbar={(
          <div className="flex flex-wrap items-center gap-2">
            <SearchInput
              className="w-64"
              placeholder={t('builder.payloads.campaignPh')}
              value={campaignFilter}
              onChange={val => { setCampaignFilter(val); setPage(1); }}
            />
            {campaignFilter && (
              <Button size="xs" variant="ghost" onClick={() => { setCampaignFilter(''); setPage(1); }}>
                {t('common.resetFilters')}
              </Button>
            )}
          </div>
        )}
        footer={(
          <Pagination
            page={page}
            pageSize={pageSize}
            total={payloadsQuery.data?.total ?? 0}
            onPageChange={setPage}
            onPageSizeChange={ps => { setPageSize(ps); setPage(1); }}
          />
        )}
      >
        <DataTable
          data={payloadsQuery.data?.data ?? []}
          columns={columns}
          rowKey={p => p.payload_id}
          loading={payloadsQuery.isLoading}
          fetching={payloadsQuery.isFetching}
          error={payloadsQuery.error}
          onRetry={() => void payloadsQuery.refetch()}
          emptyState={(
            <EmptyState
              icon={<ShieldCheck className="h-5 w-5" />}
              title={t('builder.payloads.empty')}
            />
          )}
        />
      </DataSurface>

      <Sheet
        open={Boolean(selectedPayload)}
        onOpenChange={open => { if (!open) setSelectedPayload(null); }}
        width="xl"
        expandable
        title={selectedPayload ? (
          <span className="inline-flex flex-wrap items-center gap-2">
            <span>{t('builder.payloads.telemetryTitle')}</span>
            <Badge size="sm" tone={selectedPayload.status === 'active' ? 'success' : 'danger'} dot>
              {selectedPayload.status}
            </Badge>
          </span>
        ) : t('builder.payloads.telemetryTitle')}
        description={selectedPayload ? (
          <span className="flex flex-wrap items-center gap-1.5 text-xs">
            <code className="rounded bg-surface-muted px-1 py-0.5 font-mono text-ink">{selectedPayload.payload_id}</code>
            <CopyButton text={selectedPayload.payload_id} className="h-4 w-4" />
            {selectedPayload.artifact_filename && <span>· {selectedPayload.artifact_filename}</span>}
            {selectedPayload.target_label && <span>· {selectedPayload.target_label}</span>}
            {selectedPayload.artifact_password && (() => {
              const revealed = revealedPasswords.has(selectedPayload.payload_id);
              return (
                <span className="inline-flex items-center gap-1 rounded border border-border bg-surface-muted/60 px-1.5 py-0.5 font-mono text-[11px] text-ink">
                  <Lock className="h-3 w-3 text-warning-ink" aria-hidden />
                  <span>{t('builder.payloads.colPassword')}:</span>
                  <span className={revealed ? 'select-all' : 'tracking-wider text-ink-muted'}>
                    {revealed ? selectedPayload.artifact_password : '••••••••'}
                  </span>
                  <IconButton
                    label={revealed ? t('builder.payloads.hidePassword') : t('builder.payloads.showPassword')}
                    variant="ghost"
                    size="iconSm"
                    className="h-4 w-4"
                    onClick={() => toggleRevealPassword(selectedPayload.payload_id)}
                  >
                    {revealed ? <EyeOff className="h-3 w-3" /> : <Eye className="h-3 w-3" />}
                  </IconButton>
                  <CopyButton text={selectedPayload.artifact_password} className="h-4 w-4" />
                </span>
              );
            })()}
          </span>
        ) : undefined}
      >
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-3">
            <Segmented<TelemetryTab>
              size="sm"
              value={telemetryTab}
              onChange={setTelemetryTab}
              options={[
                { value: 'observations', label: t('beacon.drawer.tabObservations'), count: telemetryQuery.data?.observations?.length ?? 0 },
                { value: 'evidence', label: t('beacon.drawer.tabShots'), count: telemetryQuery.data?.evidence?.length ?? 0 },
                { value: 'runs', label: t('builder.payloads.tabRuns'), count: telemetryQuery.data?.runs?.length ?? 0 },
                { value: 'raw', label: t('beacon.drawer.tabRaw') },
              ]}
            />
            <Button size="xs" variant="secondary" loading={telemetryQuery.isFetching} onClick={() => void telemetryQuery.refetch()}>
              {!telemetryQuery.isFetching && <RefreshCw className="h-3.5 w-3.5" />}
              {t('beacon.live.refresh')}
            </Button>
          </div>

          {telemetryQuery.isLoading && <p className="text-xs text-ink-muted">{t('common.loading')}</p>}
          {telemetryQuery.error && (
            <Alert
              tone="danger"
              title={t('builder.payloads.telemetryLoadFailed')}
              action={(
                <Button size="xs" variant="secondary" onClick={() => void telemetryQuery.refetch()}>
                  {t('common.retry')}
                </Button>
              )}
            >
              {getErrorMessage(telemetryQuery.error, t('builder.payloads.telemetryLoadFailed'))}
            </Alert>
          )}

          {telemetryQuery.data && telemetryTab === 'observations' && (
            telemetryQuery.data.observations?.length ? (
              <div className="grid gap-3 md:grid-cols-2">
                {telemetryQuery.data.observations.map(obs => {
                  const fields = parseObsFields(obs.data_json);
                  return (
                    <div key={obs.id} className="space-y-2 rounded-xl border border-border bg-surface p-3.5 text-xs shadow-xs">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge size="sm" tone="info">{obs.module_type || 'custom'}</Badge>
                          {obs.instance && <code className="font-mono text-[11px] text-ink-muted">{obs.instance}</code>}
                          {obs.schema_version > 0 && <Badge size="sm" tone="neutral">v{obs.schema_version}</Badge>}
                        </div>
                        <span className="font-mono text-[11px] text-ink-muted tnum">{formatDateTime(obs.captured_at, true)}</span>
                      </div>
                      {fields.length > 0 ? (
                        <dl className="space-y-1">
                          {fields.map(([k, v]) => (
                            <div key={k} className="flex items-start justify-between gap-2 border-t border-border/50 pt-1">
                              <dt className="font-mono text-[11px] text-ink-muted">{k}</dt>
                              <dd className="flex items-center gap-1 text-right font-mono text-[11px] text-ink">
                                <span className="max-w-[240px] break-all">{v}</span>
                                <CopyButton text={v} className="h-4 w-4 shrink-0" />
                              </dd>
                            </div>
                          ))}
                        </dl>
                      ) : (
                        <pre className="overflow-auto rounded-lg bg-surface-muted/40 p-2 font-mono text-[11px] text-ink-secondary">{obs.data_json}</pre>
                      )}
                    </div>
                  );
                })}
              </div>
            ) : (
              <EmptyState icon={<Eye className="h-5 w-5" />} title={t('builder.payloads.telemetryEmpty')} />
            )
          )}

          {telemetryQuery.data && telemetryTab === 'evidence' && (
            <Suspense fallback={<div className="flex justify-center py-8"><Spinner size={18} /></div>}>
              <EvidenceGalleryPanel
                evidence={telemetryQuery.data.evidence ?? []}
                onTogglePin={ev => void handleTogglePin(ev)}
              />
            </Suspense>
          )}

          {telemetryQuery.data && telemetryTab === 'runs' && (
            telemetryQuery.data.runs?.length ? (
              <div className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-surface text-xs">
                {telemetryQuery.data.runs.map(r => (
                  <div key={r.id} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-ink-secondary">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono font-medium text-ink">{t('beacon.runs.session')} {r.session_id}</span>
                      {r.client_version && (
                        <Badge size="sm" tone="neutral">{t('beacon.runs.clientVersion', { version: r.client_version })}</Badge>
                      )}
                    </div>
                    <div className="text-right font-mono text-[11px] text-ink-muted tnum">
                      <div>{r.source_ip || '—'} · {formatDateTime(r.received_at, true)}</div>
                      {r.started_at && r.started_at !== r.received_at && (
                        <div className="mt-0.5 text-[10px]">{t('beacon.runs.startedAt', { time: formatDateTime(r.started_at, true) })}</div>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            ) : (
              <EmptyState icon={<Eye className="h-5 w-5" />} title={t('beacon.runs.empty')} />
            )
          )}

          {telemetryQuery.data && telemetryTab === 'raw' && (
            <div className="space-y-2">
              <div className="flex justify-end">
                <CopyButton text={JSON.stringify(telemetryQuery.data, null, 2)} label={t('beacon.drawer.copyRaw')} />
              </div>
              <pre className="max-h-[65vh] overflow-auto rounded-xl border border-border bg-surface-muted/40 p-3.5 font-mono text-[11px] text-ink-secondary">
                {JSON.stringify(telemetryQuery.data, null, 2)}
              </pre>
            </div>
          )}
        </div>
      </Sheet>
    </>
  );
}
