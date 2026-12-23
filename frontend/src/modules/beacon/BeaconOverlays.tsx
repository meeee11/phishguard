import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery } from '@tanstack/react-query';
import { ChevronLeft, ChevronRight, Copy, Download, ExternalLink, Filter, ImageOff, RefreshCw, ShieldBan, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import {
  createListener, downloadVictimsByTagZip, listVictimScreenshots, listVictimsByTag,
  revokeBeaconPayload, screenshotUrl, updateListener, type VictimShot,
} from '@/api/beacon';
import { apiDownloadBlob, getErrorMessage, triggerBlobDownload } from '@/api/client';
import type { ListenerResponse, VictimResponse, VictimTagGroup } from '@/api/generated';
import { checkPortAvailable, listNetworkInterfaces } from '@/api/infra';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Button, EmptyState, Field, Input, LoadErrorAlert, Modal, ModalClose, Pagination, Sheet, useConfirm } from '@/design-system';
import { useT } from '@/i18n';
import { copyWithToast } from '@/lib/clipboard';
import { formatDateTime, formatRelativeTime } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useFieldErrors } from '@/lib/useFieldErrors';
import {
  detectVM, formatVictimRawJson, formatVmReasons, gradeLastSeen,
  parseInternalIps, parseIp, runDownload, victimActivity,
} from './beaconUtils';
import { ActivityBadge, MetricCell, NicList, SkeletonList, VictimTable, VmBadge } from './BeaconShared';

export function ListenerFormModal({
  open, editing, onClose, onSaved,
}: { open: boolean; editing: ListenerResponse | null; onClose: () => void; onSaved: () => void }) {
  const { t } = useT();
  const fieldErrs = useFieldErrors<'name' | 'bind_addr' | 'port'>();
  const [name, setName] = useState('');
  const [bindAddr, setBindAddr] = useState('0.0.0.0');
  const [portInput, setPortInput] = useState('9090');
  const [portCheckMsg, setPortCheckMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const parsedPort = Number.parseInt(portInput, 10);
  const port = Number.isInteger(parsedPort) ? parsedPort : 0;

  useEffect(() => {
    if (!open) return;
    setName(editing?.name ?? '');
    setBindAddr(editing?.bind_addr || '0.0.0.0');
    setPortInput(String(editing?.port || 9090));
    setPortCheckMsg(null);
    fieldErrs.clearAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, editing?.id]);

  const netIfacesQuery = useQuery({ queryKey: queryKeys.networkInterfaces, queryFn: listNetworkInterfaces, enabled: open });
  const checkPortMutation = useMutation({
    mutationFn: () => checkPortAvailable(bindAddr.trim() || '0.0.0.0', Number(port)),
    onSuccess: res => setPortCheckMsg({ ok: res.available, text: res.message || t(res.available ? 'beacon.portAvailable' : 'beacon.portInUse') }),
    onError: err => setPortCheckMsg({ ok: false, text: getErrorMessage(err) }),
  });
  const saveMutation = useMutation({
    mutationFn: () => {
      const body = { name: name.trim(), bind_addr: bindAddr.trim() || '0.0.0.0', port: Number(port) };
      return editing ? updateListener(editing.id, body) : createListener(body);
    },
    onSuccess: () => { toast.success(t(editing ? 'beacon.listenerUpdateSuccess' : 'beacon.listenerCreateSuccess')); onSaved(); },
    onError: err => {
      const mapped = fieldErrs.setFromError(err);
      toast.error(Object.values(mapped)[0] ?? getErrorMessage(err, t(editing ? 'beacon.listenerUpdateFailed' : 'beacon.listenerCreateFailed')));
    },
  });

  const portValid = Number.isInteger(port) && port >= 1 && port <= 65535;
  const canSave = Boolean(name.trim()) && portValid;
  const isDirty = editing
    ? name !== editing.name || bindAddr !== (editing.bind_addr || '0.0.0.0') || portInput !== String(editing.port || 9090)
    : Boolean(name.trim() || bindAddr !== '0.0.0.0' || portInput !== '9090');
  const onEnterSubmit = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter' && canSave && !saveMutation.isPending) {
      e.preventDefault();
      saveMutation.mutate();
    }
  };

  return (
    <Modal
      open={open} dirty={isDirty && !saveMutation.isPending} onOpenChange={n => (n ? undefined : onClose())}
      title={t(editing ? 'beacon.listenerEditTitle' : 'beacon.listenerCreateTitle')} size="sm"
      footer={
        <>
          <ModalClose asChild><Button variant="secondary" size="sm">{t('common.cancel')}</Button></ModalClose>
          <Button variant="primary" size="sm" disabled={!canSave} loading={saveMutation.isPending} onClick={() => saveMutation.mutate()}>
            {t(editing ? 'common.save' : 'common.create')}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {editing?.status === 'running' && <Alert tone="warning">{t('beacon.listenerRunningHint')}</Alert>}
        <Field label={t('beacon.fieldName')} required error={fieldErrs.errors.name}>
          <Input value={name} hasError={Boolean(fieldErrs.errors.name)} onChange={e => { setName(e.target.value); fieldErrs.clearField('name'); }} onKeyDown={onEnterSubmit} placeholder={t('beacon.fieldNamePh')} autoFocus />
        </Field>
        <div className="grid items-start gap-3 sm:grid-cols-12">
          <Field label={t('beacon.fieldBindAddr')} className="sm:col-span-7" error={fieldErrs.errors.bind_addr}>
            <Input value={bindAddr} hasError={Boolean(fieldErrs.errors.bind_addr)} onChange={e => { setBindAddr(e.target.value); fieldErrs.clearField('bind_addr'); }} onKeyDown={onEnterSubmit} placeholder="0.0.0.0" className="font-mono" />
          </Field>
          <Field label={t('beacon.fieldPort')} className="sm:col-span-5" error={fieldErrs.errors.port}>
            <Input type="text" inputMode="numeric" value={portInput} hasError={Boolean(fieldErrs.errors.port)} onChange={e => { setPortInput(e.target.value.replace(/\D/g, '').slice(0, 5)); fieldErrs.clearField('port'); }} onKeyDown={onEnterSubmit} placeholder="9090" className="font-mono" />
          </Field>
        </div>
        <div className="flex items-center gap-2">
          <Button variant="secondary" size="sm" loading={checkPortMutation.isPending} disabled={!bindAddr.trim() || !portValid} onClick={() => checkPortMutation.mutate()}>
            {t('beacon.checkPort')}
          </Button>
          {portCheckMsg && <span className={portCheckMsg.ok ? 'text-xs text-success-ink' : 'text-xs text-danger-ink'}>{portCheckMsg.text}</span>}
        </div>
        {(netIfacesQuery.data ?? []).length > 0 && (
          <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
            <span>{t('beacon.quickIface')}</span>
            {Array.from(new Set(['0.0.0.0', ...(netIfacesQuery.data ?? []).flatMap(ni => ni.ips ?? [])])).slice(0, 7).map(ip => (
              <button key={ip} type="button" aria-pressed={bindAddr.trim() === ip} onClick={() => setBindAddr(ip)} className={`rounded border px-1.5 py-0.5 font-mono transition-colors ${bindAddr.trim() === ip ? 'border-brand-border bg-brand-soft text-brand-ink' : 'border-border bg-surface text-ink-secondary hover:border-border-strong hover:bg-surface-hover hover:text-ink'}`}>{ip}</button>
            ))}
          </div>
        )}
      </div>
    </Modal>
  );
}

export function ScreenshotLightbox({
  open, onClose, payloadId, shots, index, onIndexChange,
}: { open: boolean; onClose: () => void; payloadId: string; shots: VictimShot[]; index: number; onIndexChange: (i: number) => void }) {
  const { t } = useT();
  const [loaded, setLoaded] = useState(false);
  const [failed, setFailed] = useState(false);
  const [downloading, setDownloading] = useState(false);
  const current = shots[index];

  useEffect(() => { setLoaded(false); setFailed(false); }, [payloadId, index, open]);
  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'ArrowLeft' && index > 0) { e.preventDefault(); onIndexChange(index - 1); }
      if (e.key === 'ArrowRight' && index < shots.length - 1) { e.preventDefault(); onIndexChange(index + 1); }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, index, shots.length, onIndexChange]);

  if (!current) return null;

  const download = () =>
    runDownload(async () => {
      const res = await apiDownloadBlob('beaconScreenshotFile', { params: { payloadId, filename: current.filename }, fallbackFilename: current.filename });
      triggerBlobDownload(res.blob, res.filename);
    }, '', setDownloading);

  return (
    <Modal
      open={open} onOpenChange={n => (n ? undefined : onClose())}
      title={t('beacon.lightbox.title', { index: index + 1, total: shots.length })} size="xl"
      footer={
        <>
          <span className="mr-auto text-xs text-ink-muted" title={formatDateTime(current.captured_at)}>{formatDateTime(current.captured_at)}</span>
          <Button variant="secondary" size="sm" disabled={index === 0} onClick={() => onIndexChange(index - 1)} aria-label={t('beacon.lightbox.prev')}>
            <ChevronLeft className="h-3.5 w-3.5" />{t('beacon.lightbox.prev')}
          </Button>
          <Button variant="secondary" size="sm" disabled={index >= shots.length - 1} onClick={() => onIndexChange(index + 1)} aria-label={t('beacon.lightbox.next')}>
            {t('beacon.lightbox.next')}<ChevronRight className="h-3.5 w-3.5" />
          </Button>
          <Button variant="primary" size="sm" loading={downloading} onClick={() => void download()}>
            <Download className="h-3.5 w-3.5" />{t('beacon.lightbox.download')}
          </Button>
        </>
      }
    >
      <div className="relative min-h-[320px] overflow-hidden rounded-lg border border-border bg-black/80">
        {failed ? (
          <div className="flex h-[420px] flex-col items-center justify-center gap-2 text-ink-muted">
            <ImageOff className="h-6 w-6" /><span className="text-xs">{t('beacon.screenshotFailed')}</span>
          </div>
        ) : (
          <div className="flex max-h-[70vh] items-center justify-center">
            <img src={screenshotUrl(payloadId, current.filename)} alt={current.filename} onLoad={() => setLoaded(true)} onError={() => setFailed(true)} className={`max-h-[70vh] w-auto max-w-full object-contain ${loaded ? 'block' : 'invisible absolute'}`} />
            {!loaded && <div className="absolute inset-0 flex items-center justify-center text-xs text-ink-muted">{t('beacon.screenshotLoading')}</div>}
          </div>
        )}
      </div>
    </Modal>
  );
}

export function TagGroupModal({
  group, listenerNameById, onClose, onOpenDetail, onOpenScreenshot, onDelete, deletePending, onFilterInList,
}: {
  group: VictimTagGroup | null; listenerNameById: Record<string, string>; onClose: () => void;
  onOpenDetail: (v: VictimResponse) => void; onOpenScreenshot: (v: VictimResponse) => void;
  onDelete: (v: VictimResponse) => void; deletePending: (id: string) => boolean; onFilterInList: (tag: string) => void;
}) {
  const { t, locale } = useT();
  const [page, setPage] = useState(1);
  const [exporting, setExporting] = useState(false);

  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { if (group) setPage(1); }, [group?.tag]);

  const open = group !== null;
  const victimsQuery = useQuery({ queryKey: queryKeys.beacon.victimsByTag(group?.tag, page, 20), queryFn: () => listVictimsByTag(group!.tag, page, 20), enabled: open });

  if (!group) return null;

  return (
    <Modal
      open={open} onOpenChange={n => (n ? undefined : onClose())} title={t('beacon.group.detailTitle')} size="xl"
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={onClose}>{t('common.close')}</Button>
          <Button variant="secondary" size="sm" onClick={() => { onClose(); onFilterInList(group.tag); }}><Filter className="h-3.5 w-3.5" />{t('beacon.group.filterInList')}</Button>
          <Button variant="primary" size="sm" disabled={(victimsQuery.data?.total ?? 0) === 0} loading={exporting} title={t('beacon.group.exportTagHint')} onClick={() => void runDownload(() => downloadVictimsByTagZip(group.tag), t('beacon.exportFailed'), setExporting)}>
            <Download className="h-3.5 w-3.5" />{t('beacon.group.exportTag')}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span className="max-w-[380px] truncate font-semibold text-ink" title={group.tag}>{group.tag}</span>
            <ActivityBadge activity={gradeLastSeen(group.last_seen)} />
            <span className="text-ink-secondary">{t('beacon.group.runsVal', { count: group.runs })}</span>
            <span className="text-ink-muted">{t('beacon.group.firstSeen')} {formatRelativeTime(group.first_seen, locale)}</span>
            <span className="text-ink-muted" title={formatDateTime(group.last_seen)}>{t('beacon.group.lastSeen')} {formatRelativeTime(group.last_seen, locale)}</span>
          </div>
          <Button size="xs" variant="ghost" loading={victimsQuery.isFetching} onClick={() => void victimsQuery.refetch()}><RefreshCw className="h-3 w-3" />{t('common.refresh')}</Button>
        </div>
        {victimsQuery.isError ? <LoadErrorAlert message={t('beacon.loadFailed')} onRetry={() => void victimsQuery.refetch()} />
          : victimsQuery.isLoading ? <SkeletonList count={4} className="animate-delayed-reveal space-y-2" itemClassName="h-14 rounded-lg" />
          : (victimsQuery.data?.data ?? []).length === 0 ? <EmptyState title={t('beacon.group.emptyDetail')} />
          : (
            <>
              <VictimTable compact victims={victimsQuery.data?.data ?? []} listenerNameById={listenerNameById} onOpenDetail={onOpenDetail} onOpenScreenshot={onOpenScreenshot} onDelete={onDelete} deletePending={deletePending} />
              <Pagination page={page} pageSize={20} total={victimsQuery.data?.total ?? 0} onPageChange={setPage} />
            </>
          )}
      </div>
    </Modal>
  );
}

type DetailTab = 'overview' | 'shots' | 'raw';

export function VictimDetailSheet({
  victim, listenerNameById, revokedPayloads, onPayloadRevoked, onClose, onOpenScreenshot, onRemove, removePending,
}: {
  victim: VictimResponse | null; listenerNameById: Record<string, string>; revokedPayloads: ReadonlySet<string>;
  onPayloadRevoked: (id: string) => void; onClose: () => void;
  onOpenScreenshot: (v: VictimResponse, shots: VictimShot[], index: number) => void;
  onRemove: (v: VictimResponse) => void; removePending: boolean;
}) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const { confirm } = useConfirm();
  const [tab, setTab] = useState<DetailTab>('overview');

  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { if (victim) setTab('overview'); }, [victim?.id]);

  const open = victim !== null;
  const shotsQuery = useQuery({ queryKey: queryKeys.beacon.victimScreenshots(victim?.id), queryFn: () => listVictimScreenshots(victim!.id), enabled: open && tab === 'shots' });
  const revokeMutation = useAppMutation({
    mutationFn: (id: string) => revokeBeaconPayload(id),
    successToast: t('beacon.revoke.done'), errorFallback: t('beacon.revoke.failed'),
    invalidate: [queryKeys.exetools.buildAuditsAll], onSuccess: (_res, id) => onPayloadRevoked(id),
  });

  if (!victim) return null;

  const listenerName = listenerNameById[victim.listener_id] ?? victim.listener_id;
  const vm = detectVM(victim.hostname, victim.username, victim.internal_ips, victim.mac_address);
  const nics = parseInternalIps(victim.internal_ips);
  const isRevoked = Boolean(victim.payload_id && revokedPayloads.has(victim.payload_id));

  const handleRevoke = async () => {
    if (!victim.payload_id || isRevoked) return;
    if (await confirm({ title: t('beacon.revoke.confirmTitle'), description: t('beacon.revoke.confirmDesc', { payloadId: victim.payload_id }), confirmLabel: t('beacon.revoke.confirmBtn'), danger: true })) {
      revokeMutation.mutate(victim.payload_id);
    }
  };

  const fields: Array<{ label: string; value: string; copy?: string; mono?: boolean }> = [
    { label: t('beacon.hostsHostname'), value: victim.hostname },
    { label: t('beacon.hostsUsername'), value: victim.username },
    { label: t('beacon.hostsTargetId'), value: victim.target_id, mono: true },
    { label: t('beacon.hostsPayloadId'), value: victim.payload_id, mono: true },
    { label: t('beacon.hostsListener'), value: listenerName },
    { label: t('beacon.hostsOsVersion'), value: victim.os_version },
    { label: t('beacon.hostsUptime'), value: victim.uptime },
    { label: t('beacon.hostsMac'), value: victim.mac_address, mono: true },
    { label: t('beacon.hostsSourceIp'), value: victim.socket_source_ip, mono: true },
    { label: t('beacon.hostsPublicIp'), value: parseIp(victim.public_ip), copy: victim.public_ip, mono: true },
    { label: t('beacon.hostsFirstSeen'), value: formatDateTime(victim.first_seen_at), mono: true },
  ];
  const summaryText = [...fields.map(f => `${f.label}: ${(f.copy ?? f.value) || '—'}`), `${t('beacon.hostsLastSeen')}: ${formatDateTime(victim.last_seen_at)}`].join('\n');
  const tabs: Array<[DetailTab, string]> = [['overview', t('beacon.drawer.tabOverview')], ['shots', t('beacon.drawer.tabShots')], ['raw', t('beacon.drawer.tabRaw')]];

  return (
    <Sheet
      open={open} onOpenChange={n => (n ? undefined : onClose())} width="lg"
      title={<div className="flex flex-wrap items-center gap-2"><span className="truncate">{victim.hostname || '—'}</span><ActivityBadge activity={victimActivity(victim)} /><VmBadge vm={vm} /></div>}
      description={t('beacon.hostsSub', { host: victim.hostname || '—', user: victim.username || '—' })}
      footer={
        <div className="flex w-full flex-wrap items-center gap-2">
          <Button variant="secondary" size="sm" onClick={() => void copyWithToast(summaryText, t('common.copied'))}><Copy className="h-3.5 w-3.5" />{t('beacon.drawer.copyInfo')}</Button>
          <div className="ml-auto flex items-center gap-2">
            {victim.campaign_id && (
              <Button variant="secondary" size="sm" onClick={() => { onClose(); void navigate(`/campaigns/${victim.campaign_id}`); }}>
                <ExternalLink className="h-3.5 w-3.5" />{t('beacon.drawer.goCampaign')}
              </Button>
            )}
            <Button variant="dangerOutline" size="sm" disabled={!victim.payload_id || isRevoked} loading={revokeMutation.isPending} onClick={() => void handleRevoke()} title={t('beacon.revoke.hint')}>
              <ShieldBan className="h-3.5 w-3.5" />{t(isRevoked ? 'beacon.revoke.revoked' : 'beacon.revoke.action')}
            </Button>
            <Button variant="ghost" size="sm" loading={removePending} onClick={() => onRemove(victim)}><Trash2 className="h-3.5 w-3.5" />{t('beacon.drawer.remove')}</Button>
          </div>
        </div>
      }
    >
      <div
        className="flex items-center gap-1 border-b border-border"
        role="tablist"
        aria-label={t('beacon.drawer.tabs')}
        onKeyDown={e => {
          const idx = tabs.findIndex(([k]) => k === tab);
          let nextIdx = -1;
          if (e.key === 'ArrowRight') nextIdx = (idx + 1) % tabs.length;
          else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + tabs.length) % tabs.length;
          else if (e.key === 'Home') nextIdx = 0;
          else if (e.key === 'End') nextIdx = tabs.length - 1;
          if (nextIdx >= 0) {
            e.preventDefault();
            setTab(tabs[nextIdx]![0]);
            const btns = e.currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]');
            btns[nextIdx]?.focus();
          }
        }}
      >
        {tabs.map(([key, label]) => (
          <button key={key} type="button" role="tab" aria-selected={tab === key} tabIndex={tab === key ? 0 : -1} onClick={() => setTab(key)} className={`-mb-px border-b-2 px-3 py-2 text-sm transition-colors ${tab === key ? 'border-brand font-medium text-brand-ink' : 'border-transparent text-ink-muted hover:text-ink'}`}>
            {label}
          </button>
        ))}
      </div>

      {tab === 'overview' && (
        <div role="tabpanel" className="mt-4 space-y-4">
          {vm.likely && <Alert tone="warning" title={t('beacon.vm.title')}>{formatVmReasons(vm.reasons, t)}</Alert>}
          <div className="grid grid-cols-2 gap-x-4 gap-y-2.5 text-xs">
            {fields.map(f => <MetricCell key={f.label} label={f.label} value={f.value} mono={f.mono} title={f.value || undefined} />)}
            <div>
              <div className="text-ink-muted">{t('beacon.hostsLastSeen')}</div>
              <div className="font-mono text-ink-secondary">{formatDateTime(victim.last_seen_at)}{victim.last_seen_at ? ` (${formatRelativeTime(victim.last_seen_at, locale)})` : ''}</div>
            </div>
          </div>
          {nics.length > 0 && <div><div className="mb-1.5 text-xs font-medium text-ink">{t('beacon.drawer.network')} · {nics.length}</div><NicList nics={nics} labeled /></div>}
        </div>
      )}

      {tab === 'shots' && (
        <div role="tabpanel" className="mt-4">
          {shotsQuery.isLoading ? <div className="animate-delayed-reveal flex h-40 items-center justify-center text-xs text-ink-muted">{t('common.loading')}</div>
            : shotsQuery.isError ? <LoadErrorAlert message={t('beacon.loadFailed')} onRetry={() => void shotsQuery.refetch()} />
            : (shotsQuery.data?.data ?? []).length === 0 ? <div className="flex h-40 items-center justify-center rounded-lg border border-dashed border-border text-xs text-ink-muted">{t('beacon.drawer.noShots')}</div>
            : (
              <>
                <div className="grid grid-cols-3 gap-2">
                  {(shotsQuery.data?.data ?? []).map((shot, i) => (
                    <button key={shot.filename} type="button" title={t('beacon.drawer.shotZoom')} onClick={() => onOpenScreenshot(victim, shotsQuery.data?.data ?? [], i)} className="group relative overflow-hidden rounded-lg border border-border">
                      <img src={screenshotUrl(victim.payload_id, shot.filename)} alt={shot.filename} loading="lazy" className="h-28 w-full object-cover transition-opacity group-hover:opacity-90" />
                      <span className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/70 to-transparent px-1.5 py-1 text-[10px] text-white">{formatDateTime(shot.captured_at).slice(5, 16)}</span>
                    </button>
                  ))}
                </div>
                <p className="mt-3 text-[11px] text-ink-muted">{t('beacon.drawer.shotsNote', { count: shotsQuery.data?.total ?? 0 })}</p>
              </>
            )}
        </div>
      )}

      {tab === 'raw' && (
        <div role="tabpanel" className="mt-4 space-y-3">
          {([[t('beacon.drawer.rawNet'), victim.internal_ips || '—', 'max-h-40'], [t('beacon.drawer.rawJson'), formatVictimRawJson(victim, listenerName), 'max-h-72']] as const).map(([label, text, h]) => (
            <div key={label}>
              <div className="mb-1 text-xs font-medium text-ink">{label}</div>
              <pre className={`${h} overflow-auto overscroll-contain rounded-md bg-surface-muted p-2 font-mono text-[11px] text-ink-secondary`}>{text}</pre>
            </div>
          ))}
          <Button variant="secondary" size="sm" onClick={() => void copyWithToast(formatVictimRawJson(victim, listenerName), t('common.copied'))}>
            <Copy className="h-3.5 w-3.5" />{t('beacon.drawer.copyRaw')}
          </Button>
        </div>
      )}
    </Sheet>
  );
}
