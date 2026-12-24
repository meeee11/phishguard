import { useEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Building2, CheckCircle2, Download, Globe, MapPin, Plus, RotateCcw, Save, Search, Sparkles, Trash2, Upload, X } from 'lucide-react';
import { toast } from 'sonner';
import type { GeoIPIntranetZone, GeoIPLocation } from '@/api/generated';
import { getGeoipStatus, lookupGeoip, removeGeoipDatabase, startGeoipDownload, updateGeoipIntranetZones, uploadGeoipDatabase } from '@/api/system';
import { queryKeys } from '@/api/queryKeys';
import { Alert, Badge, Button, DisclosurePanel, Input, Skeleton, Switch, type BadgeTone } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatBytes, formatDateTime } from '@/lib/format';
import { useAppMutation } from '@/lib/useAppMutation';
import { useConfirmAction } from '@/lib/useConfirmAction';
import { QueryBody, SettingsCard } from './settingsUi';

const SAMPLE_ZONES_ZH: GeoIPIntranetZone[] = [
  { cidr: '10.20.14.0/24', label: '北京总部 · 研发办公网' },
  { cidr: '10.20.32.0/24', label: '上海分部 · 财务中心' },
];
const SAMPLE_ZONES_EN: GeoIPIntranetZone[] = [
  { cidr: '10.20.14.0/24', label: 'HQ Beijing · Engineering LAN' },
  { cidr: '10.20.32.0/24', label: 'Shanghai Office · Finance' },
];

function serializeZones(list: GeoIPIntranetZone[]): string {
  return JSON.stringify(list.map(z => [z.cidr.trim(), z.label.trim()]));
}

export function GeoipCard({ onDirtyChange }: { onDirtyChange?: (dirty: boolean) => void } = {}) {
  const { t, locale } = useT();
  const qc = useQueryClient();
  const askConfirm = useConfirmAction();
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const dragDepthRef = useRef(0);
  const wasDownloadingRef = useRef(false);

  const [draggingXdb, setDraggingXdb] = useState(false);
  const [selectedPreset, setSelectedPreset] = useState<'full' | 'lite'>('full');
  const [includeIpv6, setIncludeIpv6] = useState(false);
  const [testIp, setTestIp] = useState('');
  const [lookupResult, setLookupResult] = useState<{ ip: string; installed: boolean; location: GeoIPLocation } | null>(null);
  const [zonesDraft, setZonesDraft] = useState<GeoIPIntranetZone[] | null>(null);

  const geoQuery = useQuery({ queryKey: queryKeys.settings.geoip, queryFn: getGeoipStatus, refetchInterval: q => (q.state.data?.downloading ? 1000 : false) });
  const status = geoQuery.data;
  const savedZones = useMemo(() => status?.intranet_zones ?? [], [status?.intranet_zones]);
  const activeZones = zonesDraft ?? savedZones;
  const zonesDirty = useMemo(
    () => zonesDraft !== null && serializeZones(zonesDraft) !== serializeZones(savedZones),
    [zonesDraft, savedZones],
  );

  useEffect(() => {
    if (!status) return;
    if (wasDownloadingRef.current && !status.downloading) {
      if (status.last_error) toast.error(status.last_error);
      else if (status.installed) toast.success(t('settings.sec.geoipDownloadComplete'));
    }
    wasDownloadingRef.current = status.downloading;
  }, [status, t]);

  const downloadMutation = useAppMutation({
    mutationFn: () => startGeoipDownload(selectedPreset, includeIpv6),
    onSuccess: next => { qc.setQueryData(queryKeys.settings.geoip, next); wasDownloadingRef.current = true; toast.info(t('settings.sec.geoipDownloadStarted')); },
  });
  const uploadMutation = useAppMutation({
    mutationFn: (file: File) => uploadGeoipDatabase(file),
    onSuccess: res => qc.setQueryData(queryKeys.settings.geoip, res.status),
    successToast: res => t('settings.sec.geoipUploadSuccess', { ver: res.file.ip_version, size: formatBytes(res.file.file_size ?? 0) }),
  });
  const removeMutation = useAppMutation({
    mutationFn: () => removeGeoipDatabase('all'),
    onSuccess: next => { qc.setQueryData(queryKeys.settings.geoip, next); setLookupResult(null); },
    successToast: t('settings.sec.geoipRemovedToast'),
  });
  const saveZonesMutation = useAppMutation({
    mutationFn: (zones: GeoIPIntranetZone[]) => updateGeoipIntranetZones(zones),
    onSuccess: res => {
      qc.setQueryData(queryKeys.settings.geoip, res.status);
      setZonesDraft(null);
      setLookupResult(null);
    },
    successToast: res => t('settings.sec.geoipZonesSavedToast', { count: res.zones.length }),
  });
  const effectiveDirty = zonesDirty && !saveZonesMutation.isPending;
  useEffect(() => {
    onDirtyChange?.(effectiveDirty);
    return () => { onDirtyChange?.(false); };
  }, [effectiveDirty, onDirtyChange]);
  const lookupMutation = useAppMutation({ mutationFn: (ip: string) => lookupGeoip(ip), onSuccess: setLookupResult });

  const activePresetMeta = status?.presets.find(p => p.id === selectedPreset) ?? status?.presets[0];
  const downloadPct = status?.downloading && status.total_bytes && status.total_bytes > 0 ? Math.min(100, Math.round(((status.downloaded_bytes ?? 0) / status.total_bytes) * 100)) : null;

  const locationBadges: Array<{ text: string; tone: BadgeTone }> = lookupResult
    ? ([
        [lookupResult.location.zone, 'settings.sec.geoipZone', 'brand'],
        [lookupResult.location.country, 'settings.sec.geoipCountry', 'neutral'],
        [lookupResult.location.province, 'settings.sec.geoipProvince', 'neutral'],
        [lookupResult.location.city, 'settings.sec.geoipCity', 'neutral'],
        [lookupResult.location.district, 'settings.sec.geoipDistrict', 'brand'],
        [lookupResult.location.isp, 'settings.sec.geoipIsp', 'info'],
      ] as const).filter(([val]) => Boolean(val)).map(([val, key, tone]) => ({ text: `${t(key)}: ${val}`, tone }))
    : [];

  const updateZoneRow = (idx: number, patch: Partial<GeoIPIntranetZone>) => {
    const base = zonesDraft ?? savedZones;
    setZonesDraft(base.map((row, i) => (i === idx ? { ...row, ...patch } : row)));
  };
  const addZoneRow = () => {
    const base = zonesDraft ?? savedZones;
    setZonesDraft([...base, { cidr: '', label: '' }]);
  };
  const removeZoneRow = (idx: number) => {
    const base = zonesDraft ?? savedZones;
    setZonesDraft(base.filter((_, i) => i !== idx));
  };
  const fillSampleZones = () => {
    const base = zonesDraft ?? savedZones;
    const existing = new Set(base.map(z => z.cidr.trim().toLowerCase()).filter(Boolean));
    const samples = (locale === 'en-US' ? SAMPLE_ZONES_EN : SAMPLE_ZONES_ZH).filter(s => !existing.has(s.cidr.toLowerCase()));
    if (samples.length > 0) setZonesDraft([...base, ...samples]);
  };

  const handleXdbFile = (file: File | null | undefined) => {
    if (!file || status?.downloading || uploadMutation.isPending) return;
    if (!file.name.toLowerCase().endsWith('.xdb')) {
      toast.error(t('settings.sec.geoipInvalidExt'));
      return;
    }
    uploadMutation.mutate(file);
  };

  return (
    <div
      className="relative"
      onDragEnter={e => {
        if (!e.dataTransfer?.types?.includes('Files') || status?.downloading || uploadMutation.isPending) return;
        e.preventDefault();
        dragDepthRef.current += 1;
        setDraggingXdb(true);
      }}
      onDragOver={e => {
        if (!e.dataTransfer?.types?.includes('Files') || status?.downloading || uploadMutation.isPending) return;
        e.preventDefault();
        if (!draggingXdb) setDraggingXdb(true);
      }}
      onDragLeave={() => {
        dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
        if (dragDepthRef.current === 0) setDraggingXdb(false);
      }}
      onDrop={e => {
        e.preventDefault();
        dragDepthRef.current = 0;
        setDraggingXdb(false);
        handleXdbFile(e.dataTransfer?.files?.[0]);
      }}
    >
    <SettingsCard
      title={t('settings.sec.geoipTitle')} description={t('settings.sec.geoipDesc')} contentClassName="space-y-4"
      badges={status ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <Badge size="sm" tone={status.downloading ? 'info' : status.installed ? 'success' : 'neutral'} dot>
            {status.downloading ? t('settings.sec.geoipDownloading') : status.installed ? t('settings.sec.geoipInstalled') : t('settings.sec.geoipNotInstalled')}
          </Badge>
          {savedZones.length > 0 && (
            <Badge size="sm" tone="brand">{t('settings.sec.geoipZonesBadge', { count: savedZones.length })}</Badge>
          )}
        </div>
      ) : undefined}
      actions={
        <div className="flex flex-wrap items-center gap-2">
          <input ref={fileInputRef} type="file" accept=".xdb" className="hidden" onChange={e => { const file = e.target.files?.[0]; e.target.value = ''; handleXdbFile(file); }} />
          <Button size="sm" variant="secondary" disabled={Boolean(status?.downloading) || uploadMutation.isPending} loading={uploadMutation.isPending} onClick={() => fileInputRef.current?.click()}>
            <Upload className="h-3.5 w-3.5" />{t('settings.sec.geoipUploadBtn')}
          </Button>
          {status?.installed && (
            <Button
              size="sm" variant="ghost" className="text-danger-ink hover:bg-danger-soft" disabled={Boolean(status.downloading) || removeMutation.isPending} loading={removeMutation.isPending}
              onClick={() => askConfirm({ title: t('settings.sec.geoipRemoveConfirmTitle'), description: t('settings.sec.geoipRemoveConfirmDesc'), confirmLabel: t('settings.sec.geoipRemoveBtn'), danger: true }, () => removeMutation.mutate())}
            >
              <Trash2 className="h-3.5 w-3.5" />{t('settings.sec.geoipRemoveBtn')}
            </Button>
          )}
        </div>
      }
    >
      <QueryBody isLoading={geoQuery.isLoading} isError={geoQuery.isError} error={geoQuery.error} onRetry={() => void geoQuery.refetch()} skeleton={<Skeleton className="h-28 w-full rounded-lg" />}>
        {status && (
          <>
            {status.installed && (
              <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-surface-muted/30 px-3.5 py-2.5 text-xs">
                <CheckCircle2 className="h-4 w-4 shrink-0 text-success" />
                {([[4, status.v4], [6, status.v6]] as const).map(([ver, f]) => (
                  <Badge key={ver} size="sm" tone={f.installed ? 'success' : 'neutral'}>
                    {f.installed ? t('settings.sec.geoipFileReady', { ver, size: formatBytes(f.file_size ?? 0) }) : t('settings.sec.geoipFileMissing', { ver })}
                  </Badge>
                ))}
                {status.v4.built_at && <span className="font-mono text-[11px] text-ink-muted tnum">{t('settings.sec.geoipBuiltAt', { time: formatDateTime(status.v4.built_at) })}</span>}
              </div>
            )}

            {status.downloading && (
              <div className="space-y-2 rounded-lg border border-brand-border bg-brand-soft/40 p-3 text-xs">
                <div className="flex items-center justify-between gap-2 font-medium text-brand-ink">
                  <span>{status.download_stage === 'ipv6' ? t('settings.sec.geoipStageV6') : t('settings.sec.geoipStageV4')}</span>
                  <span className="font-mono tnum">{formatBytes(status.downloaded_bytes ?? 0)}{status.total_bytes ? ` / ${formatBytes(status.total_bytes)} (${downloadPct ?? 0}%)` : ''}</span>
                </div>
                <div className="h-1.5 overflow-hidden rounded-full bg-surface-muted"><div className="h-full rounded-full bg-brand transition-[width] duration-300" style={{ width: `${downloadPct ?? 25}%` }} /></div>
              </div>
            )}

            {!status.downloading && status.last_error && <Alert tone="danger" title={t('common.loadFailed')}>{status.last_error}</Alert>}

            <DisclosurePanel
              key={status.installed && !status.downloading ? 'geoip-ready' : 'geoip-setup'}
              defaultOpen={!status.installed || status.downloading}
              icon={<Download className="h-4 w-4" />}
              title={t('settings.ux.geoipUpdatePanel')}
              summary={status.installed ? t('settings.ux.geoipUpdateSummary') : t('settings.ux.geoipNeedsInstall')}
              bodyClassName="space-y-4"
            >
              <div className="grid gap-3 md:grid-cols-2">
                {status.presets.map(preset => {
                  const isFull = preset.id === 'full';
                  return (
                    <button
                      key={preset.id} type="button" aria-pressed={selectedPreset === preset.id} disabled={status.downloading} onClick={() => setSelectedPreset(preset.id === 'lite' ? 'lite' : 'full')}
                      className={cn('rounded-xl border p-3.5 text-left transition-colors', selectedPreset === preset.id ? 'border-brand-border bg-brand-soft/35' : 'border-border bg-surface-muted/20 hover:border-border-strong')}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-xs font-semibold text-ink">{isFull ? t('settings.sec.geoipPresetFullTitle') : t('settings.sec.geoipPresetLiteTitle')}</span>
                        <Badge size="sm" tone={preset.has_district ? 'brand' : 'neutral'}>{preset.has_district ? t('settings.sec.geoipDistrictBadge') : t('settings.sec.geoipCityOnlyBadge')}</Badge>
                      </div>
                      <p className="mt-1 text-[11px] leading-relaxed text-ink-muted">{isFull ? t('settings.sec.geoipPresetFullDesc') : t('settings.sec.geoipPresetLiteDesc')}</p>
                      <div className="mt-2 flex flex-wrap items-center gap-2 font-mono text-[10px] text-ink-muted tnum">
                        <span>{preset.source}</span><span>·</span><span>IPv4 ~{preset.v4_size_hint_mb} MB</span><span>·</span><span>IPv6 ~{preset.v6_size_hint_mb} MB</span>
                      </div>
                    </button>
                  );
                })}
              </div>

              <div className="flex flex-wrap items-center justify-between gap-3">
                <Switch checked={includeIpv6} disabled={status.downloading} onCheckedChange={setIncludeIpv6} label={t('settings.sec.geoipIncludeV6', { size: activePresetMeta?.v6_size_hint_mb ?? 52 })} className="text-xs text-ink-secondary" />
                <Button size="sm" variant="primary" disabled={status.downloading || downloadMutation.isPending} loading={status.downloading || downloadMutation.isPending} onClick={() => downloadMutation.mutate()}>
                  <Download className="h-3.5 w-3.5" />{status.installed ? t('settings.sec.geoipRedownloadBtn') : t('settings.sec.geoipDownloadBtn')}
                </Button>
              </div>
              <p className="text-[11px] text-ink-muted">{t('settings.sec.geoipDropHint')}</p>
            </DisclosurePanel>

            <DisclosurePanel
              defaultOpen={savedZones.length > 0}
              icon={<Building2 className="h-4 w-4 text-brand" />}
              title={t('settings.sec.geoipZonesTitle')}
              summary={savedZones.length > 0 ? t('settings.sec.geoipZonesSummary', { count: savedZones.length }) : t('settings.sec.geoipZonesEmptySummary')}
              badge={zonesDirty ? <Badge size="sm" tone="warning">{t('common.unsavedChanges')}</Badge> : savedZones.length > 0 ? <Badge size="sm" tone="brand">{t('settings.sec.geoipZonesBadge', { count: savedZones.length })}</Badge> : undefined}
              bodyClassName="space-y-3"
            >
              <p className="text-xs leading-relaxed text-ink-muted">{t('settings.sec.geoipZonesHint')}</p>

              {activeZones.length === 0 ? (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-dashed border-border bg-surface-muted/20 px-3.5 py-3 text-xs text-ink-muted">
                  <span>{t('settings.sec.geoipZonesEmpty')}</span>
                  <div className="flex items-center gap-2">
                    <Button size="sm" variant="ghost" onClick={fillSampleZones}><Sparkles className="h-3.5 w-3.5" />{t('settings.sec.geoipZonesExampleBtn')}</Button>
                    <Button size="sm" variant="secondary" onClick={addZoneRow}><Plus className="h-3.5 w-3.5" />{t('settings.sec.geoipZonesAddBtn')}</Button>
                  </div>
                </div>
              ) : (
                <div className="space-y-2">
                  <div className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_auto] gap-2 px-0.5 text-[11px] font-medium text-ink-muted">
                    <span>{t('settings.sec.geoipZonesCidrCol')}</span>
                    <span>{t('settings.sec.geoipZonesLabelCol')}</span>
                    <span className="w-8" />
                  </div>
                  {activeZones.map((row, idx) => (
                    <div key={idx} className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_auto] items-center gap-2">
                      <Input
                        value={row.cidr}
                        onChange={e => updateZoneRow(idx, { cidr: e.target.value })}
                        placeholder={t('settings.sec.geoipZonesCidrPlaceholder')}
                        className="font-mono text-xs"
                        aria-label={`${t('settings.sec.geoipZonesCidrCol')} ${idx + 1}`}
                      />
                      <Input
                        value={row.label}
                        onChange={e => updateZoneRow(idx, { label: e.target.value })}
                        placeholder={t('settings.sec.geoipZonesLabelPlaceholder')}
                        className="text-xs"
                        aria-label={`${t('settings.sec.geoipZonesLabelCol')} ${idx + 1}`}
                      />
                      <Button
                        size="iconSm" variant="ghost" className="text-ink-muted hover:text-danger-ink"
                        aria-label={t('common.delete')} title={t('common.delete')}
                        onClick={() => removeZoneRow(idx)}
                      >
                        <X className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ))}
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border pt-2.5">
                <Button size="sm" variant="secondary" disabled={activeZones.length >= 256} onClick={addZoneRow}>
                  <Plus className="h-3.5 w-3.5" />{t('settings.sec.geoipZonesAddBtn')}
                </Button>
                <div className="flex items-center gap-2">
                  {zonesDirty && (
                    <Button size="sm" variant="ghost" disabled={saveZonesMutation.isPending} onClick={() => setZonesDraft(null)}>
                      <RotateCcw className="h-3.5 w-3.5" />{t('common.discardChanges')}
                    </Button>
                  )}
                  <Button
                    size="sm" variant="primary" disabled={!zonesDirty || saveZonesMutation.isPending} loading={saveZonesMutation.isPending}
                    onClick={() => saveZonesMutation.mutate(activeZones.filter(z => z.cidr.trim() !== '' || z.label.trim() !== ''))}
                  >
                    <Save className="h-3.5 w-3.5" />{t('common.save')}
                  </Button>
                </div>
              </div>
            </DisclosurePanel>

            <DisclosurePanel
              title={t('settings.sec.geoipTesterTitle')}
              icon={<Globe className="h-4 w-4 text-brand" />}
              summary={lookupResult ? `${lookupResult.ip}${lookupResult.location.display ? ` · ${lookupResult.location.display}` : ''}` : t('settings.sec.geoipTesterPlaceholder')}
              bodyClassName="space-y-2.5"
            >
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  value={testIp} onChange={e => setTestIp(e.target.value)} placeholder={t('settings.sec.geoipTesterPlaceholder')} className="min-w-0 flex-1 font-mono text-xs"
                  onKeyDown={e => { if (e.key === 'Enter' && testIp.trim()) { e.preventDefault(); lookupMutation.mutate(testIp.trim()); } }}
                />
                <Button size="sm" variant="secondary" disabled={!testIp.trim() || lookupMutation.isPending} loading={lookupMutation.isPending} onClick={() => lookupMutation.mutate(testIp.trim())}>
                  <Search className="h-3.5 w-3.5" />{t('settings.sec.geoipTesterBtn')}
                </Button>
              </div>
              {lookupResult && (
                <div className="flex flex-wrap items-center gap-1.5 text-xs">
                  <MapPin className="h-3.5 w-3.5 shrink-0 text-ink-muted" />
                  <span className="font-mono text-ink-secondary">{lookupResult.ip}</span>
                  {locationBadges.length > 0 ? locationBadges.map(b => <Badge key={b.text} size="sm" tone={b.tone}>{b.text}</Badge>)
                    : lookupResult.location.display ? <Badge size="sm" tone="neutral">{lookupResult.location.display}</Badge>
                      : <span className="text-ink-muted">{t('settings.sec.geoipTesterEmpty')}</span>}
                </div>
              )}
            </DisclosurePanel>
          </>
        )}
      </QueryBody>
    </SettingsCard>
    {draggingXdb && (
      <div className="pointer-events-none absolute inset-0 z-20 flex flex-col items-center justify-center gap-1.5 rounded-xl border-2 border-dashed border-brand bg-brand-soft/85 px-6 text-center backdrop-blur-[2px]">
        <span className="flex h-10 w-10 items-center justify-center rounded-xl border border-brand-border bg-surface text-brand-ink shadow-xs">
          <Upload className="h-5 w-5" aria-hidden />
        </span>
        <p className="text-sm font-semibold text-brand-ink">{t('settings.sec.geoipDropTitle')}</p>
        <p className="text-xs text-ink-secondary">{t('settings.sec.geoipDropDesc')}</p>
      </div>
    )}
    </div>
  );
}
