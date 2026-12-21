import { ShieldCheck, UserCheck } from 'lucide-react';
import type { SiteCallbackCapture } from '@/api/infra';
import { Alert, Badge, Sheet } from '@/design-system';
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
            <div className="font-semibold text-ink">{t('sites.callbacks.detailQueryParams')}</div>
            <pre className="max-h-56 overflow-auto rounded-lg border border-border bg-surface-muted/45 p-3 font-mono text-[11px] leading-relaxed text-ink">
              {prettyJsonText(item.query_json)}
            </pre>
          </div>

          {item.headers_json && item.headers_json !== '{}' && (
            <div className="space-y-1.5">
              <div className="font-semibold text-ink">{t('sites.callbacks.detailHeaders')}</div>
              <pre className="max-h-44 overflow-auto rounded-lg border border-border bg-surface-muted/45 p-3 font-mono text-[11px] leading-relaxed text-ink">
                {prettyJsonText(item.headers_json)}
              </pre>
            </div>
          )}

          {item.body_preview && (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between">
                <span className="font-semibold text-ink">{t('sites.callbacks.detailBodyPreview', { bytes: item.body_bytes })}</span>
                {item.content_type && <span className="font-mono text-[11px] text-ink-muted">{item.content_type}</span>}
              </div>
              <pre className="max-h-64 overflow-auto rounded-lg border border-border bg-surface-muted/45 p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap break-all text-ink">
                {prettyJsonText(item.body_preview)}
              </pre>
            </div>
          )}
        </div>
      )}
    </Sheet>
  );
}
