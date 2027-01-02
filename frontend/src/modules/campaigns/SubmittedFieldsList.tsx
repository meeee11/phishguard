import { Eye, EyeOff, ShieldCheck } from 'lucide-react';
import { Badge, CopyButton, EmptyState, IconButton } from '@/design-system';
import { useT } from '@/i18n';
import { isSensitiveFormField, parseRedactedPasswordLen } from './sensitiveFields';

export function SubmittedFieldsList({
  entries,
  keyPrefix,
  maskSensitive,
  revealedKeys,
  onToggleReveal,
  compact = false,
}: {
  entries: ReadonlyArray<readonly [string, string]>;
  keyPrefix: string;
  maskSensitive: boolean;
  revealedKeys: ReadonlySet<string>;
  onToggleReveal: (cellKey: string) => void;
  compact?: boolean;
}) {
  const { t } = useT();
  return (
    <div className="divide-y divide-border">
      {entries.length === 0 ? (
        <EmptyState title={t('common.empty')} className={compact ? 'py-5' : 'py-6'} />
      ) : entries.map(([k, v]) => {
        const cellKey = `${keyPrefix}:${k}`;
        const redactedLen = parseRedactedPasswordLen(v);
        const sensitive = isSensitiveFormField(k);
        const revealed = redactedLen !== null || !maskSensitive || !sensitive || revealedKeys.has(cellKey);
        return (
          <div key={k} className={`flex items-start justify-between gap-3 px-3.5 ${compact ? 'py-2' : 'py-2.5'}`}>
            <div className="min-w-0 flex-1">
              <div className="font-mono text-[11px] font-medium text-ink-muted">{k}</div>
              {redactedLen !== null ? (
                <div className="mt-1">
                  <Badge size="sm" tone="success" title={t('campaign.privacy.redactedTooltip')}>
                    <ShieldCheck className="h-3 w-3" />
                    {t('campaign.privacy.redactedValue', { len: redactedLen })}
                  </Badge>
                </div>
              ) : (
                <div className="mt-0.5 font-mono text-xs break-all text-ink">
                  {v ? (revealed ? v : '••••••••') : '—'}
                </div>
              )}
            </div>
            {redactedLen === null && (
              <div className="flex shrink-0 items-center gap-0.5">
                {v && sensitive && maskSensitive && (
                  <IconButton
                    label={t(revealed ? 'campaign.detail.forms.maskOne' : 'campaign.detail.forms.revealOne')}
                    onClick={() => onToggleReveal(cellKey)}
                  >
                    {revealed ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                  </IconButton>
                )}
                {v && revealed && <CopyButton text={v} stopPropagation />}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}
