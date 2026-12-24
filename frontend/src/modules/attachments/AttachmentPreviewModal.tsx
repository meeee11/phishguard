import { useCallback, useEffect, useRef, useState } from 'react';
import { ChevronLeft, ChevronRight, Download, Maximize2, ZoomIn, ZoomOut } from 'lucide-react';
import { fetchAttachmentBlob } from '@/api/content';
import { getErrorMessage } from '@/api/client';
import type { Attachment } from '@/api/generated';
import { Alert, Button, CopyButton, Modal, Spinner } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { formatBytes } from '@/lib/format';
import { isImageAttachment, isPdfAttachment, isTextPreviewableAttachment } from './attachmentUtils';

const MAX_TEXT_PREVIEW_BYTES = 256 * 1024;
const ZOOM_MIN = 50;
const ZOOM_MAX = 300;
const ZOOM_STEP = 25;

async function readBlobText(blob: Blob): Promise<string> {
  if (typeof blob.text === 'function') return blob.text();
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '');
    reader.onerror = () => reject(reader.error ?? new Error('Failed to read blob'));
    reader.readAsText(blob);
  });
}

export interface AttachmentPreviewModalProps {
  item: Attachment | null;
  onClose: () => void;
  onDownload: (item: Attachment) => void;
  onPrev?: () => void;
  onNext?: () => void;
  positionLabel?: string;
}

export function AttachmentPreviewModal({
  item, onClose, onDownload, onPrev, onNext, positionLabel,
}: AttachmentPreviewModalProps) {
  const { t } = useT();
  const [preview, setPreview] = useState<{
    url: string | null; text: string | null; truncated: boolean; loading: boolean; error: string | null;
  }>({ url: null, text: null, truncated: false, loading: false, error: null });
  const [zoom, setZoom] = useState<number | null>(null);

  const previewUrlRef = useRef<string | null>(null);
  const previewSeqRef = useRef(0);

  const loadPreview = useCallback(async (target: Attachment) => {
    const seq = ++previewSeqRef.current;
    if (previewUrlRef.current) {
      URL.revokeObjectURL(previewUrlRef.current);
      previewUrlRef.current = null;
    }
    setZoom(null);
    setPreview({ url: null, text: null, truncated: false, loading: true, error: null });
    try {
      const blob = await fetchAttachmentBlob(target.id);
      if (seq !== previewSeqRef.current) return;
      if (isTextPreviewableAttachment(target)) {
        const truncated = blob.size > MAX_TEXT_PREVIEW_BYTES;
        const slice = truncated ? blob.slice(0, MAX_TEXT_PREVIEW_BYTES) : blob;
        const text = await readBlobText(slice);
        if (seq !== previewSeqRef.current) return;
        setPreview({ url: null, text, truncated, loading: false, error: null });
        return;
      }
      const typedBlob = isPdfAttachment(target) && blob.type !== 'application/pdf'
        ? new Blob([blob], { type: 'application/pdf' })
        : blob;
      const url = URL.createObjectURL(typedBlob);
      previewUrlRef.current = url;
      setPreview({ url, text: null, truncated: false, loading: false, error: null });
    } catch (err) {
      if (seq !== previewSeqRef.current) return;
      setPreview({ url: null, text: null, truncated: false, loading: false, error: getErrorMessage(err) });
    }
  }, []);

  useEffect(() => {
    if (!item) {
      previewSeqRef.current += 1;
      if (previewUrlRef.current) {
        URL.revokeObjectURL(previewUrlRef.current);
        previewUrlRef.current = null;
      }
      setZoom(null);
      setPreview({ url: null, text: null, truncated: false, loading: false, error: null });
      return;
    }
    void loadPreview(item);
    return () => {
      previewSeqRef.current += 1;
      if (previewUrlRef.current) {
        URL.revokeObjectURL(previewUrlRef.current);
        previewUrlRef.current = null;
      }
    };
  }, [item, loadPreview]);

  useEffect(() => {
    if (!item || (!onPrev && !onNext)) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (target && (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT' || target.isContentEditable)) return;
      if (e.key === 'ArrowLeft' && onPrev) {
        e.preventDefault();
        onPrev();
      } else if (e.key === 'ArrowRight' && onNext) {
        e.preventDefault();
        onNext();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [item, onPrev, onNext]);

  const isImg = Boolean(item && isImageAttachment(item) && preview.url);
  const isPdf = Boolean(item && isPdfAttachment(item) && preview.url);
  const isText = Boolean(item && isTextPreviewableAttachment(item) && preview.text !== null);
  const hasNav = Boolean(onPrev || onNext || positionLabel);

  const zoomOut = () => setZoom(z => Math.max(ZOOM_MIN, (z ?? 100) - ZOOM_STEP));
  const zoomIn = () => setZoom(z => Math.min(ZOOM_MAX, (z ?? 100) + ZOOM_STEP));
  const toggleImageZoom = () => setZoom(z => (z === null ? 150 : null));

  return (
    <Modal
      open={item !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={item?.name ?? t('common.preview')}
      description={item ? `${item.content_type} · ${formatBytes(item.size_bytes)}` : undefined}
      size="xl"
      expandable
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5">
            {hasNav && (
              <>
                <Button size="xs" variant="secondary" disabled={!onPrev} onClick={onPrev} title={t('attachments.prevFile')} aria-label={t('attachments.prevFile')}>
                  <ChevronLeft className="h-3.5 w-3.5" />{t('attachments.prevFile')}
                </Button>
                {positionLabel && <span className="px-1.5 font-mono text-xs text-ink-muted tnum">{positionLabel}</span>}
                <Button size="xs" variant="secondary" disabled={!onNext} onClick={onNext} title={t('attachments.nextFile')} aria-label={t('attachments.nextFile')}>
                  {t('attachments.nextFile')}<ChevronRight className="h-3.5 w-3.5" />
                </Button>
              </>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button variant="secondary" size="sm" onClick={onClose}>{t('common.close')}</Button>
            {item && (
              <Button variant="primary" size="sm" onClick={() => onDownload(item)}>
                <Download className="h-3.5 w-3.5" />
                {t('common.download')}
              </Button>
            )}
          </div>
        </div>
      }
    >
      <div className="space-y-2.5">
        {isImg && (
          <div className="flex flex-wrap items-center justify-end gap-1.5">
            <Button size="xs" variant="secondary" disabled={zoom !== null && zoom <= ZOOM_MIN} onClick={zoomOut} title={t('attachments.zoomOut')} aria-label={t('attachments.zoomOut')}>
              <ZoomOut className="h-3.5 w-3.5" />
            </Button>
            <Button size="xs" variant={zoom === 100 ? 'primary' : 'secondary'} onClick={() => setZoom(100)} className="min-w-[54px] font-mono tnum">
              {zoom !== null ? `${zoom}%` : '100%'}
            </Button>
            <Button size="xs" variant="secondary" disabled={zoom !== null && zoom >= ZOOM_MAX} onClick={zoomIn} title={t('attachments.zoomIn')} aria-label={t('attachments.zoomIn')}>
              <ZoomIn className="h-3.5 w-3.5" />
            </Button>
            <Button size="xs" variant={zoom === null ? 'primary' : 'secondary'} onClick={() => setZoom(null)}>
              <Maximize2 className="h-3 w-3" />{t('attachments.zoomReset')}
            </Button>
          </div>
        )}

        {isText && (
          <div className="flex flex-wrap items-center justify-between gap-2">
            {preview.truncated ? (
              <span className="text-xs text-warning-ink">{t('attachments.previewTruncated', { kb: Math.round(MAX_TEXT_PREVIEW_BYTES / 1024) })}</span>
            ) : <span />}
            <CopyButton text={preview.text ?? ''} label={t('common.copy')} variant="secondary" size="xs" />
          </div>
        )}

        <div className="flex min-h-[280px] flex-col items-center justify-center rounded-xl border border-border bg-surface-muted/40 p-3">
          {preview.loading ? (
            <Spinner size={24} />
          ) : preview.error ? (
            <Alert tone="danger" title={t('common.loadFailed')}>{preview.error}</Alert>
          ) : isPdf && preview.url ? (
            <iframe
              src={preview.url}
              title={item!.name}
              referrerPolicy="no-referrer"
              className="h-[64vh] w-full rounded-lg border border-border bg-white group-data-[expanded=true]/modal:h-[calc(94dvh-210px)]"
            />
          ) : isText ? (
            <pre className="h-[64vh] w-full overflow-auto overscroll-contain rounded-lg border border-border bg-surface p-4 font-mono text-xs leading-relaxed text-ink whitespace-pre-wrap break-words group-data-[expanded=true]/modal:h-[calc(94dvh-210px)]">
              {preview.text ? preview.text : <span className="text-ink-muted">{t('attachments.previewTextEmpty')}</span>}
            </pre>
          ) : preview.url ? (
            <div className={cn(
              'flex w-full justify-center overflow-auto overscroll-contain',
              zoom !== null && 'max-h-[60vh] items-start group-data-[expanded=true]/modal:max-h-[calc(94dvh-240px)]',
            )}>
              <img
                src={preview.url}
                alt={item?.name ?? ''}
                referrerPolicy="no-referrer"
                onClick={toggleImageZoom}
                style={zoom !== null ? { width: `${zoom}%`, maxWidth: 'none' } : undefined}
                className={cn(
                  'rounded-lg border border-border shadow-xs transition-all',
                  zoom === null
                    ? 'max-h-[60vh] max-w-full cursor-zoom-in object-contain group-data-[expanded=true]/modal:max-h-[calc(94dvh-240px)]'
                    : 'h-auto cursor-zoom-out',
                )}
              />
            </div>
          ) : null}
        </div>
      </div>
    </Modal>
  );
}
