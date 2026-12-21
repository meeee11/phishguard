import type { Dispatch, SetStateAction } from 'react';
import type { PDFDocSpec } from '@/api/content';
import { Button, Field, Input, Switch, Textarea } from '@/design-system';
import { useT } from '@/i18n';
import { cn } from '@/lib/cn';
import { getPdfPresets, PDF_THEMES, TEXT_VARS } from './dynamicAttachmentPresets';

export interface DynamicPdfFormProps {
  isEditing: boolean;
  name: string;
  onNameChange: (name: string) => void;
  pdfSpec: PDFDocSpec;
  setPdfSpec: Dispatch<SetStateAction<PDFDocSpec>>;
}

export function DynamicPdfForm({
  isEditing, name, onNameChange, pdfSpec, setPdfSpec,
}: DynamicPdfFormProps) {
  const { t, locale } = useT();
  const pdfPresets = getPdfPresets(locale);

  return (
    <div className="space-y-4">
      {!isEditing && (
        <div className="rounded-lg border border-border bg-surface-muted/45 p-3">
          <div className="mb-2 text-[11px] font-medium text-ink-muted">{t('attachments.modal.presets')}</div>
          <div className="flex flex-wrap gap-1.5">
            {pdfPresets.map(p => (
              <Button
                key={p.key}
                type="button"
                size="xs"
                variant={name === p.filename && pdfSpec.theme === p.spec.theme ? 'primary' : 'secondary'}
                onClick={() => { onNameChange(p.filename); setPdfSpec({ ...p.spec }); }}
              >
                {t(p.key)}
              </Button>
            ))}
          </div>
        </div>
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('attachments.modal.filename')} hint={t('attachments.modal.filenameHint')} required>
          <Input value={name} onChange={e => onNameChange(e.target.value)} placeholder="notice.pdf" />
        </Field>
        <Field label={t('attachments.pdf.docNo')}>
          <Input value={pdfSpec.doc_no} onChange={e => setPdfSpec(s => ({ ...s, doc_no: e.target.value }))} placeholder="HR-2026-042" />
        </Field>
      </div>

      <div>
        <div className="mb-2 text-xs font-medium text-ink-secondary">{t('attachments.pdf.theme')}</div>
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
          {PDF_THEMES.map(th => {
            const active = pdfSpec.theme === th.id;
            return (
              <button
                key={th.id}
                type="button"
                onClick={() => setPdfSpec(s => ({ ...s, theme: th.id }))}
                className={cn(
                  'flex items-center gap-2 rounded-lg border px-3 py-2 text-left text-xs font-medium transition-all',
                  active ? `${th.ring} text-ink shadow-xs` : 'border-border bg-surface text-ink-secondary hover:bg-surface-hover',
                )}
              >
                <span className={cn('h-3 w-3 shrink-0 rounded-full', th.swatch)} />
                <span className="truncate">{t(th.labelKey)}</span>
              </button>
            );
          })}
        </div>
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('attachments.pdf.headerOrg')}>
          <Input value={pdfSpec.header_org} onChange={e => setPdfSpec(s => ({ ...s, header_org: e.target.value }))} />
        </Field>
        <Field label={t('attachments.pdf.greeting')}>
          <Input value={pdfSpec.greeting} onChange={e => setPdfSpec(s => ({ ...s, greeting: e.target.value }))} />
        </Field>
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('attachments.pdf.title')} required>
          <Input value={pdfSpec.title} onChange={e => setPdfSpec(s => ({ ...s, title: e.target.value }))} />
        </Field>
        <Field label={t('attachments.pdf.subtitle')}>
          <Input value={pdfSpec.subtitle} onChange={e => setPdfSpec(s => ({ ...s, subtitle: e.target.value }))} />
        </Field>
      </div>

      <Field label={t('attachments.pdf.body')} required>
        <Textarea
          rows={4}
          value={pdfSpec.body}
          onChange={e => setPdfSpec(s => ({ ...s, body: e.target.value }))}
        />
        <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-muted">
          <span>{t('attachments.modal.varsHint')}</span>
          {TEXT_VARS.map(v => (
            <button
              key={v}
              type="button"
              onClick={() => setPdfSpec(s => ({ ...s, body: `${s.body}${s.body && !s.body.endsWith(' ') ? ' ' : ''}${v}` }))}
              className="rounded border border-border bg-surface-muted px-1.5 py-0.5 font-mono text-[11px] text-ink-secondary hover:border-brand hover:text-brand-ink"
            >
              {v}
            </button>
          ))}
        </div>
      </Field>

      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('attachments.pdf.buttonLabel')}>
          <Input value={pdfSpec.button_label} onChange={e => setPdfSpec(s => ({ ...s, button_label: e.target.value }))} />
        </Field>
        <Field label={t('attachments.pdf.footerNote')}>
          <Input value={pdfSpec.footer_note} onChange={e => setPdfSpec(s => ({ ...s, footer_note: e.target.value }))} />
        </Field>
      </div>

      <div className="grid gap-3 rounded-lg border border-border bg-surface-muted/35 p-3.5 sm:grid-cols-2">
        <Switch
          checked={pdfSpec.show_url_text}
          onCheckedChange={checked => setPdfSpec(s => ({ ...s, show_url_text: checked }))}
          label={t('attachments.pdf.showUrlText')}
        />
        <Switch
          checked={pdfSpec.include_qr}
          onCheckedChange={checked => setPdfSpec(s => ({ ...s, include_qr: checked }))}
          label={t('attachments.pdf.includeQr')}
        />
        {pdfSpec.include_qr && (
          <div className="sm:col-span-2">
            <Field label={t('attachments.pdf.qrCaption')}>
              <Input value={pdfSpec.qr_caption} onChange={e => setPdfSpec(s => ({ ...s, qr_caption: e.target.value }))} />
            </Field>
          </div>
        )}
      </div>
    </div>
  );
}
