import { useEffect, useRef, useState } from 'react';
import { fetchSampleQrBlob } from '@/api/content';

const QR_TAG_RE = /\{\{\.QRCode(?:_[^}]*)?\}\}/g;
const QR_URL_RE = /\{\{\.QRCodeURL(?:_[^}]*)?\}\}/g;
const QR_IN_SRC_RE = /(\bsrc\s*=\s*["'])\{\{\.QRCode(?:URL)?(?:_[^}]*)?\}\}(["'])/gi;
const NAMED_CLICK_RE = /\{\{\.ClickToken_([^}]+)\}\}/g;
const NAMED_CLICK_URL_FMT_RE = /\{\{\.ClickURL_([^:}]+):([^}]+)\}\}/g;
const NAMED_CLICK_URL_RE = /\{\{\.ClickURL_([^:}]+)\}\}/g;
const CLICK_URL_FMT_RE = /\{\{\.ClickURL:([^}]+)\}\}/g;

// Crisp crisp-edges inline SVG placeholder QR (data: URI, 100% CSP img-src data: compliant, zero network calls)
const FALLBACK_QR_SVG =
  `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 29 29" shape-rendering="crispEdges">` +
  `<rect width="29" height="29" fill="white"/>` +
  `<path fill="black" d="M2 2h7v7H2zm1 1v5h5V3zm1 1h3v3H4zm16-2h7v7h-7zm1 1v5h5V3zm1 1h3v3h-3zM2 20h7v7H2zm1 1v5h5v-5zm1 1h3v3H4z` +
  `M11 2h2v2h-2zm4 0h3v1h-3zm-3 3h2v2h-2zm4 1h2v3h-2zm-5 3h3v1h-3zm-9 2h3v2H2zm5 0h2v3H7zm4 0h4v2h-4zm6 0h3v2h-3zm5 0h5v2h-5z` +
  `M2 14h2v3H2zm3 1h3v2H5zm5-1h2v4h-2zm4 1h3v2h-3zm5-1h2v3h-2zm4 0h4v2h-4zM11 19h2v2h-2zm4-1h4v2h-4zm6 1h2v2h-2zm4 0h2v3h-2z` +
  `M11 22h3v2h-3zm5 0h2v5h-2zm3 1h3v2h-3zm5 1h3v3h-3zM11 25h3v2h-3zm9 1h2v1h-2z"/></svg>`;
const FALLBACK_QR_DATA_URL = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(FALLBACK_QR_SVG)}`;

export type TemplateStatus = 'active' | 'draft' | 'archived';

const TRACKING_LINK_RE = /\{\{\s*\.(ClickURL(?:_[A-Za-z0-9_\u4e00-\u9fff]+)?(?::[A-Za-z0-9_.-]+)?|ClickToken(?:_[A-Za-z0-9_\u4e00-\u9fff]+)?|TrackingBaseURL)\s*\}\}/;
const QR_VAR_RE = /\{\{\s*\.QRCode/;

export interface TemplateFeatures {
  hasQr: boolean;
  hasLink: boolean;
  labelCount: number;
  attachCount: number;
  hasPlainText: boolean;
}

export function extractTemplateFeatures(tpl: {
  html_body?: string;
  text_body?: string;
  link_labels?: string;
  attachment_ids?: string[];
}): TemplateFeatures {
  const html = tpl.html_body ?? '';
  const text = tpl.text_body ?? '';
  const labels = (tpl.link_labels ?? '')
    .split(/[,，\s]+/)
    .map(s => s.trim())
    .filter(Boolean);
  return {
    hasQr: QR_VAR_RE.test(html),
    hasLink: TRACKING_LINK_RE.test(html) || TRACKING_LINK_RE.test(text),
    labelCount: labels.length,
    attachCount: (tpl.attachment_ids ?? []).length,
    hasPlainText: Boolean(text.trim()),
  };
}

export const normalizeTemplateStatus = (raw?: string): TemplateStatus =>
  raw === 'draft' || raw === 'archived' || raw === 'active' ? raw : 'active';

const escapeHtml = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

export function substituteTemplatePreviewText(raw: string, withSamples = true, fallbackCampaign?: string): string {
  if (!withSamples) return raw;
  const samples: ReadonlyArray<[string, string]> = [
    ['{{.DisplayName}}', 'Alice Zhang'], ['{{.Email}}', 'alice@example.com'],
    ['{{.OrgName}}', 'Acme Corp'], ['{{.CampaignName}}', fallbackCampaign?.trim() || 'Q4 Security Drill'],
    ['{{.AttachmentName}}', 'VPN-Security-Update.zip'], ['{{.AttachmentPassword}}', 'Pg!8492'],
    ['{{.TrackingBaseURL}}', 'https://portal.example.com'],
    ['{{.ClickURL}}', 'https://portal.example.com/r/sample-click-token'],
    ['{{.ClickToken}}', 'sample-click-token'], ['{{.OpenToken}}', 'sample-open-token'],
  ];
  return samples
    .reduce((acc, [k, v]) => acc.split(k).join(v), raw)
    .replace(NAMED_CLICK_RE, (_m, lbl: string) => `sample-click-${lbl}`)
    .replace(NAMED_CLICK_URL_FMT_RE, (_m, lbl: string, fmt: string) => `https://portal.example.com/${fmt.trim()}/sample-click-${lbl}`)
    .replace(NAMED_CLICK_URL_RE, (_m, lbl: string) => `https://portal.example.com/r/sample-click-${lbl}`)
    .replace(CLICK_URL_FMT_RE, (_m, fmt: string) => `https://portal.example.com/${fmt.trim()}/sample-click-token`);
}

export function renderTemplatePreviewHtml(
  rawHtml: string, withSamples: boolean, rawText: string, emptyLabel: string,
  opts?: { sampleQrDataUrl?: string | null; fallbackCampaign?: string; darkMode?: boolean },
): string {
  const darkStyle = opts?.darkMode
    ? '<style>:root{color-scheme:dark;}html,body{background:hsl(222 47% 11%)!important;color:hsl(214 32% 91%)!important;}div,table,td,p,span{border-color:hsl(215 25% 27%)!important;}a{color:hsl(234 89% 74%)!important;}</style>'
    : '';
  if (rawHtml.trim()) {
    let out = rawHtml;
    if (out.includes('{{.QRCode')) {
      const qrSrc = opts?.sampleQrDataUrl || FALLBACK_QR_DATA_URL;
      const img = `<img src="${qrSrc}" alt="QR Code" style="width:160px;height:160px;display:inline-block;border:1px solid lightgray;border-radius:8px;padding:4px;background:white;" />`;
      out = out
        .replace(QR_IN_SRC_RE, `$1${qrSrc}$2`)
        .replace(QR_URL_RE, qrSrc)
        .replace(QR_TAG_RE, img);
    }
    return `${darkStyle}${substituteTemplatePreviewText(out, withSamples, opts?.fallbackCampaign)}`;
  }
  if (rawText.trim()) {
    const textOut = substituteTemplatePreviewText(rawText, withSamples, opts?.fallbackCampaign);
    const color = opts?.darkMode ? 'hsl(214 32% 91%)' : 'hsl(215 28% 17%)';
    return `${darkStyle}<pre style="font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:13px;line-height:1.6;white-space:pre-wrap;word-break:break-word;margin:0;padding:16px;color:${color};">${escapeHtml(textOut)}</pre>`;
  }
  return `<div style="display:grid;place-items:center;height:100vh;margin:0;color:hsl(218 11% 65%);font-size:13px;font-family:system-ui,sans-serif;">${escapeHtml(emptyLabel)}</div>`;
}

export function useSampleQrDataUrl(enabled: boolean, customText?: string): string | null {
  const [url, setUrl] = useState<string | null>(null);
  const fetchedKeyRef = useRef<string | null>(null);
  useEffect(() => {
    const key = customText?.trim() || '';
    if (!enabled || (fetchedKeyRef.current === key && url)) return;
    let cancelled = false;
    void fetchSampleQrBlob(key || undefined)
      .then(blob => {
        if (cancelled) return;
        const reader = new FileReader();
        reader.onload = () => {
          if (!cancelled && typeof reader.result === 'string') { fetchedKeyRef.current = key; setUrl(reader.result); }
        };
        reader.readAsDataURL(blob);
      })
      .catch(() => {});
    return () => { cancelled = true; };
  }, [enabled, customText, url]);
  return url;
}
