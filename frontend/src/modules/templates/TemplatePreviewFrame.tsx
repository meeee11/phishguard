import { memo, useId } from 'react';
import { ShieldCheck } from 'lucide-react';
import { useT } from '@/i18n';

// Keep resource restrictions local to the preview. Never write the policy into a template.
export const PREVIEW_CSP_POLICY = `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">`;

export const TemplatePreviewFrame = memo(function TemplatePreviewFrame({ srcDoc, className }: { srcDoc: string; className: string }) {
  const { t } = useT();
  const notice = useId();
  return (
    <div className="flex w-full min-w-0 flex-col items-center gap-2">
      <p id={notice} className="flex w-full items-start gap-1.5 text-xs leading-relaxed text-ink-secondary">
        <ShieldCheck className="mt-0.5 size-3.5 shrink-0 text-brand-ink" aria-hidden />
        {t('templates.previewProtection')}
      </p>
      <iframe
        title={t('templates.previewFrameTitle')}
        aria-describedby={notice}
        sandbox=""
        referrerPolicy="no-referrer"
        srcDoc={PREVIEW_CSP_POLICY + srcDoc}
        className={className}
      />
    </div>
  );
});
