import { useCallback, useEffect, useRef, useState } from 'react';
import { Download } from 'lucide-react';
import { fetchAttachmentBlob } from '@/api/content';
import { getErrorMessage } from '@/api/client';
import type { Attachment } from '@/api/generated';
import { Alert, Button, Modal, Spinner } from '@/design-system';
import { useT } from '@/i18n';
import { formatBytes } from '@/lib/format';

const isPdfAttachment = (a: Attachment) =>
  (a.content_type ?? '').toLowerCase().includes('pdf') || a.name.toLowerCase().endsWith('.pdf');

export interface AttachmentPreviewModalProps {
  item: Attachment | null;
  onClose: () => void;
  onDownload: (item: Attachment) => void;
}

export function AttachmentPreviewModal({ item, onClose, onDownload }: AttachmentPreviewModalProps) {
  const { t } = useT();
  const [preview, setPreview] = useState<{
    url: string | null; loading: boolean; error: string | null;
  }>({ url: null, loading: false, error: null });

  const previewUrlRef = useRef<string | null>(null);
  const previewSeqRef = useRef(0);

  const loadPreview = useCallback(async (target: Attachment) => {
    const seq = ++previewSeqRef.current;
    if (previewUrlRef.current) {
      URL.revokeObjectURL(previewUrlRef.current);
      previewUrlRef.current = null;
    }
    setPreview({ url: null, loading: true, error: null });
    try {
      const blob = await fetchAttachmentBlob(target.id);
      if (seq !== previewSeqRef.current) return;
      const typedBlob = isPdfAttachment(target) && blob.type !== 'application/pdf'
        ? new Blob([blob], { type: 'application/pdf' })
        : blob;
      const url = URL.createObjectURL(typedBlob);
      previewUrlRef.current = url;
      setPreview({ url, loading: false, error: null });
    } catch (err) {
      if (seq !== previewSeqRef.current) return;
      setPreview({ url: null, loading: false, error: getErrorMessage(err) });
    }
  }, []);

  useEffect(() => {
    if (!item) {
      previewSeqRef.current += 1;
      if (previewUrlRef.current) {
        URL.revokeObjectURL(previewUrlRef.current);
        previewUrlRef.current = null;
      }
      setPreview({ url: null, loading: false, error: null });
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

  return (
    <Modal
      open={item !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={item?.name ?? t('common.preview')}
      description={item ? `${item.content_type} · ${formatBytes(item.size_bytes)}` : undefined}
      size="xl"
      expandable
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={onClose}>{t('common.close')}</Button>
          {item && (
            <Button variant="primary" size="sm" onClick={() => onDownload(item)}>
              <Download className="h-3.5 w-3.5" />
              {t('common.download')}
            </Button>
          )}
        </>
      }
    >
      <div className="flex min-h-[280px] flex-col items-center justify-center rounded-xl border border-border bg-surface-muted/40 p-3">
        {preview.loading ? (
          <Spinner size={24} />
        ) : preview.error ? (
          <Alert tone="danger" title={t('common.loadFailed')}>{preview.error}</Alert>
        ) : item && isPdfAttachment(item) && preview.url ? (
          <iframe
            src={preview.url}
            title={item.name}
            referrerPolicy="no-referrer"
            className="h-[64vh] w-full rounded-lg border border-border bg-white"
          />
        ) : preview.url ? (
          <img
            src={preview.url}
            alt={item?.name ?? ''}
            referrerPolicy="no-referrer"
            className="max-h-[60vh] max-w-full rounded-lg border border-border object-contain shadow-xs"
          />
        ) : null}
      </div>
    </Modal>
  );
}
