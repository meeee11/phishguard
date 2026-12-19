import { useEffect, useRef, useState } from 'react';
import { fetchSampleQrBlob } from '@/api/content';

const QR_TAG_RE = /\{\{\.QRCode(?:_[^}]*)?\}\}/g;
const QR_URL_RE = /\{\{\.QRCodeURL(?:_[^}]*)?\}\}/g;
const NAMED_CLICK_RE = /\{\{\.ClickToken_([^}]+)\}\}/g;
const NAMED_CLICK_URL_RE = /\{\{\.ClickURL_([^}]+)\}\}/g;

export type TemplateStatus = 'active' | 'draft' | 'archived';

export const normalizeTemplateStatus = (raw?: string): TemplateStatus =>
  raw === 'draft' || raw === 'archived' || raw === 'active' ? raw : 'active';

const escapeHtml = (s: string) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

export function substituteTemplatePreviewText(raw: string, withSamples = true, fallbackCampaign?: string): string {
  if (!withSamples) return raw;
  const samples: ReadonlyArray<[string, string]> = [
    ['{{.DisplayName}}', 'Alice Zhang'], ['{{.Email}}', 'alice@example.com'],
    ['{{.OrgName}}', 'Acme Corp'], ['{{.CampaignName}}', fallbackCampaign?.trim() || 'Q4 Security Drill'],
    ['{{.TrackingBaseURL}}', 'https://portal.example.com'],
    ['{{.ClickURL}}', 'https://portal.example.com/r/sample-click-token'],
    ['{{.ClickToken}}', 'sample-click-token'], ['{{.OpenToken}}', 'sample-open-token'],
  ];
  return samples
    .reduce((acc, [k, v]) => acc.split(k).join(v), raw)
    .replace(NAMED_CLICK_RE, (_m, lbl: string) => `sample-click-${lbl}`)
    .replace(NAMED_CLICK_URL_RE, (_m, lbl: string) => `https://portal.example.com/r/sample-click-${lbl}`);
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
    if (opts?.sampleQrDataUrl && out.includes('{{.QRCode')) {
      const img = `<img src="${opts.sampleQrDataUrl}" alt="QR Code" style="width:160px;height:160px;display:inline-block;border:1px solid lightgray;border-radius:8px;padding:4px;background:white;" />`;
      out = out.replace(QR_URL_RE, opts.sampleQrDataUrl).replace(QR_TAG_RE, img);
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
