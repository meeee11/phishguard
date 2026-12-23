export function stripHtmlCodeFence(raw: string): string {
  let s = raw.trim();
  if (!s) return '';
  const wrapped = /^```(?:html|htm|xml)?\s*\r?\n([\s\S]*?)\r?\n```\s*$/i.exec(s);
  if (wrapped?.[1]) {
    s = wrapped[1].trim();
  } else {
    const inner = /```(?:html|htm|xml)?\s*\r?\n([\s\S]*?)\r?\n```/i.exec(s);
    if (inner?.[1] && inner[1].includes('<')) s = inner[1].trim();
  }
  const lower = s.toLowerCase();
  let start = lower.indexOf('<!doctype html');
  if (start < 0) start = lower.indexOf('<html');
  if (start >= 0) {
    const end = lower.lastIndexOf('</html>');
    return (end > start ? s.slice(start, end + 7) : s.slice(start)).trim();
  }
  return s;
}

const CONTENT_SLOT_RE = /\{\{\s*\.[cC]ontent\s*\}\}|\{\{CONTENT\}\}/;

export function composeHtmlDocument(
  bodyHtml: string,
  opts?: { layoutHtml?: string; themeCss?: string; wrapDocument?: boolean },
): string {
  let doc = opts?.layoutHtml && CONTENT_SLOT_RE.test(opts.layoutHtml)
    ? opts.layoutHtml.replace(CONTENT_SLOT_RE, () => bodyHtml)
    : bodyHtml;
  const safeCss = (opts?.themeCss ?? '').replace(/<\/style/gi, '<\\/style');
  if (opts?.wrapDocument && !/<html[\s>]/i.test(doc)) {
    doc = `<!DOCTYPE html><html><head><meta charset="utf-8"><style>${safeCss}</style></head><body>${doc}</body></html>`;
  } else if (safeCss) {
    const style = `<style>${safeCss}</style>`;
    doc = /<\/head>/i.test(doc) ? doc.replace(/<\/head>/i, () => `${style}</head>`) : `${style}${doc}`;
  }
  return doc;
}
