import { ShieldCheck, UserCheck } from 'lucide-react';
import type { SiteCallbackCapture } from '@/api/infra';
import { Alert, Badge, CopyButton, Sheet } from '@/design-system';
import { useT } from '@/i18n';
import { formatDateTime } from '@/lib/format';

function prettyJsonText(raw: string): string {
  const trimmed = (raw || '').trim();
  if (!trimmed || trimmed === '{}') return '{}';
  try {
    return JSON.stringify(JSON.parse(trimmed), null, 2);
  } catch {
    return trimmed;
  }
}

export function SiteCallbackInspectSheet({
  item,
  onClose,
}: {
  item: SiteCallbackCapture | null;
  onClose: () => void;
}) {
  const { t } = useT();
  const queryText = item ? prettyJsonText(item.query_json) : '{}';
  const headersText = item?.headers_json && item.headers_json !== '{}' ? prettyJsonText(item.headers_json) : '';
  const bodyText = item?.body_preview ? prettyJsonText(item.body_preview) : '';

  return (
    <Sheet
      open={item !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={item ? `${item.method} ${item.request_path}` : t('common.viewDetails')}
      description={item ? formatDateTime(item.created_at, true) : undefined}
      width="lg"
    >
      {item && (
        <div className="space-y-4 text-xs">
          <div className="grid gap-2.5 rounded-xl border border-border bg-surface-muted/35 p-3.5 sm:grid-cols-2">
            <div>
              <div className="text-[11px] text-ink-muted">{t('sites.callbacks.col.attribution')}</div>
              <div className="mt-1">
                {item.attributed ? (
                  <Badge size="sm" tone="success">
                    <UserCheck className="h-3 w-3" />
                    {item.target_email || item.target_id}
                  </Badge>
                ) : (
                  <Badge size="sm" tone="neutral">{t('sites.callbacks.unattributed')}</Badge>
                )}
              </div>
            </div>
            <div>
              <div className="text-[11px] text-ink-muted">{t('sites.callbacks.col.source')}</div>
              <div className="mt-1 font-mono text-ink">{item.source_ip || '—'}</div>
            </div>
            <div>
              <div className="text-[11px] text-ink-muted">Origin</div>
              <div className="mt-1 truncate font-mono text-ink-secondary">{item.origin || '—'}</div>
            </div>
            <div>
              <div className="text-[11px] text-ink-muted">Referer</div>
              <div className="mt-1 truncate font-mono text-ink-secondary">{item.referer || '—'}</div>
            </div>
            <div className="sm:col-span-2">
              <div className="text-[11px] text-ink-muted">User-Agent</div>
              <div className="mt-1 break-all font-mono text-[11px] text-ink-secondary">{item.user_agent || '—'}</div>
            </div>
          </div>

          {(item.redacted_keys?.length ?? 0) > 0 && (
            <div className="rounded-xl border border-success-border/60 bg-success-soft/35 p-3">
              <div className="mb-1.5 flex items-center gap-1.5 font-medium text-success-ink">
                <ShieldCheck className="h-3.5 w-3.5" />
                <span>{t('sites.callbacks.detailRedactedTitle')}</span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {item.redacted_keys?.map(k => (
                  <Badge key={k} size="sm" tone="success" className="font-mono">{k}</Badge>
                ))}
              </div>
            </div>
          )}

          {item.body_truncated && (
            <Alert tone="warning">{t('sites.callbacks.detailTruncated', { bytes: item.body_bytes })}</Alert>
          )}

          <div className="space-y-1.5">
            <div className="flex items-center justify-between gap-2">
              <span className="font-semibold text-ink">{t('sites.callbacks.detailQueryParams')}</span>
              <CopyButton text={queryText} label={t('common.copyJson')} />
            </div>
            <pre className="max-h-56 overflow-auto rounded-lg border border-border bg-surface-muted/45 p-3 font-mono text-[11px] leading-relaxed text-ink">
              {queryText}
            </pre>
          </div>

          {headersText && (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <span className="font-semibold text-ink">{t('sites.callbacks.detailHeaders')}</span>
                <CopyButton text={headersText} label={t('common.copyJson')} />
              </div>
              <pre className="max-h-44 overflow-auto rounded-lg border border-border bg-surface-muted/45 p-3 font-mono text-[11px] leading-relaxed text-ink">
                {headersText}
              </pre>
            </div>
          )}

          {bodyText && (
            <div className="space-y-1.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-semibold text-ink">{t('sites.callbacks.detailBodyPreview', { bytes: item.body_bytes })}</span>
                <div className="flex items-center gap-2">
                  {item.content_type && <span className="font-mono text-[11px] text-ink-muted">{item.content_type}</span>}
                  <CopyButton text={bodyText} label={t('common.copy')} />
                </div>
              </div>
              <pre className="max-h-64 overflow-auto rounded-lg border border-border bg-surface-muted/45 p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all text-ink">
                {bodyText}
              </pre>
            </div>
          )}
        </div>
      )}
    </Sheet>
  );
}
