import { useMemo, type ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { Copy, ExternalLink } from 'lucide-react';
import { toast } from 'sonner';
import type { AuditLog, DropEvent } from '@/api/generated';
import { Button, Sheet } from '@/design-system';
import { useT, type TranslationKey } from '@/i18n';
import { copyToClipboard } from '@/lib/clipboard';
import { formatDateTime } from '@/lib/format';
import { isSensitiveFormField, maskSensitiveValue } from '@/modules/campaigns/sensitiveFields';
import { getAuditActionLabel, getAuditResourceLabel } from './auditLabels';

function maskActorLabel(raw: string): string {
  if (!raw || raw === 'system') return raw || 'system';
  return raw.length <= 2 ? `${raw[0]}*` : `${raw.slice(0, 2)}***`;
}

function maskIpLabel(raw: string): string {
  if (!raw) return '—';
  if (raw.includes('.')) {
    const parts = raw.split('.');
    return parts.length === 4 ? `${parts[0]}.${parts[1]}.*.*` : '***';
  }
  if (raw.includes(':')) {
    const parts = raw.split(':').filter(Boolean);
    return parts.length >= 2 ? `${parts[0]}:${parts[1]}::*` : '::*';
  }
  return '***';
}

interface AuditDiffChange { field: string; before: unknown; after: unknown; }

const RESOURCE_PATH: Record<string, (id: string) => string> = {
  campaign: id => `/campaigns/${id}`, site_service: id => `/sites/${id}`, site: id => `/sites/${id}`,
  scenario: id => `/scenarios/${id}`, org_unit: id => `/org/${id}`, roster: id => `/rosters/${id}`,
  smtp_account: () => '/smtp', email_template: () => '/templates', attachment: () => '/attachments',
};

const prettyJson = (raw: string, mask = false) => {
  if (!raw) return '{}';
  try {
    const parsed: unknown = JSON.parse(raw);
    return JSON.stringify(mask ? maskSensitiveValue(parsed) : parsed, null, 2);
  } catch { return raw; }
};

function extractAuditChanges(raw: string): AuditDiffChange[] {
  if (!raw) return [];
  try {
    const parsed = JSON.parse(raw) as { changes?: unknown } | null;
    const arr = parsed && typeof parsed === 'object' ? parsed.changes : undefined;
    return Array.isArray(arr) ? arr.filter((i): i is AuditDiffChange => Boolean(i) && typeof i === 'object' && typeof (i as AuditDiffChange).field === 'string') : [];
  } catch { return []; }
}

function formatDiffVal(val: unknown): string {
  if (val === null || val === undefined || val === '') return '—';
  if (typeof val === 'string' || typeof val === 'number' || typeof val === 'boolean') return String(val);
  try { return JSON.stringify(val); } catch { return '—'; }
}

function MetaGrid({ items }: { items: Array<{ label: string; value: ReactNode; className?: string }> }) {
  return (
    <div className="grid grid-cols-2 gap-3 rounded-lg border border-border bg-surface-muted/40 p-3">
      {items.map(item => (
        <div key={item.label}>
          <div className="text-ink-muted">{item.label}</div>
          <div className={`mt-0.5 text-ink ${item.className ?? ''}`}>{item.value}</div>
        </div>
      ))}
    </div>
  );
}

export function AuditInspectSheet({ log, maskSensitive = false, onClose }: { log: AuditLog | null; maskSensitive?: boolean; onClose: () => void }) {
  const { t, locale } = useT();
  const navigate = useNavigate();
  const changes = useMemo(() => (log ? extractAuditChanges(log.metadata_json) : []), [log]);
  const link = log?.resource_id ? (RESOURCE_PATH[log.resource_type]?.(log.resource_id) ?? null) : null;
  const actorRaw = log?.actor_username || log?.actor_user_id || '';
  const actorDisplay = actorRaw ? (maskSensitive ? maskActorLabel(actorRaw) : actorRaw) : '—';
  const ipDisplay = log?.ip ? (maskSensitive ? maskIpLabel(log.ip) : log.ip) : '—';
  const metadataDisplay = useMemo(() => (log ? prettyJson(log.metadata_json, maskSensitive) : '{}'), [log, maskSensitive]);

  return (
    <Sheet
      open={log !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={log ? getAuditActionLabel(log.action, log.resource_type, locale) : t('audit.drawer.title')}
      description={log ? formatDateTime(log.created_at, true) : ''}
      width={changes.length > 0 ? 'lg' : 'md'}
    >
      {log && (
        <div className="space-y-4 text-xs">
          <MetaGrid
            items={[
              { label: t('audit.drawer.actor'), value: actorDisplay, className: 'font-medium' },
              { label: t('audit.drawer.ip'), value: ipDisplay, className: 'font-mono' },
              { label: t('audit.drawer.resourceType'), value: <>{getAuditResourceLabel(log.resource_type, locale)} <span className="font-mono text-[11px] text-ink-muted">({log.resource_type})</span></> },
              {
                label: t('audit.drawer.resourceId'),
                className: 'flex items-center gap-1.5 break-all font-mono',
                value: (
                  <>
                    <span>{log.resource_id || '—'}</span>
                    {link && <Button size="xs" variant="ghost" title={t('common.viewDetails')} aria-label={t('common.viewDetails')} onClick={() => { onClose(); void navigate(link); }}><ExternalLink className="h-3 w-3" /></Button>}
                  </>
                ),
              },
            ]}
          />

          {changes.length > 0 && (
            <div>
              <div className="mb-1.5 font-semibold text-ink">{t('audit.diff.title')}</div>
              <div className="overflow-x-auto rounded-lg border border-border">
                <table className="w-full border-collapse text-left text-xs">
                  <thead className="border-b border-border bg-surface-muted/50 text-[11px] font-medium text-ink-muted">
                    <tr><th className="px-3 py-2">{t('audit.diff.field')}</th><th className="px-3 py-2">{t('audit.diff.before')}</th><th className="px-3 py-2">{t('audit.diff.after')}</th></tr>
                  </thead>
                  <tbody className="divide-y divide-border font-mono text-[11px]">
                    {changes.map((c, i) => {
                      const redactDiff = maskSensitive && isSensitiveFormField(c.field);
                      return (
                        <tr key={`${c.field}-${i}`}>
                          <td className="px-3 py-2 font-medium text-ink">{c.field}</td>
                          <td className="max-w-[200px] break-all bg-danger-soft/35 px-3 py-2 text-danger-ink">{redactDiff && c.before !== null && c.before !== undefined && c.before !== '' ? '••••••••' : formatDiffVal(c.before)}</td>
                          <td className="max-w-[200px] break-all bg-success-soft/35 px-3 py-2 text-success-ink">{redactDiff && c.after !== null && c.after !== undefined && c.after !== '' ? '••••••••' : formatDiffVal(c.after)}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </div>
          )}

          {log.user_agent && (
            <div>
              <div className="mb-1 font-medium text-ink">User-Agent</div>
              <div className="rounded-lg border border-border bg-surface-muted/35 p-2.5 font-mono text-[11px] break-all text-ink-secondary">{log.user_agent}</div>
            </div>
          )}

          <div>
            <div className="mb-1 flex items-center justify-between">
              <span className="font-medium text-ink">{t('audit.drawer.metadata')}</span>
              <Button size="xs" variant="ghost" onClick={() => { void copyToClipboard(metadataDisplay).then(ok => ok ? toast.success(t('common.copied')) : toast.error(t('common.copyFailed'))); }}>
                <Copy className="h-3 w-3" />{t('common.copy')}
              </Button>
            </div>
            <pre className="max-h-96 overflow-auto overscroll-contain rounded-lg border border-border bg-surface-muted/35 p-3 font-mono text-[11px] text-ink">{metadataDisplay}</pre>
          </div>
        </div>
      )}
    </Sheet>
  );
}

export function DropInspectSheet({ drop, dropKindKey, onClose }: { drop: DropEvent | null; dropKindKey: Record<string, TranslationKey>; onClose: () => void }) {
  const { t } = useT();
  const navigate = useNavigate();

  return (
    <Sheet
      open={drop !== null}
      onOpenChange={open => { if (!open) onClose(); }}
      title={drop ? (dropKindKey[drop.kind] ? t(dropKindKey[drop.kind]!) : drop.kind) : t('audit.drops.col.detail')}
      description={drop ? formatDateTime(drop.created_at, true) : ''}
      width="md"
    >
      {drop && (
        <div className="space-y-4 text-xs">
          <MetaGrid
            items={[
              { label: t('audit.drops.col.target'), value: drop.email || drop.target_name || '—', className: 'font-mono' },
              { label: t('audit.drops.col.kind'), value: drop.kind, className: 'font-mono' },
              {
                label: t('nav.campaigns'),
                className: 'flex items-center gap-1.5',
                value: (
                  <>
                    <span>{drop.campaign_name || drop.campaign_id || '—'}</span>
                    {drop.campaign_id && <Button size="xs" variant="ghost" title={t('common.viewDetails')} aria-label={t('common.viewDetails')} onClick={() => { onClose(); void navigate(`/campaigns/${drop.campaign_id}`); }}><ExternalLink className="h-3 w-3" /></Button>}
                  </>
                ),
              },
              { label: t('notifications.stat.channels'), value: drop.channel || '—', className: 'font-mono' },
            ]}
          />
          <div>
            <div className="mb-1 font-medium text-ink">{t('audit.drops.col.detail')}</div>
            <pre className="max-h-96 overflow-auto overscroll-contain whitespace-pre-wrap break-all rounded-lg border border-border bg-surface-muted/35 p-3 font-mono text-[11px] text-ink">{drop.detail || '—'}</pre>
          </div>
        </div>
      )}
    </Sheet>
  );
}
