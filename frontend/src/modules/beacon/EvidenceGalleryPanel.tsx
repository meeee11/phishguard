import { useEffect, useMemo, useState } from 'react';
import { ChevronLeft, ChevronRight, Download, FileArchive, Image as ImageIcon, Pin, ZoomIn } from 'lucide-react';
import {
  Badge, Button, CopyButton, EmptyState, Modal, Segmented,
} from '@/design-system';
import { evidenceUrl, type Evidence } from '@/api/beacon';
import { useT } from '@/i18n';
import { formatBytes, formatDateTime } from '@/lib/format';

type EvidenceFilter = 'all' | 'shots' | 'files' | 'pinned';

interface EvidenceGalleryPanelProps {
  evidence: Evidence[];
  onTogglePin?: (ev: Evidence) => void;
}

export function EvidenceGalleryPanel({ evidence, onTogglePin }: EvidenceGalleryPanelProps) {
  const { t } = useT();
  const [filter, setFilter] = useState<EvidenceFilter>('all');
  const [lightboxIdx, setLightboxIdx] = useState<number | null>(null);

  const isImage = (ev: Evidence) => Boolean(ev.content_type?.startsWith('image/') || /\.(png|jpe?g|gif|webp|bmp)$/i.test(ev.name));
  const pinnedCount = useMemo(() => evidence.filter(ev => ev.pinned).length, [evidence]);
  const allShotsCount = useMemo(() => evidence.filter(isImage).length, [evidence]);
  const allFilesCount = evidence.length - allShotsCount;

  const filtered = useMemo(() => {
    if (filter === 'pinned') return evidence.filter(ev => ev.pinned);
    if (filter === 'shots') return evidence.filter(isImage);
    if (filter === 'files') return evidence.filter(ev => !isImage(ev));
    return evidence;
  }, [evidence, filter]);

  const screenshots = useMemo(() => filtered.filter(isImage), [filtered]);
  const otherFiles = useMemo(() => filtered.filter(ev => !isImage(ev)), [filtered]);

  const activeShot = lightboxIdx !== null ? screenshots[lightboxIdx] ?? null : null;

  useEffect(() => {
    if (lightboxIdx === null || screenshots.length <= 1) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'ArrowLeft') setLightboxIdx(i => (i === null ? null : (i - 1 + screenshots.length) % screenshots.length));
      if (e.key === 'ArrowRight') setLightboxIdx(i => (i === null ? null : (i + 1) % screenshots.length));
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [lightboxIdx, screenshots.length]);

  if (evidence.length === 0) {
    return <EmptyState icon={<ImageIcon className="h-5 w-5" />} title={t('beacon.evidence.empty')} />;
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Segmented<EvidenceFilter>
          size="sm"
          value={filter}
          onChange={v => { setFilter(v); setLightboxIdx(null); }}
          options={[
            { value: 'all', label: t('beacon.evidence.filterAll'), count: evidence.length },
            { value: 'shots', label: t('beacon.evidence.filterShots'), count: allShotsCount },
            { value: 'files', label: t('beacon.evidence.filterFiles'), count: allFilesCount },
            { value: 'pinned', label: t('beacon.evidence.filterPinned'), count: pinnedCount },
          ]}
        />
      </div>
      {filtered.length === 0 && (
        <EmptyState icon={<ImageIcon className="h-5 w-5" />} title={t('common.noResults')} />
      )}
      {screenshots.length > 0 && (
        <div className="space-y-3">
          <div className="flex items-center justify-between gap-2">
            <h4 className="flex items-center gap-1.5 text-xs font-semibold text-ink">
              <ImageIcon className="h-3.5 w-3.5 text-brand" aria-hidden />
              {t('beacon.evidence.screenshots', { count: screenshots.length })}
            </h4>
            <span className="text-[11px] text-ink-muted">{t('beacon.drawer.shotZoom')}</span>
          </div>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {screenshots.map((shot, idx) => (
              <div
                key={shot.id}
                className="group overflow-hidden rounded-xl border border-border bg-surface shadow-xs transition-all hover:border-border-strong hover:shadow-card-hover"
              >
                <button
                  type="button"
                  onClick={() => setLightboxIdx(idx)}
                  title={t('beacon.drawer.shotZoom')}
                  className="relative block aspect-video w-full overflow-hidden bg-surface-muted"
                >
                  <img
                    src={evidenceUrl(shot.id)}
                    alt={shot.name}
                    loading="lazy"
                    className="h-full w-full object-cover transition-transform duration-200 group-hover:scale-[1.03]"
                  />
                  <span className="absolute inset-0 bg-gradient-to-t from-black/35 via-transparent to-transparent opacity-0 transition-opacity group-hover:opacity-100" />
                  <span className="absolute right-2 top-2 rounded-md bg-black/65 p-1.5 text-white opacity-0 backdrop-blur-xs transition-opacity group-hover:opacity-100">
                    <ZoomIn className="h-3.5 w-3.5" />
                  </span>
                </button>
                <div className="flex items-center justify-between gap-2 px-3 py-2.5 text-[11px]">
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <p className="truncate font-medium text-ink" title={shot.name}>{shot.name}</p>
                      {shot.category && <Badge size="sm" tone="neutral" className="shrink-0 text-[10px]">{shot.category}</Badge>}
                    </div>
                    <p className="mt-0.5 font-mono text-[10px] text-ink-muted tnum">
                      {formatBytes(shot.size_bytes)} · {formatDateTime(shot.received_at)}
                    </p>
                  </div>
                  <div className="flex items-center gap-0.5">
                    {onTogglePin && (
                      <Button
                        size="iconSm"
                        variant="ghost"
                        title={shot.pinned ? t('beacon.evidence.unpin') : t('beacon.evidence.pin')}
                        aria-label={shot.pinned ? t('beacon.evidence.unpin') : t('beacon.evidence.pin')}
                        onClick={() => onTogglePin(shot)}
                      >
                        <Pin className={shot.pinned ? 'h-3.5 w-3.5 fill-current text-brand' : 'h-3.5 w-3.5'} />
                      </Button>
                    )}
                    <Button size="iconSm" variant="ghost" asChild>
                      <a
                        href={evidenceUrl(shot.id)}
                        download={shot.name}
                        title={t('beacon.lightbox.download')}
                        aria-label={t('beacon.lightbox.download')}
                      >
                        <Download className="h-3.5 w-3.5" />
                      </a>
                    </Button>
                  </div>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {otherFiles.length > 0 && (
        <div className="space-y-2.5">
          <h4 className="flex items-center gap-1.5 text-xs font-semibold text-ink">
            <FileArchive className="h-3.5 w-3.5 text-brand" aria-hidden />
            {t('beacon.evidence.files', { count: otherFiles.length })}
          </h4>
          <div className="space-y-2">
            {otherFiles.map(ev => (
              <div key={ev.id} className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border bg-surface px-3.5 py-2.5 text-xs shadow-xs">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge size="sm" tone="neutral">{ev.category}</Badge>
                    <span className="font-medium text-ink">{ev.name}</span>
                    {ev.content_type && ev.content_type !== 'application/octet-stream' && (
                      <span className="font-mono text-[10px] text-ink-muted">{ev.content_type}</span>
                    )}
                    <span className="font-mono text-[11px] text-ink-muted tnum">· {formatBytes(ev.size_bytes)} · {formatDateTime(ev.received_at)}</span>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 font-mono text-[10px] text-ink-muted">
                    {ev.sha256 && (
                      <span className="inline-flex items-center gap-1">
                        SHA-256: {ev.sha256.slice(0, 24)}… <CopyButton text={ev.sha256} className="h-4 w-4" />
                      </span>
                    )}
                    {ev.payload_id && (
                      <span className="inline-flex items-center gap-1" title={ev.payload_id}>
                        {t('beacon.hostsPayloadId')}: {ev.payload_id.slice(0, 12)}… <CopyButton text={ev.payload_id} className="h-4 w-4" />
                      </span>
                    )}
                  </div>
                </div>
                <div className="flex items-center gap-1">
                  {onTogglePin && (
                    <Button
                      size="xs"
                      variant="secondary"
                      aria-label={ev.pinned ? t('beacon.evidence.unpin') : t('beacon.evidence.pin')}
                      onClick={() => onTogglePin(ev)}
                    >
                      <Pin className={ev.pinned ? 'h-3 w-3 fill-current text-brand' : 'h-3 w-3'} />
                      {ev.pinned ? t('beacon.evidence.pinned') : t('beacon.evidence.pin')}
                    </Button>
                  )}
                  <Button size="xs" variant="secondary" asChild>
                    <a href={evidenceUrl(ev.id)} target="_blank" rel="noreferrer">
                      <Download className="h-3.5 w-3.5" />{t('beacon.evidence.download')}
                    </a>
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Lightbox Modal */}
      <Modal
        open={activeShot !== null}
        onOpenChange={open => { if (!open) setLightboxIdx(null); }}
        size="xl"
        expandable
        title={activeShot && lightboxIdx !== null
          ? `${t('beacon.lightbox.title', { index: lightboxIdx + 1, total: screenshots.length })} · ${activeShot.name}`
          : ''}
        description={screenshots.length > 1 ? t('beacon.lightbox.keyHint') : undefined}
        footer={activeShot && (
          <div className="flex w-full flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex flex-wrap items-center gap-2 text-ink-muted">
              {activeShot.category && <Badge size="sm" tone="neutral">{activeShot.category}</Badge>}
              {activeShot.content_type && <span className="font-mono">{activeShot.content_type}</span>}
              <span className="font-mono tnum">{formatBytes(activeShot.size_bytes)} · {formatDateTime(activeShot.received_at, true)}</span>
              {activeShot.payload_id && (
                <span className="inline-flex items-center gap-1 font-mono" title={activeShot.payload_id}>
                  {t('beacon.hostsPayloadId')}: {activeShot.payload_id.slice(0, 12)}… <CopyButton text={activeShot.payload_id} className="h-4 w-4" />
                </span>
              )}
              {activeShot.sha256 && (
                <span className="inline-flex items-center gap-1 font-mono">
                  SHA-256: {activeShot.sha256.slice(0, 16)}… <CopyButton text={activeShot.sha256} className="h-4 w-4" />
                </span>
              )}
            </div>
            <div className="flex items-center gap-2">
              {screenshots.length > 1 && (
                <>
                  <Button size="sm" variant="secondary" onClick={() => setLightboxIdx(i => (i === null ? null : (i - 1 + screenshots.length) % screenshots.length))}>
                    <ChevronLeft className="h-4 w-4" />{t('beacon.lightbox.prev')}
                  </Button>
                  <Button size="sm" variant="secondary" onClick={() => setLightboxIdx(i => (i === null ? null : (i + 1) % screenshots.length))}>
                    {t('beacon.lightbox.next')}<ChevronRight className="h-4 w-4" />
                  </Button>
                </>
              )}
              <Button size="sm" variant="primary" asChild>
                <a href={evidenceUrl(activeShot.id)} download={activeShot.name}>
                  <Download className="h-3.5 w-3.5" />{t('beacon.lightbox.download')}
                </a>
              </Button>
            </div>
          </div>
        )}
      >
        {activeShot && (
          <div className="flex max-h-[70vh] items-center justify-center overflow-auto rounded-xl bg-neutral-950 p-2">
            <img
              src={evidenceUrl(activeShot.id)}
              alt={activeShot.name}
              className="max-h-[66vh] max-w-full rounded object-contain"
            />
          </div>
        )}
      </Modal>
    </div>
  );
}
