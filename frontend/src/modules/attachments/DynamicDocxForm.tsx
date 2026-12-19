import { useRef } from 'react';
import { CheckCircle2, FileCode2, Info, Link2, QrCode, Upload } from 'lucide-react';
import type { DocxTemplateSpec } from '@/api/content';
import { Badge, Button, Field, Input, Switch } from '@/design-system';
import { useT } from '@/i18n';

export interface DynamicDocxFormProps {
  isEditing: boolean;
  saving: boolean;
  name: string;
  onNameChange: (name: string) => void;
  docxDynamicEnabled: boolean;
  onDocxDynamicEnabledChange: (enabled: boolean) => void;
  editingDocxSpec: DocxTemplateSpec | null;
  onUploadDocx: (file: File) => void;
}

export function DynamicDocxForm({
  isEditing, saving, name, onNameChange, docxDynamicEnabled,
  onDocxDynamicEnabledChange, editingDocxSpec, onUploadDocx,
}: DynamicDocxFormProps) {
  const { t } = useT();
  const docxInputRef = useRef<HTMLInputElement | null>(null);

  return (
    <div className="space-y-4">
      {!isEditing ? (
        <>
          <input
            ref={docxInputRef}
            type="file"
            accept=".docx,application/vnd.openxmlformats-officedocument.wordprocessingml.document"
            className="hidden"
            onChange={e => {
              const f = e.target.files?.[0];
              if (f) onUploadDocx(f);
              e.target.value = '';
            }}
          />
          <div
            onClick={() => { if (!saving) docxInputRef.current?.click(); }}
            className="flex cursor-pointer flex-col items-center justify-center rounded-xl border border-dashed border-border-strong bg-canvas/55 px-6 py-10 text-center transition-colors hover:border-brand/60 hover:bg-brand-soft/15"
          >
            <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-xl border border-success-border/70 bg-success-soft text-success-ink">
              <FileCode2 className="h-5 w-5" />
            </div>
            <div className="text-sm font-semibold text-ink">{t('attachments.docx.uploadTitle')}</div>
            <p className="mt-1 max-w-md text-xs text-ink-secondary">{t('attachments.docx.uploadDesc')}</p>
            <Button
              type="button"
              variant="primary"
              size="sm"
              loading={saving}
              className="mt-4"
              onClick={e => { e.stopPropagation(); docxInputRef.current?.click(); }}
            >
              <Upload className="h-3.5 w-3.5" />
              {t('attachments.docx.pickFile')}
            </Button>
          </div>
        </>
      ) : (
        <div className="space-y-4">
          <Field label={t('attachments.modal.filename')} required>
            <Input value={name} onChange={e => onNameChange(e.target.value)} />
          </Field>

          <div className="rounded-lg border border-border bg-surface-muted/40 p-3.5">
            <Switch
              checked={docxDynamicEnabled}
              onCheckedChange={onDocxDynamicEnabledChange}
              label={t('attachments.docx.enableDynamic')}
            />
            <p className="mt-1.5 pl-[46px] text-xs text-ink-muted">{t('attachments.docx.enableDynamicHint')}</p>
          </div>

          {editingDocxSpec && (
            <div className="rounded-lg border border-border bg-surface p-3.5">
              <div className="mb-2 text-xs font-semibold text-ink">{t('attachments.docx.detectedTitle')}</div>
              <div className="flex flex-wrap gap-1.5">
                {editingDocxSpec.has_click_link && (
                  <Badge size="sm" tone="brand">
                    <Link2 className="h-3 w-3" />
                    {t('attachments.tag.clickLink')}
                  </Badge>
                )}
                {editingDocxSpec.has_qr_slot && (
                  <Badge size="sm" tone="info">
                    <QrCode className="h-3 w-3" />
                    {t('attachments.tag.qrSlot')}
                  </Badge>
                )}
                {(editingDocxSpec.detected_vars ?? []).map(v => (
                  <Badge key={v} size="sm" tone="neutral" className="font-mono">
                    {`{{.${v}}}`}
                  </Badge>
                ))}
                {!editingDocxSpec.has_click_link && !editingDocxSpec.has_qr_slot && !(editingDocxSpec.detected_vars?.length) && (
                  <span className="text-xs text-ink-muted">{t('attachments.docx.noVars')}</span>
                )}
              </div>
            </div>
          )}
        </div>
      )}

      <div className="rounded-lg border border-border bg-surface-muted/40 p-3.5 text-xs leading-relaxed text-ink-secondary">
        <div className="mb-1.5 flex items-center gap-1.5 font-semibold text-ink">
          <Info className="h-3.5 w-3.5 text-brand" />
          {t('attachments.docx.guideTitle')}
        </div>
        <ul className="space-y-1.5 pl-1">
          <li className="flex items-start gap-1.5">
            <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success-ink" />
            <span>{t('attachments.docx.guideText')}</span>
          </li>
          <li className="flex items-start gap-1.5">
            <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success-ink" />
            <span>{t('attachments.docx.guideLink')}</span>
          </li>
          <li className="flex items-start gap-1.5">
            <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success-ink" />
            <span>{t('attachments.docx.guideQr')}</span>
          </li>
        </ul>
      </div>
    </div>
  );
}
