import { memo, type CSSProperties } from 'react';

// Keep resource restrictions local to the preview. Never write the policy into a template.
export const PREVIEW_CSP_POLICY = `<!doctype html><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">`;

export interface SandboxedHtmlFrameProps {
  title: string;
  srcDoc: string;
  /** Optional raw HTML prepended right after the CSP meta tag (e.g. thumbnail reset CSS). */
  prefixHtml?: string;
  className?: string;
  style?: CSSProperties;
  tabIndex?: number;
  'aria-describedby'?: string;
}

export const SandboxedHtmlFrame = memo(function SandboxedHtmlFrame({
  title,
  srcDoc,
  prefixHtml = '',
  className,
  style,
  tabIndex,
  'aria-describedby': ariaDescribedBy,
}: SandboxedHtmlFrameProps) {
  return (
    <iframe
      title={title}
      aria-describedby={ariaDescribedBy}
      sandbox=""
      referrerPolicy="no-referrer"
      tabIndex={tabIndex}
      srcDoc={srcDoc ? PREVIEW_CSP_POLICY + prefixHtml + srcDoc : ''}
      style={style}
      className={className}
    />
  );
});
