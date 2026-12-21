import { useCallback, useEffect, useRef, useState } from 'react';
import { Calendar, Copy, Download, Link2, QrCode, RefreshCw } from 'lucide-react';
import { toast } from 'sonner';
import {
  fetchAttachmentBlob, parseAttachmentSpec, previewAttachmentBlob, type DocxTemplateSpec,
} from '@/api/content';
import { getErrorMessage, triggerBlobDownload } from '@/api/client';
import type { Attachment } from '@/api/generated';
import { Alert, Badge, Button, Input, Modal, Spinner } from '@/design-system';
import { useT } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { formatBytes } from '@/lib/format';
import { isDynamicAttachmentKind, isPdfAttachment, isVirtualAttachmentKind } from './dynamicAttachmentPresets';

function parseICSPreviewFields(raw: string): { summary?: string; location?: string; dtstart?: string; organizer?: string } {
  const unfolded = raw.replace(/\r\n[ \t]/g, '');
  const pick = (prefix: string) => {
    const line = unfolded.split(/\r?\n/).find(l => l.startsWith(prefix));
    if (!line) return undefined;
    const idx = line.indexOf(':');
    return idx >= 0 ? line.slice(idx + 1).trim() : undefined;
  };
  return {
    summary: pick('SUMMARY'),
    location: pick('LOCATION'),
    dtstart: pick('DTSTART'),
    organizer: pick('ORGANIZER'),
  };
}

export interface AttachmentPreviewModalProps {
  item: Attachment | null;
  typeBadgeLabel: string;
  onClose: () => void;
  onDownloadStatic: (item: Attachment) => void;
}

export function AttachmentPreviewModal({
  item, typeBadgeLabel, onClose, onDownloadStatic,
}: AttachmentPreviewModalProps) {
  const { t } = useT();
  const [sampleName, setSampleName] = useState(() => t('attachments.preview.defaultSampleName'));
  const [sampleOrg, setSampleOrg] = useState(() => t('attachments.preview.defaultSampleOrg'));
  const [downloadingSample, setDownloadingSample] = useState(false);
  const [preview, setPreview] = useState<{
    url: string | null; text: string | null; loading: boolean; error: string | null;
  }>({ url: null, text: null, loading: false, error: null });

  const previewUrlRef = useRef<string | null>(null);
  const previewSeqRef = useRef(0);

  const loadPreview = useCallback(async (target: Attachment, dispName: string, org: string) => {
    const seq = ++previewSeqRef.current;
    if (previewUrlRef.current) {
      URL.revokeObjectURL(previewUrlRef.current);
      previewUrlRef.current = null;
    }
    if (target.kind === 'docx_template') {
      setPreview({ url: null, text: null, loading: false, error: null });
      return;
    }
    setPreview({ url: null, text: null, loading: true, error: null });
    try {
      if (target.kind === 'ics_invite') {
        const res = await previewAttachmentBlob(target.id, { display_name: dispName, org_name: org });
        const text = await res.blob.text();
        if (seq !== previewSeqRef.current) return;
        setPreview({ url: null, text, loading: false, error: null });
      } else if (target.kind === 'pdf_doc') {
        const res = await previewAttachmentBlob(target.id, { display_name: dispName, org_name: org });
        if (seq !== previewSeqRef.current) return;
        const pdfBlob = res.blob.type === 'application/pdf' ? res.blob : new Blob([res.blob], { type: 'application/pdf' });
        const url = URL.createObjectURL(pdfBlob);
        previewUrlRef.current = url;
        setPreview({ url, text: null, loading: false, error: null });
      } else {
        const blob = await fetchAttachmentBlob(target.id);
        if (seq !== previewSeqRef.current) return;
        const typedBlob = isPdfAttachment(target) && blob.type !== 'application/pdf' ? new Blob([blob], { type: 'application/pdf' }) : blob;
        const url = URL.createObjectURL(typedBlob);
        previewUrlRef.current = url;
        setPreview({ url, text: null, loading: false, error: null });
      }
    } catch (err) {
      if (seq !== previewSeqRef.current) return;
      setPreview({ url: null, text: null, loading: false, error: getErrorMessage(err) });
    }
  }, []);

  useEffect(() => {
    if (!item) {
      previewSeqRef.current += 1;
      if (previewUrlRef.current) {
        URL.revokeObjectURL(previewUrlRef.current);
        previewUrlRef.current = null;
      }
      setPreview({ url: null, text: null, loading: false, error: null });
      return;
    }
    void loadPreview(item, sampleName, sampleOrg);
    return () => {
      previewSeqRef.current += 1;
      if (previewUrlRef.current) {
        URL.revokeObjectURL(previewUrlRef.current);
        previewUrlRef.current = null;
      }
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [item]);

  const handleDownloadSample = async (a: Attachment) => {
    setDownloadingSample(true);
    try {
      const res = await previewAttachmentBlob(a.id, { display_name: sampleName, org_name: sampleOrg }, true);
      triggerBlobDownload(res.blob, res.filename || a.name);
    } catch (err) {
      toast.error(getErrorMessage(err));
    } finally {
      setDownloadingSample(false);
    }
  };

  const previewDocxSpec = item?.kind === 'docx_template' ? parseAttachmentSpec<DocxTemplateSpec>(item.spec_json) : null;
  const previewIcsFields = preview.text ? parseICSPreviewFields(preview.text) : null;

  return (
    <Modal
      open={item !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={item?.name ?? t('common.preview')}
      description={item
        ? isVirtualAttachmentKind(item.kind)
          ? `${typeBadgeLabel} · ${t('attachments.dynamicOnDemand')}`
          : `${item.content_type} · ${formatBytes(item.size_bytes)}`
        : undefined}
      size="xl"
      expandable
      footer={
        <>
          <Button variant="secondary" size="sm" onClick={onClose}>{t('common.close')}</Button>
          {item && isDynamicAttachmentKind(item.kind) ? (
            <Button variant="primary" size="sm" loading={downloadingSample} onClick={() => void handleDownloadSample(item)}>
              <Download className="h-3.5 w-3.5" />
              {t('attachments.preview.downloadSample')}
            </Button>
          ) : item ? (
            <Button variant="primary" size="sm" onClick={() => onDownloadStatic(item)}>
              <Download className="h-3.5 w-3.5" />
              {t('common.download')}
            </Button>
          ) : null}
        </>
      }
    >
      <div className="space-y-3">
        {item && isDynamicAttachmentKind(item.kind) && (
          <div className="flex flex-wrap items-end gap-2.5 rounded-lg border border-border bg-surface-muted/45 p-3">
            <div className="min-w-[140px] flex-1">
              <label className="mb-1 block text-[11px] font-medium text-ink-muted">{t('attachments.preview.sampleName')}</label>
              <Input value={sampleName} onChange={e => setSampleName(e.target.value)} />
            </div>
            <div className="min-w-[180px] flex-1">
              <label className="mb-1 block text-[11px] font-medium text-ink-muted">{t('attachments.preview.sampleOrg')}</label>
              <Input value={sampleOrg} onChange={e => setSampleOrg(e.target.value)} />
            </div>
            {item.kind !== 'docx_template' && (
              <Button size="sm" variant="secondary" loading={preview.loading} onClick={() => void loadPreview(item, sampleName, sampleOrg)}>
                <RefreshCw className="h-3.5 w-3.5" />
                {t('attachments.preview.rerender')}
              </Button>
            )}
          </div>
        )}

        {item?.kind === 'pdf_doc' && (
          <Alert tone="info">{t('attachments.preview.pdfHint')}</Alert>
        )}

        {item?.kind === 'docx_template' ? (
          <div className="space-y-3 rounded-xl border border-border bg-surface-muted/35 p-5">
            <div className="flex flex-wrap items-center gap-2">
              {previewDocxSpec?.has_click_link && (
                <Badge size="sm" tone="brand">
                  <Link2 className="h-3 w-3" />
                  {t('attachments.tag.clickLink')}
                </Badge>
              )}
              {previewDocxSpec?.has_qr_slot && (
                <Badge size="sm" tone="info">
                  <QrCode className="h-3 w-3" />
                  {t('attachments.tag.qrSlot')}
                </Badge>
              )}
              {(previewDocxSpec?.detected_vars ?? []).map(v => (
                <Badge key={v} size="sm" tone="neutral" className="font-mono">{`{{.${v}}}`}</Badge>
              ))}
            </div>
            <p className="text-xs leading-relaxed text-ink-secondary">{t('attachments.preview.docxInfo')}</p>
          </div>
        ) : (
          <div className="flex min-h-[280px] flex-col items-center justify-center rounded-xl border border-border bg-surface-muted/40 p-3">
            {preview.loading ? (
              <Spinner size={24} />
            ) : preview.error ? (
              <Alert tone="danger" title={t('common.loadFailed')}>{preview.error}</Alert>
            ) : item?.kind === 'ics_invite' && preview.text ? (
              <div className="w-full space-y-3">
                {previewIcsFields && (
                  <div className="rounded-lg border border-border bg-surface p-3.5 text-xs">
                    <div className="flex items-center gap-2 font-semibold text-ink">
                      <Calendar className="h-4 w-4 text-info-ink" />
                      <span>{previewIcsFields.summary || item.name}</span>
                    </div>
                    <div className="mt-2 grid gap-1.5 text-ink-secondary sm:grid-cols-2">
                      {previewIcsFields.dtstart && <div><span className="text-ink-muted">{t('attachments.preview.icsStart')}: </span><span className="font-mono">{previewIcsFields.dtstart}</span></div>}
                      {previewIcsFields.organizer && <div className="truncate"><span className="text-ink-muted">{t('attachments.preview.icsOrganizer')}: </span><span className="font-mono">{previewIcsFields.organizer}</span></div>}
                      {previewIcsFields.location && <div className="truncate sm:col-span-2"><span className="text-ink-muted">{t('attachments.preview.icsLocation')}: </span><span className="font-mono text-brand-ink">{previewIcsFields.location}</span></div>}
                    </div>
                  </div>
                )}
                <div className="overflow-hidden rounded-lg border border-border bg-surface">
                  <div className="flex items-center justify-between border-b border-border px-3 py-1.5 text-[11px] font-medium text-ink-muted">
                    <span>{t('attachments.preview.icsRawTitle')}</span>
                    <Button
                      size="xs"
                      variant="ghost"
                      onClick={() => void copyToClipboard(preview.text ?? '').then(ok => (ok ? toast.success(t('common.copied')) : toast.error(t('common.copyFailed'))))}
                    >
                      <Copy className="h-3 w-3" />
                      {t('common.copy')}
                    </Button>
                  </div>
                  <pre className="max-h-[45vh] overflow-auto p-3 font-mono text-[11px] leading-relaxed text-ink-secondary">
                    {preview.text}
                  </pre>
                </div>
              </div>
            ) : item && isPdfAttachment(item) && preview.url ? (
              <iframe
                src={preview.url}
                title={item.name}
                referrerPolicy="no-referrer"
                className="h-[64vh] w-full rounded-lg border border-border bg-white"
              />
            ) : preview.url ? (
              <img src={preview.url} alt={item?.name ?? ''} referrerPolicy="no-referrer" className="max-h-[60vh] max-w-full rounded-lg border border-border object-contain shadow-xs" />
            ) : null}
          </div>
        )}
      </div>
    </Modal>
  );
}
